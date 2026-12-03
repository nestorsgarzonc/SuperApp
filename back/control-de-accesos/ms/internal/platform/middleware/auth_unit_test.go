package middleware

// Pruebas unitarias de auth.go (componente C8) — casos MW-01…MW-14.
//
// Aislamiento (sin t.Parallel en este paquete: JWT_SECRET, GATEWAY_SECRET y ENV
// son estado global del proceso):
//   - entorno        -> fixture controlado con t.Setenv (no hay costura sin refactor).
//   - checkers       -> stubs con logs (stub.ComplexChecker, stub.UnitChecker, stub.StaffChecker).
//   - siguiente handler -> logs (spy.Next) que captura el contexto recibido.
//   - respuesta HTTP -> httptest.NewRecorder (sin red ni sockets).
//   - reloj          -> tokens con expiración relativa (±60 s); nunca se prueba la igualdad
//     exacta exp==now porque auth.go lee time.Now() sin costura.
//   - RS256/attachComplex quedan fuera (ver MW-S1..S3, semiintegración).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	apperrors "controldeaccesos/internal/platform/errors"
	"controldeaccesos/internal/testdoubles/spy"
	"controldeaccesos/internal/testdoubles/stub"
	"controldeaccesos/internal/testutil"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// MW-01 … MW-06: validación de tokens HS256 y cabecera Authorization
// ---------------------------------------------------------------------------

func TestValidateJWT_MW01(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	t.Setenv("GATEWAY_SECRET", "")
	user := uuid.NewString()
	generated, err := GenerateJWTWithExpiry(user, "u@x.co", "GUARD", "", -time.Minute)
	require.NoError(t, err)
	hdr := map[string]any{"alg": "HS256", "typ": "JWT"}

	testCases := []struct {
		name        string
		token       string
		expectedErr string // "" = válido
	}{
		{
			name:        "should reject the token as expired when it was generated 1 minute in the past",
			token:       generated,
			expectedErr: "token expired",
		},
		{
			name:        "should reject the token as expired when exp is 2 seconds in the past",
			token:       testutil.ForgeHS256Token(hdr, hsClaims(user, time.Now().Add(-2*time.Second)), unitSecret),
			expectedErr: "token expired",
		},
		{
			name:        "should accept the token when exp is 60 seconds in the future",
			token:       testutil.ForgeHS256Token(hdr, hsClaims(user, time.Now().Add(60*time.Second)), unitSecret),
			expectedErr: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claims, validateErr := ValidateJWT(tc.token)
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)

			rec := serve(AuthMiddleware(next), req)

			if tc.expectedErr == "" {
				require.NoError(t, validateErr)
				assert.Equal(t, user, claims.UserID)
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, 1, next.Calls)
				return
			}
			assert.EqualError(t, validateErr, tc.expectedErr)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Zero(t, next.Calls)
			assert.Contains(t, errorMessage(t, rec), tc.expectedErr)
		})
	}
}

func TestValidateJWT_MW02(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	user := uuid.NewString()
	good := validToken(t, user, "RESIDENT", "")
	parts := strings.Split(good, ".")
	// Escalada de privilegios: se cambia el rol en el payload conservando la firma original.
	elevated := hsClaims(user, time.Now().Add(time.Hour))
	elevated["role"] = "ADMIN"
	// Último carácter de la firma cambiado.
	replacement := byte('A')
	if parts[2][len(parts[2])-1] == 'A' {
		replacement = 'B'
	}

	testCases := []struct {
		name        string
		token       string
		expectedErr string
	}{
		{
			name:        "should return invalid signature when the payload changed but the signature is the original",
			token:       parts[0] + "." + testutil.EncodeSegment(elevated) + "." + parts[2],
			expectedErr: "invalid signature",
		},
		{
			name:        "should return invalid signature when the last signature character changed",
			token:       parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-1] + string(replacement),
			expectedErr: "invalid signature",
		},
		{
			name:        "should return invalid signature when it was signed with another key",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS256", "typ": "JWT"}, hsClaims(user, time.Now().Add(time.Hour)), "otra-clave"),
			expectedErr: "invalid signature",
		},
		{
			name:        "should return invalid signature when the signature is empty",
			token:       parts[0] + "." + parts[1] + ".",
			expectedErr: "invalid signature",
		},
		{
			name:        "should accept the intact token when nothing was tampered (positive control)",
			token:       good,
			expectedErr: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claims, err := ValidateJWT(tc.token)

			if tc.expectedErr == "" {
				require.NoError(t, err)
				assert.Equal(t, "RESIDENT", claims.Role)
				return
			}
			assert.EqualError(t, err, tc.expectedErr)
		})
	}
}

func TestValidateJWT_MW03(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	user := uuid.NewString()
	claims := hsClaims(user, time.Now().Add(time.Hour))

	testCases := []struct {
		name        string
		token       string
		expectedErr string // "" = aceptado
		anyError    bool   // el mensaje exacto no es parte del contrato
	}{
		{
			name:        "should reject with unsupported algorithm when alg is none without signature",
			token:       testutil.EncodeSegment(map[string]any{"alg": "none", "typ": "JWT"}) + "." + testutil.EncodeSegment(claims) + ".",
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "should reject with unsupported algorithm when alg is HS512 with a valid signature",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS512", "typ": "JWT"}, claims, unitSecret),
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "should reject with unsupported algorithm when alg is lowercase hs256",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "hs256", "typ": "JWT"}, claims, unitSecret),
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "should reject with unsupported algorithm when alg is missing",
			token:       testutil.ForgeHS256Token(map[string]any{"typ": "JWT"}, claims, unitSecret),
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "should reject with unsupported type when typ is JWS",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS256", "typ": "JWS"}, claims, unitSecret),
			expectedErr: "unsupported JWT type",
		},
		{
			name:        "should accept the token when typ is missing",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS256"}, claims, unitSecret),
			expectedErr: "",
		},
		{
			name:        "should reject the token when RS256 is not configured",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "RS256", "typ": "JWT"}, claims, unitSecret),
			anyError:    true,
			expectedErr: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateJWT(tc.token)

			switch {
			case tc.expectedErr == "" && !tc.anyError:
				require.NoError(t, err)
				assert.Equal(t, user, got.UserID)
			case tc.anyError:
				assert.Error(t, err)
				assert.Nil(t, got, "no debe devolver claims")
			default:
				assert.EqualError(t, err, tc.expectedErr)
				assert.Nil(t, got)
			}
		})
	}
}

func TestValidateJWT_MW04(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	okHdr := testutil.EncodeSegment(map[string]any{"alg": "HS256", "typ": "JWT"})
	okPayload := testutil.EncodeSegment(hsClaims(uuid.NewString(), time.Now().Add(time.Hour)))
	notJSON := base64.RawURLEncoding.EncodeToString([]byte("no-json"))

	testCases := []struct {
		name        string
		token       string
		expectedErr string // subcadena
	}{
		{
			name:        "should return invalid token format when the token is empty",
			token:       "",
			expectedErr: "invalid token format",
		},
		{
			name:        "should return invalid token format when the token has one part",
			token:       "abc",
			expectedErr: "invalid token format",
		},
		{
			name:        "should return invalid token format when the token has two parts",
			token:       okHdr + "." + okPayload,
			expectedErr: "invalid token format",
		},
		{
			name:        "should return invalid token format when the token has four parts",
			token:       okHdr + "." + okPayload + ".x.y",
			expectedErr: "invalid token format",
		},
		{
			name:        "should fail to decode the header when it is not base64",
			token:       "***." + okPayload + ".sig",
			expectedErr: "failed to decode header",
		},
		{
			name:        "should fail to parse the header when it is base64 but not json",
			token:       notJSON + "." + okPayload + ".sig",
			expectedErr: "failed to parse header",
		},
		{
			name:        "should fail to decode the payload when it is not base64",
			token:       okHdr + ".***.sig",
			expectedErr: "failed to decode payload",
		},
		{
			name:        "should fail to parse the claims when the payload is base64 but not json",
			token:       okHdr + "." + notJSON + ".sig",
			expectedErr: "failed to parse claims",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claims, err := ValidateJWT(tc.token)

			assert.ErrorContains(t, err, tc.expectedErr)
			assert.Nil(t, claims)
		})
	}
}

func TestValidateJWT_MW05(t *testing.T) {
	testCases := []struct {
		name        string
		secret      string
		expectedErr string
	}{
		{
			name:        "should neither validate, generate nor authenticate when JWT_SECRET is empty",
			secret:      "",
			expectedErr: "JWT_SECRET not configured",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JWT_SECRET", tc.secret)
			user := uuid.NewString()
			// Token firmado con la clave vacía: el atacante supone que "sin secreto" valida cualquier cosa.
			forged := testutil.ForgeHS256Token(map[string]any{"alg": "HS256", "typ": "JWT"}, hsClaims(user, time.Now().Add(time.Hour)), "")
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+forged)

			_, validateErr := ValidateJWT(forged)
			token, generateErr := GenerateJWT(user, "u@x.co", "GUARD", "")
			rec := serve(AuthMiddleware(next), req)

			assert.EqualError(t, validateErr, tc.expectedErr)
			assert.EqualError(t, generateErr, tc.expectedErr)
			assert.Empty(t, token)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Zero(t, next.Calls)
		})
	}
}

func TestAuthMiddleware_MW06(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	t.Setenv("GATEWAY_SECRET", "")
	user, cx := uuid.NewString(), uuid.NewString()
	good := validToken(t, user, "GUARD", cx)

	testCases := []struct {
		name           string
		header         string
		setHeader      bool
		expectedStatus int
		expectedMsg    string
	}{
		{
			name:           "should return 401 when the header is missing",
			expectedStatus: 401,
			expectedMsg:    "Missing authorization header",
		},
		{
			name:           "should return 401 when the scheme is Token",
			header:         "Token " + good,
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "should return 401 when Bearer has no token",
			header:         "Bearer",
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "should return 401 when Bearer has two tokens",
			header:         "Bearer a b",
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "should return 401 when the scheme is lowercase",
			header:         "bearer " + good,
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "should return 401 when Bearer carries a garbage token",
			header:         "Bearer basura",
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid token:",
		},
		{
			name:           "should return 200 and load the identity when the Bearer token is valid",
			header:         "Bearer " + good,
			setHeader:      true,
			expectedStatus: 200,
			expectedMsg:    "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.setHeader {
				req.Header.Set("Authorization", tc.header)
			}

			rec := serve(AuthMiddleware(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.Calls, "next no debe ejecutarse")
				assert.Contains(t, errorMessage(t, rec), tc.expectedMsg)
				return
			}
			require.Equal(t, 1, next.Calls)
			assert.Equal(t, user, GetUserID(next.Ctx))
			assert.Equal(t, cx, GetComplexID(next.Ctx))
			assert.Equal(t, "GUARD", GetUserRole(next.Ctx))
			email, _ := next.Ctx.Value(EmailKey).(string)
			assert.Equal(t, "u@x.co", email)
		})
	}
}

// ---------------------------------------------------------------------------
// MW-07: identidad inyectada por el gateway (complementa MW-E1..E4)
// ---------------------------------------------------------------------------

func TestAuthMiddleware_MW07(t *testing.T) {
	t.Setenv("GATEWAY_SECRET", "gw-unit-secret")
	t.Setenv("JWT_SECRET", unitSecret)
	user, cx := uuid.NewString(), uuid.NewString()
	validJWT := validToken(t, uuid.NewString(), "ADMIN", "")
	const notGateway = "request did not come through the gateway"

	testCases := []struct {
		name            string
		headers         map[string]string
		expectedStatus  int
		expectedMsg     string
		expectedUser    string
		expectedComplex string
		expectedRole    string
	}{
		{
			name:            "should return 401 when the gateway secret is wrong",
			headers:         map[string]string{"X-Gateway-Secret": "otro", "X-User-ID": user},
			expectedStatus:  401,
			expectedMsg:     notGateway,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should return 401 when the secret has the right prefix but is longer",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret-x", "X-User-ID": user},
			expectedStatus:  401,
			expectedMsg:     notGateway,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should return 401 when the secret is right but X-User-ID is missing",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret"},
			expectedStatus:  401,
			expectedMsg:     "authentication required",
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should return 401 when X-Complex-ID is invalid",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "X-Complex-ID": "no-uuid"},
			expectedStatus:  401,
			expectedMsg:     "invalid complex ID format",
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should normalize the role to GUARD when it has spaces and lowercase",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "X-Complex-ID": cx, "X-Complex-Role": "  guard "},
			expectedStatus:  200,
			expectedUser:    user,
			expectedComplex: cx,
			expectedRole:    "GUARD",
			expectedMsg:     "",
		},
		{
			name:            "should not set a role in the context when no role is sent",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "X-Complex-ID": cx},
			expectedStatus:  200,
			expectedUser:    user,
			expectedComplex: cx,
			expectedMsg:     "",
			expectedRole:    "",
		},
		{
			name:            "should return 401 and not fall back to a valid JWT when the gateway secret is wrong",
			headers:         map[string]string{"X-Gateway-Secret": "otro", "X-User-ID": user, "Authorization": "Bearer " + validJWT},
			expectedStatus:  401,
			expectedMsg:     notGateway,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should prefer the gateway identity when a valid JWT is also sent",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "Authorization": "Bearer " + validJWT},
			expectedStatus:  200,
			expectedUser:    user,
			expectedMsg:     "",
			expectedComplex: "",
			expectedRole:    "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}

			rec := serve(AuthMiddleware(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.Calls, "next no debe ejecutarse")
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			require.Equal(t, 1, next.Calls)
			assert.Equal(t, tc.expectedUser, GetUserID(next.Ctx))
			assert.Equal(t, tc.expectedComplex, GetComplexID(next.Ctx))
			assert.Equal(t, tc.expectedRole, GetUserRole(next.Ctx))
		})
	}
}

// ---------------------------------------------------------------------------
// MW-08 / MW-08b: RequireComplexAccessMiddleware
// ---------------------------------------------------------------------------

func TestRequireComplexAccessMiddleware_MW08(t *testing.T) {
	user, cx := uuid.New(), uuid.New()
	boom := errors.New("db down")

	testCases := []struct {
		name           string
		ctxUser        string
		complexHeader  string
		checker        *stub.ComplexChecker
		expectedStatus int
		expectedMsg    string
		expectedCalls  int
	}{
		{
			name:           "should return 401 when there is no user",
			complexHeader:  cx.String(),
			checker:        &stub.ComplexChecker{OK: true},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
			expectedCalls:  0,
		},
		{
			name:           "should return 401 when the user is not a uuid",
			ctxUser:        "admin",
			complexHeader:  cx.String(),
			checker:        &stub.ComplexChecker{OK: true},
			expectedStatus: 401,
			expectedMsg:    "invalid user ID",
			expectedCalls:  0,
		},
		{
			name:           "should return 400 when there is no complex",
			ctxUser:        user.String(),
			checker:        &stub.ComplexChecker{OK: true},
			expectedStatus: 400,
			expectedMsg:    "complex ID is required",
			expectedCalls:  0,
		},
		{
			name:           "should return 400 when the complex is invalid",
			ctxUser:        user.String(),
			complexHeader:  "xyz",
			checker:        &stub.ComplexChecker{OK: true},
			expectedStatus: 400,
			expectedMsg:    "invalid complex ID format",
			expectedCalls:  0,
		},
		{
			name:           "should return 500 when the checker fails",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stub.ComplexChecker{Err: boom},
			expectedStatus: 500,
			expectedMsg:    "failed to verify complex access",
			expectedCalls:  1,
		},
		{
			name:           "should still return 500 when the checker fails even with ok=true",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stub.ComplexChecker{OK: true, Err: boom},
			expectedStatus: 500,
			expectedMsg:    "failed to verify complex access",
			expectedCalls:  1,
		},
		{
			name:           "should return 403 when the user does not belong to the complex",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stub.ComplexChecker{OK: false},
			expectedStatus: 403,
			expectedMsg:    "you do not have access to this complex",
			expectedCalls:  1,
		},
		{
			name:           "should run the handler when the user belongs to the complex",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stub.ComplexChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedMsg:    "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctxWithUser(tc.ctxUser, "", ""))
			if tc.complexHeader != "" {
				req.Header.Set("X-Complex-ID", tc.complexHeader)
			}

			rec := serve(RequireComplexAccessMiddleware(tc.checker)(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalls, tc.checker.Calls)
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.Calls, "next no debe ejecutarse")
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			assert.Equal(t, 1, next.Calls)
			assert.Equal(t, cx.String(), GetComplexID(next.Ctx))
			assert.Equal(t, user, tc.checker.GotUser)
			assert.Equal(t, cx, tc.checker.GotComplex)
			assert.Equal(t, user.String(), GetUserID(next.Ctx), "el usuario debe conservarse en el contexto")
		})
	}
}

func TestRequireComplexAccessMiddleware_MW08b(t *testing.T) {
	user := uuid.New().String()
	ids := make([]string, 6)
	for i := range ids {
		ids[i] = uuid.NewString()
	}
	type sources struct {
		urlComplexId, urlComplex_id, claim, header, qComplex_id, qComplexId string
	}

	testCases := []struct {
		name            string
		in              sources
		expectedComplex string // "" => 400
		expectedMsg     string
	}{
		{
			name:            "should pick the complexId url param when every source is present",
			in:              sources{ids[0], ids[1], ids[2], ids[3], ids[4], ids[5]},
			expectedComplex: ids[0],
			expectedMsg:     "",
		},
		{
			name:            "should pick complex_id when there is no complexId param",
			in:              sources{"", ids[1], ids[2], ids[3], ids[4], ids[5]},
			expectedComplex: ids[1],
			expectedMsg:     "",
		},
		{
			name:            "should pick the claim when there are no url params",
			in:              sources{"", "", ids[2], ids[3], ids[4], ids[5]},
			expectedComplex: ids[2],
			expectedMsg:     "",
		},
		{
			name:            "should pick the header when there is no claim",
			in:              sources{"", "", "", ids[3], ids[4], ids[5]},
			expectedComplex: ids[3],
			expectedMsg:     "",
		},
		{
			name:            "should pick the complex_id query when there is no header",
			in:              sources{"", "", "", "", ids[4], ids[5]},
			expectedComplex: ids[4],
			expectedMsg:     "",
		},
		{
			name:            "should pick the complexId query when it is the only source",
			in:              sources{"", "", "", "", "", ids[5]},
			expectedComplex: ids[5],
			expectedMsg:     "",
		},
		{
			name:            "should return 400 when the url param is invalid even if the claim is valid",
			in:              sources{"basura", "", ids[2], "", "", ""},
			expectedMsg:     "invalid complex ID format",
			expectedComplex: "",
		},
		{
			name:            "should return 400 when the claim is invalid even if the header is valid",
			in:              sources{"", "", "basura", ids[3], "", ""},
			expectedMsg:     "invalid complex ID format",
			expectedComplex: "",
		},
		{
			name:            "should return 400 when the header is invalid even if the query is valid",
			in:              sources{"", "", "", "basura", ids[4], ""},
			expectedMsg:     "invalid complex ID format",
			expectedComplex: "",
		},
		{
			name:            "should ignore later invalid candidates when an earlier one is valid",
			in:              sources{"", "", ids[2], "basura", "basura", "basura"},
			expectedComplex: ids[2],
			expectedMsg:     "",
		},
		{
			name:            "should return 400 when there is no source at all",
			in:              sources{},
			expectedMsg:     "complex ID is required",
			expectedComplex: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			checker := &stub.ComplexChecker{OK: true}
			next := &spy.Next{}
			query := url.Values{}
			if tc.in.qComplex_id != "" {
				query.Set("complex_id", tc.in.qComplex_id)
			}
			if tc.in.qComplexId != "" {
				query.Set("complexId", tc.in.qComplexId)
			}
			req := httptest.NewRequest(http.MethodGet, "/?"+query.Encode(), nil)
			req = req.WithContext(ctxWithUser(user, tc.in.claim, ""))
			if tc.in.header != "" {
				req.Header.Set("X-Complex-ID", tc.in.header)
			}
			var params []string
			if tc.in.urlComplexId != "" {
				params = append(params, "complexId", tc.in.urlComplexId)
			}
			if tc.in.urlComplex_id != "" {
				params = append(params, "complex_id", tc.in.urlComplex_id)
			}
			req = testutil.WithURLParams(req, params...)

			rec := serve(RequireComplexAccessMiddleware(checker)(next), req)

			if tc.expectedComplex == "" {
				assert.Equal(t, http.StatusBadRequest, rec.Code)
				assert.Zero(t, checker.Calls)
				assert.Zero(t, next.Calls)
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			assert.Equal(t, 200, rec.Code)
			assert.Equal(t, tc.expectedComplex, checker.GotComplex.String())
			assert.Equal(t, tc.expectedComplex, GetComplexID(next.Ctx))
		})
	}
}

// ---------------------------------------------------------------------------
// MW-09: RequireUnitAccessMiddleware
// ---------------------------------------------------------------------------

func TestRequireUnitAccessMiddleware_MW09(t *testing.T) {
	user, unit, other := uuid.New(), uuid.New(), uuid.New()
	boom := errors.New("db down")

	testCases := []struct {
		name           string
		ctxUser        string
		urlUnitId      string // param "unitId"
		urlUnit_id     string // param "unit_id"
		qUnit_id       string // query unit_id
		qUnitId        string // query unitId
		checker        *stub.UnitChecker
		expectedStatus int
		expectedMsg    string
		expectedCalls  int
		expectedUnit   uuid.UUID
	}{
		{
			name:           "should return 401 when there is no user",
			urlUnitId:      unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
			expectedCalls:  0,
			expectedUnit:   uuid.Nil,
		},
		{
			name:           "should return 401 when the user is not a uuid",
			ctxUser:        "admin",
			urlUnitId:      unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
			expectedCalls:  0,
			expectedUnit:   uuid.Nil,
		},
		{
			name:           "should return 400 when there is no unit",
			ctxUser:        user.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 400,
			expectedMsg:    "unit ID is required",
			expectedCalls:  0,
			expectedUnit:   uuid.Nil,
		},
		{
			name:           "should return 400 when the unit is invalid",
			ctxUser:        user.String(),
			urlUnitId:      "xyz",
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 400,
			expectedMsg:    "invalid unit ID format",
			expectedCalls:  0,
			expectedUnit:   uuid.Nil,
		},
		{
			name:           "should return 500 when the checker fails",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			checker:        &stub.UnitChecker{Err: boom},
			expectedStatus: 500,
			expectedMsg:    "failed to verify unit access",
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "should return 403 when the user does not belong to the unit",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			checker:        &stub.UnitChecker{OK: false},
			expectedStatus: 403,
			expectedMsg:    "you do not have access to this unit",
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "should run the handler when the unitId url param belongs to the user",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
			expectedMsg:    "",
		},
		{
			name:           "should read the unit_id url param when it is the only source",
			ctxUser:        user.String(),
			urlUnit_id:     unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
			expectedMsg:    "",
		},
		{
			name:           "should read the unit_id query when it is the only source",
			ctxUser:        user.String(),
			qUnit_id:       unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
			expectedMsg:    "",
		},
		{
			name:           "should read the unitId query when it is the only source",
			ctxUser:        user.String(),
			qUnitId:        unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
			expectedMsg:    "",
		},
		{
			name:           "should prefer the url param over the query when both are present",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			qUnit_id:       other.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
			expectedMsg:    "",
		},
		{
			name:           "should return 400 when the first candidate is invalid even if the query is valid",
			ctxUser:        user.String(),
			urlUnitId:      "basura",
			qUnit_id:       unit.String(),
			checker:        &stub.UnitChecker{OK: true},
			expectedStatus: 400,
			expectedMsg:    "invalid unit ID format",
			expectedCalls:  0,
			expectedUnit:   uuid.Nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}
			query := url.Values{}
			if tc.qUnit_id != "" {
				query.Set("unit_id", tc.qUnit_id)
			}
			if tc.qUnitId != "" {
				query.Set("unitId", tc.qUnitId)
			}
			req := httptest.NewRequest(http.MethodGet, "/?"+query.Encode(), nil).WithContext(ctxWithUser(tc.ctxUser, "", ""))
			var params []string
			if tc.urlUnitId != "" {
				params = append(params, "unitId", tc.urlUnitId)
			}
			if tc.urlUnit_id != "" {
				params = append(params, "unit_id", tc.urlUnit_id)
			}
			req = testutil.WithURLParams(req, params...)

			rec := serve(RequireUnitAccessMiddleware(tc.checker)(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalls, tc.checker.Calls)
			if tc.expectedCalls > 0 {
				assert.Equal(t, tc.expectedUnit, tc.checker.GotUnit)
				assert.Equal(t, user, tc.checker.GotUser)
			}
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.Calls, "next no debe ejecutarse")
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			assert.Equal(t, 1, next.Calls)
		})
	}
}

// ---------------------------------------------------------------------------
// MW-10: RequireRoleMiddleware
// ---------------------------------------------------------------------------

func TestRequireRoleMiddleware_MW10(t *testing.T) {
	testCases := []struct {
		name           string
		role           string
		allowed        []string
		expectedStatus int
	}{
		{
			name:           "should run the handler when the role is in the list",
			role:           "GUARD",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 200,
		},
		{
			name:           "should run the handler when the role is the second of the list",
			role:           "ADMIN",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 200,
		},
		{
			name:           "should return 403 when the role is not in the list",
			role:           "RESIDENT",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 403,
		},
		{
			name:           "should return 403 when there is no role in the context",
			role:           "",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 403,
		},
		{
			name:           "should return 403 when the allowed list is empty",
			role:           "ADMIN",
			allowed:        nil,
			expectedStatus: 403,
		},
		{
			name:           "should return 403 when the role differs only by case",
			role:           "guard",
			allowed:        []string{"GUARD"},
			expectedStatus: 403,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctxWithUser("", "", tc.role))

			rec := serve(RequireRoleMiddleware(tc.allowed...)(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus == 200 {
				assert.Equal(t, 1, next.Calls)
				return
			}
			assert.Zero(t, next.Calls, "next no debe ejecutarse")
			assert.Equal(t, "your role does not have access to this operation", errorMessage(t, rec))
		})
	}
}

// ---------------------------------------------------------------------------
// MW-11: OptionalAuthMiddleware
// ---------------------------------------------------------------------------

func TestOptionalAuthMiddleware_MW11(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	t.Setenv("GATEWAY_SECRET", "")
	user, cx := uuid.NewString(), uuid.NewString()
	good := validToken(t, user, "GUARD", cx)
	expired, _ := GenerateJWTWithExpiry(user, "u@x.co", "GUARD", cx, -time.Minute)
	tampered := good[:len(good)-2] + "AA"
	if tampered == good {
		tampered = good[:len(good)-2] + "BB"
	}

	testCases := []struct {
		name         string
		header       string
		setHeader    bool
		expectedUser string
	}{
		{
			name:         "should continue without identity when there is no header",
			header:       "",
			setHeader:    false,
			expectedUser: "",
		},
		{
			name:         "should continue without identity when the token is garbage",
			header:       "Bearer basura",
			setHeader:    true,
			expectedUser: "",
		},
		{
			name:         "should continue without identity when the token is expired",
			header:       "Bearer " + expired,
			setHeader:    true,
			expectedUser: "",
		},
		{
			name:         "should continue without identity when the signature was tampered",
			header:       "Bearer " + tampered,
			setHeader:    true,
			expectedUser: "",
		},
		{
			name:         "should continue without identity when the scheme is not Bearer",
			header:       "Token " + good,
			setHeader:    true,
			expectedUser: "",
		},
		{
			name:         "should load the identity when the token is valid",
			header:       "Bearer " + good,
			setHeader:    true,
			expectedUser: user,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.setHeader {
				req.Header.Set("Authorization", tc.header)
			}

			rec := serve(OptionalAuthMiddleware(next), req)

			assert.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, 1, next.Calls)
			assert.Equal(t, tc.expectedUser, GetUserID(next.Ctx))
			if tc.expectedUser != "" {
				assert.Equal(t, cx, GetComplexID(next.Ctx))
				assert.Equal(t, "GUARD", GetUserRole(next.Ctx))
				return
			}
			assert.Empty(t, GetComplexID(next.Ctx), "no debe haber identidad parcial")
			assert.Empty(t, GetUserRole(next.Ctx), "no debe haber identidad parcial")
		})
	}
}

// ---------------------------------------------------------------------------
// MW-12: ApplyEnvironmentAuth
// ---------------------------------------------------------------------------

func TestApplyEnvironmentAuth_MW12(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	t.Setenv("GATEWAY_SECRET", "")
	user := uuid.NewString()
	good := validToken(t, user, "GUARD", "")

	testCases := []struct {
		name           string
		env            string
		token          string // "" = sin cabecera
		expectedStatus int
		expectedUser   string
		expectedCalled bool
	}{
		{
			name:           "should require a token when ENV is empty",
			env:            "",
			expectedStatus: 401,
			expectedUser:   "",
			expectedCalled: false,
		},
		{
			name:           "should require a token when ENV is production",
			env:            "production",
			expectedStatus: 401,
			expectedUser:   "",
			expectedCalled: false,
		},
		{
			name:           "should load the user when ENV is production and the token is valid",
			env:            "production",
			token:          good,
			expectedStatus: 200,
			expectedUser:   user,
			expectedCalled: true,
		},
		{
			name:           "should require a token when ENV is an unknown value like staging",
			env:            "staging",
			expectedStatus: 401,
			expectedUser:   "",
			expectedCalled: false,
		},
		{
			name:           "should require a token when ENV is Development with a capital (fail-closed)",
			env:            "Development",
			expectedStatus: 401,
			expectedUser:   "",
			expectedCalled: false,
		},
		{
			name:           "should let the request pass when ENV is development and there is no token",
			env:            "development",
			expectedStatus: 200,
			expectedCalled: true,
			expectedUser:   "",
		},
		{
			name:           "should pass without a user when ENV is development and the token is invalid",
			env:            "development",
			token:          "basura",
			expectedStatus: 200,
			expectedCalled: true,
			expectedUser:   "",
		},
		{
			name:           "should load the user when ENV is development and the token is valid",
			env:            "development",
			token:          good,
			expectedStatus: 200,
			expectedUser:   user,
			expectedCalled: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENV", tc.env)
			next := &spy.Next{}
			r := chi.NewRouter()
			ApplyEnvironmentAuth(r)
			r.Get("/", next.ServeHTTP)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}

			rec := serve(r, req)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalled, next.Calls == 1)
			if tc.expectedCalled {
				assert.Equal(t, tc.expectedUser, GetUserID(next.Ctx))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// MW-13 / MW-14: casos adicionales (helpers de contexto, generación de JWT, RequireStaff)
// ---------------------------------------------------------------------------

func TestGenerateJWT_MW13(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	user, cx := uuid.NewString(), uuid.NewString()
	empty := context.Background()

	testCases := []struct {
		name             string
		check            func(t *testing.T) map[string]any
		expectedResponse map[string]any
	}{
		{
			name: "should return coherent claims with a ~24h lifetime when a JWT is generated",
			check: func(t *testing.T) map[string]any {
				before := time.Now().Unix()
				token := validToken(t, user, "ADMIN", cx)
				after := time.Now().Unix()

				c, err := ValidateJWT(token)

				require.NoError(t, err)
				keepsUserIDResult := c.UserID == user
				emailResult := c.Email
				roleResult := c.Role
				keepsComplexIDResult := c.ComplexID == cx
				assert.GreaterOrEqual(t, c.IssuedAt, before)
				assert.LessOrEqual(t, c.IssuedAt, after)
				// Margen de ±2 s alrededor de 24 h por redondeo a segundos.
				assert.InDelta(t, int64(24*time.Hour/time.Second), c.ExpiresAt-c.IssuedAt, 2)
				return map[string]any{
					"keepsUserID":    keepsUserIDResult,
					"email":          emailResult,
					"role":           roleResult,
					"keepsComplexID": keepsComplexIDResult,
				}
			},
			expectedResponse: map[string]any{
				"keepsUserID":    true,
				"email":          "u@x.co",
				"role":           "ADMIN",
				"keepsComplexID": true,
			},
		},
		{
			name: "should return empty strings when the context has no values",
			check: func(t *testing.T) map[string]any {
				emptyUserIDResult := len(GetUserID(empty)) == 0
				emptyComplexIDResult := len(GetComplexID(empty)) == 0
				emptyRoleResult := len(GetUserRole(empty)) == 0
				return map[string]any{
					"emptyUserID":    emptyUserIDResult,
					"emptyComplexID": emptyComplexIDResult,
					"emptyRole":      emptyRoleResult,
				}
			},
			expectedResponse: map[string]any{
				"emptyUserID":    true,
				"emptyComplexID": true,
				"emptyRole":      true,
			},
		},
		{
			name: "should fail when GetUserIDAsUUID has no user",
			check: func(t *testing.T) map[string]any {
				_, err := GetUserIDAsUUID(empty)
				failsResult := err != nil
				return map[string]any{
					"fails": failsResult,
				}
			},
			expectedResponse: map[string]any{
				"fails": true,
			},
		},
		{
			name: "should fail when GetComplexIDAsUUID has no complex",
			check: func(t *testing.T) map[string]any {
				_, err := GetComplexIDAsUUID(empty)
				failsResult := err != nil
				return map[string]any{
					"fails": failsResult,
				}
			},
			expectedResponse: map[string]any{
				"fails": true,
			},
		},
		{
			name: "should fail when GetUserIDAsUUID has a non-uuid value",
			check: func(t *testing.T) map[string]any {
				_, err := GetUserIDAsUUID(ctxWithUser("no-uuid", "", ""))
				failsResult := err != nil
				return map[string]any{
					"fails": failsResult,
				}
			},
			expectedResponse: map[string]any{
				"fails": true,
			},
		},
		{
			name: "should fail when GetComplexIDAsUUID has a non-uuid value",
			check: func(t *testing.T) map[string]any {
				_, err := GetComplexIDAsUUID(ctxWithUser("", "no-uuid", ""))
				failsResult := err != nil
				return map[string]any{
					"fails": failsResult,
				}
			},
			expectedResponse: map[string]any{
				"fails": true,
			},
		},
		{
			name: "should not count a non-string value as the user when it sits under the same key",
			check: func(t *testing.T) map[string]any {
				emptyUserIDResult := len(GetUserID(context.WithValue(empty, UserIDKey, 42))) == 0
				return map[string]any{
					"emptyUserID": emptyUserIDResult,
				}
			},
			expectedResponse: map[string]any{
				"emptyUserID": true,
			},
		},
		{
			name: "should return the user as uuid when the context has a valid user",
			check: func(t *testing.T) map[string]any {
				got, err := GetUserIDAsUUID(ctxWithUser(user, "", ""))

				require.NoError(t, err)
				returnsUserResult := got.String() == user
				return map[string]any{
					"returnsUser": returnsUserResult,
				}
			},
			expectedResponse: map[string]any{
				"returnsUser": true,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			response := tc.check(t)

			assert.Equal(t, tc.expectedResponse, response)
		})
	}
}

func TestRequireStaffMiddleware_MW14(t *testing.T) {
	user, cx := uuid.NewString(), uuid.NewString()

	testCases := []struct {
		name           string
		ctx            context.Context
		checker        *stub.StaffChecker
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "should return 401 when there is no user",
			ctx:            ctxWithUser("", cx, "GUARD"),
			checker:        &stub.StaffChecker{OK: true},
			expectedStatus: 401,
			expectedCalls:  0,
		},
		{
			name:           "should return 401 when the user is not a uuid",
			ctx:            ctxWithUser("x", cx, "GUARD"),
			checker:        &stub.StaffChecker{OK: true},
			expectedStatus: 401,
			expectedCalls:  0,
		},
		{
			name:           "should return 400 when the complex in the context is not a uuid",
			ctx:            ctxWithUser(user, "x", "GUARD"),
			checker:        &stub.StaffChecker{OK: true},
			expectedStatus: 400,
			expectedCalls:  0,
		},
		{
			name:           "should return 403 when the user is not staff of the complex",
			ctx:            ctxWithUser(user, cx, "GUARD"),
			checker:        &stub.StaffChecker{OK: false},
			expectedStatus: 403,
			expectedCalls:  1,
		},
		{
			name:           "should run the handler when the user is staff of the complex",
			ctx:            ctxWithUser(user, cx, "ADMIN"),
			checker:        &stub.StaffChecker{OK: true},
			expectedStatus: 200,
			expectedCalls:  1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spy.Next{}

			rec := serve(RequireStaffMiddleware(tc.checker, "GUARD", "ADMIN")(next), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx))

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalls, tc.checker.Calls)
			assert.Equal(t, tc.expectedStatus == 200, next.Calls == 1)
			if tc.expectedCalls == 1 {
				assert.Equal(t, GetUserRole(tc.ctx), tc.checker.GotRole, "el checker debe recibir el rol del claim")
			}
			if tc.expectedStatus == 403 {
				assert.Equal(t, "you are not GUARD of this complex", errorMessage(t, rec))
			}
		})
	}
}

const unitSecret = "unit-test-secret"

// ---------------------------------------------------------------------------
// Dobles
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Utilidades
// ---------------------------------------------------------------------------

func hsClaims(user string, exp time.Time) map[string]any {
	return map[string]any{"user_id": user, "email": "u@x.co", "role": "GUARD", "iat": time.Now().Unix(), "exp": exp.Unix()}
}

func validToken(t *testing.T, user, role, complexID string) string {
	t.Helper()
	tok, err := GenerateJWT(user, "u@x.co", role, complexID)
	require.NoError(t, err)
	return tok
}

// errorMessage decodifica el sobre de error del middleware.
func errorMessage(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var resp apperrors.ErrorResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), "cuerpo no es el sobre de error: %q", rec.Body.String())
	require.False(t, resp.Success, "success debe ser false: %q", rec.Body.String())
	return resp.Error.Message
}

// ctxWithUser arma un contexto con usuario (y opcionalmente complejo y rol).
func ctxWithUser(user, complexID, role string) context.Context {
	ctx := context.Background()
	if user != "" {
		ctx = context.WithValue(ctx, UserIDKey, user)
	}
	if complexID != "" {
		ctx = context.WithValue(ctx, ComplexIDKey, complexID)
	}
	if role != "" {
		ctx = context.WithValue(ctx, UserRoleKey, role)
	}
	return ctx
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}
