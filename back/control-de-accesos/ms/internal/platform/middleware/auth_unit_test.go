package middleware

// Pruebas unitarias de auth.go (componente C8) — casos MW-01…MW-14.
//
// Aislamiento (sin t.Parallel en este paquete: JWT_SECRET, GATEWAY_SECRET y ENV
// son estado global del proceso):
//   - entorno        -> fixture controlado con t.Setenv (no hay costura sin refactor).
//   - checkers       -> stubs con spy (stubComplexChecker, stubUnitChecker, stubStaffChecker).
//   - siguiente handler -> spy (spyNext) que captura el contexto recibido.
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
	"controldeaccesos/internal/testutil"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// MW-01 … MW-06: validación de tokens HS256 y cabecera Authorization
// ---------------------------------------------------------------------------

// Caso MW-01 · HS256 vencido
// Técnica: Valores límite.
// Entrada: GenerateJWTWithExpiry(-1m); exp=now-2s; exp=now+60s
// Debe hacer / esperado: token expired (función y 401 vía middleware, next 0 veces); +60 s válido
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
			name:        "MW-01a should reject the token as expired when it was generated 1 minute in the past",
			token:       generated,
			expectedErr: "token expired",
		},
		{
			name:        "MW-01b should reject the token as expired when exp is 2 seconds in the past",
			token:       testutil.ForgeHS256Token(hdr, hsClaims(user, time.Now().Add(-2*time.Second)), unitSecret),
			expectedErr: "token expired",
		},
		{
			name:  "MW-01c should accept the token when exp is 60 seconds in the future",
			token: testutil.ForgeHS256Token(hdr, hsClaims(user, time.Now().Add(60*time.Second)), unitSecret),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claims, validateErr := ValidateJWT(tc.token)
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)

			rec := serve(AuthMiddleware(next), req)

			if tc.expectedErr == "" {
				require.NoError(t, validateErr)
				assert.Equal(t, user, claims.UserID)
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, 1, next.calls)
				return
			}
			assert.EqualError(t, validateErr, tc.expectedErr)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Zero(t, next.calls)
			assert.Contains(t, errorMessage(t, rec), tc.expectedErr)
		})
	}
}

// Caso MW-02 · Firma alterada
// Técnica: Adivinación de errores.
// Entrada: payload con rol ADMIN y firma original; último carácter de firma cambiado; otra clave;
// firma vacía
// Debe hacer / esperado: invalid signature; control positivo del token íntegro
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
			name:        "MW-02a should return invalid signature when the payload changed but the signature is the original",
			token:       parts[0] + "." + testutil.EncodeSegment(elevated) + "." + parts[2],
			expectedErr: "invalid signature",
		},
		{
			name:        "MW-02b should return invalid signature when the last signature character changed",
			token:       parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-1] + string(replacement),
			expectedErr: "invalid signature",
		},
		{
			name:        "MW-02c should return invalid signature when it was signed with another key",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS256", "typ": "JWT"}, hsClaims(user, time.Now().Add(time.Hour)), "otra-clave"),
			expectedErr: "invalid signature",
		},
		{
			name:        "MW-02d should return invalid signature when the signature is empty",
			token:       parts[0] + "." + parts[1] + ".",
			expectedErr: "invalid signature",
		},
		{
			name:  "should accept the intact token when nothing was tampered (positive control)",
			token: good,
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

// Caso MW-03 · alg/typ no permitidos
// Técnica: Partición en clases de equivalencia.
// Entrada: none sin firma, HS512 con firma válida, hs256, alg ausente, typ:JWS, typ ausente, RS256
// sin configurar
// Debe hacer / esperado: unsupported JWT algorithm / unsupported JWT type; typ ausente aceptado;
// RS256 sin configurar rechazado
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
			name:        "MW-03a should reject with unsupported algorithm when alg is none without signature",
			token:       testutil.EncodeSegment(map[string]any{"alg": "none", "typ": "JWT"}) + "." + testutil.EncodeSegment(claims) + ".",
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "MW-03b should reject with unsupported algorithm when alg is HS512 with a valid signature",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS512", "typ": "JWT"}, claims, unitSecret),
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "MW-03c should reject with unsupported algorithm when alg is lowercase hs256",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "hs256", "typ": "JWT"}, claims, unitSecret),
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "MW-03d should reject with unsupported algorithm when alg is missing",
			token:       testutil.ForgeHS256Token(map[string]any{"typ": "JWT"}, claims, unitSecret),
			expectedErr: "unsupported JWT algorithm",
		},
		{
			name:        "MW-03e should reject with unsupported type when typ is JWS",
			token:       testutil.ForgeHS256Token(map[string]any{"alg": "HS256", "typ": "JWS"}, claims, unitSecret),
			expectedErr: "unsupported JWT type",
		},
		{
			name:  "MW-03f should accept the token when typ is missing",
			token: testutil.ForgeHS256Token(map[string]any{"alg": "HS256"}, claims, unitSecret),
		},
		{
			name:     "MW-03g should reject the token when RS256 is not configured",
			token:    testutil.ForgeHS256Token(map[string]any{"alg": "RS256", "typ": "JWT"}, claims, unitSecret),
			anyError: true,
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

// Caso MW-04 · Formato
// Técnica: Partición en clases de equivalencia, Valores límite.
// Entrada: "", 1, 2, 4 partes; cabecera no base64 / no JSON; payload no base64 / no JSON
// Debe hacer / esperado: invalid token format / failed to decode header / failed to parse header /
// failed to decode payload / failed to parse claims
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
			name:        "MW-04a should return invalid token format when the token is empty",
			token:       "",
			expectedErr: "invalid token format",
		},
		{
			name:        "MW-04b should return invalid token format when the token has one part",
			token:       "abc",
			expectedErr: "invalid token format",
		},
		{
			name:        "MW-04c should return invalid token format when the token has two parts",
			token:       okHdr + "." + okPayload,
			expectedErr: "invalid token format",
		},
		{
			name:        "MW-04d should return invalid token format when the token has four parts",
			token:       okHdr + "." + okPayload + ".x.y",
			expectedErr: "invalid token format",
		},
		{
			name:        "MW-04e should fail to decode the header when it is not base64",
			token:       "***." + okPayload + ".sig",
			expectedErr: "failed to decode header",
		},
		{
			name:        "MW-04f should fail to parse the header when it is base64 but not json",
			token:       notJSON + "." + okPayload + ".sig",
			expectedErr: "failed to parse header",
		},
		{
			name:        "MW-04g should fail to decode the payload when it is not base64",
			token:       okHdr + ".***.sig",
			expectedErr: "failed to decode payload",
		},
		{
			name:        "MW-04h should fail to parse the claims when the payload is base64 but not json",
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

// Caso MW-05 · JWT_SECRET vacío (fail-closed)
// Técnica: Adivinación de errores.
// Entrada: token forjado con clave "" ; GenerateJWT
// Debe hacer / esperado: JWT_SECRET not configured en validar y generar; 401 en middleware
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
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+forged)

			_, validateErr := ValidateJWT(forged)
			token, generateErr := GenerateJWT(user, "u@x.co", "GUARD", "")
			rec := serve(AuthMiddleware(next), req)

			assert.EqualError(t, validateErr, tc.expectedErr)
			assert.EqualError(t, generateErr, tc.expectedErr)
			assert.Empty(t, token)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Zero(t, next.calls)
		})
	}
}

// Caso MW-06 · Cabecera Authorization
// Técnica: Partición en clases de equivalencia.
// Entrada: ausente, Token x, Bearer, Bearer a b, bearer x, Bearer basura, válido
// Debe hacer / esperado: 401 con mensaje exacto; válido → 200 y ctx con user/complex/role/email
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
			name:           "MW-06a should return 401 when the header is missing",
			expectedStatus: 401,
			expectedMsg:    "Missing authorization header",
		},
		{
			name:           "MW-06b should return 401 when the scheme is Token",
			header:         "Token " + good,
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "MW-06c should return 401 when Bearer has no token",
			header:         "Bearer",
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "MW-06d should return 401 when Bearer has two tokens",
			header:         "Bearer a b",
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "MW-06e should return 401 when the scheme is lowercase",
			header:         "bearer " + good,
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid authorization header format",
		},
		{
			name:           "MW-06f should return 401 when Bearer carries a garbage token",
			header:         "Bearer basura",
			setHeader:      true,
			expectedStatus: 401,
			expectedMsg:    "Invalid token:",
		},
		{
			name:           "MW-06g should return 200 and load the identity when the Bearer token is valid",
			header:         "Bearer " + good,
			setHeader:      true,
			expectedStatus: 200,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.setHeader {
				req.Header.Set("Authorization", tc.header)
			}

			rec := serve(AuthMiddleware(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.calls, "next no debe ejecutarse")
				assert.Contains(t, errorMessage(t, rec), tc.expectedMsg)
				return
			}
			require.Equal(t, 1, next.calls)
			assert.Equal(t, user, GetUserID(next.ctx))
			assert.Equal(t, cx, GetComplexID(next.ctx))
			assert.Equal(t, "GUARD", GetUserRole(next.ctx))
			email, _ := next.ctx.Value(EmailKey).(string)
			assert.Equal(t, "u@x.co", email)
		})
	}
}

// ---------------------------------------------------------------------------
// MW-07: identidad inyectada por el gateway (complementa MW-E1..E4)
// ---------------------------------------------------------------------------

// Caso MW-07 · Identidad del gateway
// Técnica: Tabla de decisión.
// Entrada: secreto errado / prefijo más largo; sin X-User-ID; X-Complex-ID inválido; rol " guard
// "; sin rol; secreto errado + JWT válido; secreto ok + JWT válido
// Debe hacer / esperado: 401 con mensaje; rol normalizado GUARD; sin rol no hay clave en ctx;
// secreto errado no cae al JWT; gateway gana al JWT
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
			name:           "MW-07a should return 401 when the gateway secret is wrong",
			headers:        map[string]string{"X-Gateway-Secret": "otro", "X-User-ID": user},
			expectedStatus: 401,
			expectedMsg:    notGateway,
		},
		{
			name:           "MW-07b should return 401 when the secret has the right prefix but is longer",
			headers:        map[string]string{"X-Gateway-Secret": "gw-unit-secret-x", "X-User-ID": user},
			expectedStatus: 401,
			expectedMsg:    notGateway,
		},
		{
			name:           "MW-07c should return 401 when the secret is right but X-User-ID is missing",
			headers:        map[string]string{"X-Gateway-Secret": "gw-unit-secret"},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
		},
		{
			name:           "MW-07d should return 401 when X-Complex-ID is invalid",
			headers:        map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "X-Complex-ID": "no-uuid"},
			expectedStatus: 401,
			expectedMsg:    "invalid complex ID format",
		},
		{
			name:            "MW-07e should normalize the role to GUARD when it has spaces and lowercase",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "X-Complex-ID": cx, "X-Complex-Role": "  guard "},
			expectedStatus:  200,
			expectedUser:    user,
			expectedComplex: cx,
			expectedRole:    "GUARD",
		},
		{
			name:            "MW-07f should not set a role in the context when no role is sent",
			headers:         map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "X-Complex-ID": cx},
			expectedStatus:  200,
			expectedUser:    user,
			expectedComplex: cx,
		},
		{
			name:           "MW-07g should return 401 and not fall back to a valid JWT when the gateway secret is wrong",
			headers:        map[string]string{"X-Gateway-Secret": "otro", "X-User-ID": user, "Authorization": "Bearer " + validJWT},
			expectedStatus: 401,
			expectedMsg:    notGateway,
		},
		{
			name:           "MW-07h should prefer the gateway identity when a valid JWT is also sent",
			headers:        map[string]string{"X-Gateway-Secret": "gw-unit-secret", "X-User-ID": user, "Authorization": "Bearer " + validJWT},
			expectedStatus: 200,
			expectedUser:   user,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}

			rec := serve(AuthMiddleware(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.calls, "next no debe ejecutarse")
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			require.Equal(t, 1, next.calls)
			assert.Equal(t, tc.expectedUser, GetUserID(next.ctx))
			assert.Equal(t, tc.expectedComplex, GetComplexID(next.ctx))
			assert.Equal(t, tc.expectedRole, GetUserRole(next.ctx))
		})
	}
}

// ---------------------------------------------------------------------------
// MW-08 / MW-08b: RequireComplexAccessMiddleware
// ---------------------------------------------------------------------------

// Caso MW-08 · RequireComplexAccess
// Técnica: Tabla de decisión.
// Entrada: sin usuario; usuario no UUID; sin complejo; complejo inválido; checker error (también
// con ok=true); no pertenece; pertenece
// Debe hacer / esperado: 401/401/400/400/500/500/403/200; checker 0 llamadas en los 4 primeros; el
// checker recibe user y complex parseados; ctx con ComplexIDKey
func TestRequireComplexAccessMiddleware_MW08(t *testing.T) {
	user, cx := uuid.New(), uuid.New()
	boom := errors.New("db down")

	testCases := []struct {
		name           string
		ctxUser        string
		complexHeader  string
		checker        *stubComplexChecker
		expectedStatus int
		expectedMsg    string
		expectedCalls  int
	}{
		{
			name:           "MW-08a should return 401 when there is no user",
			complexHeader:  cx.String(),
			checker:        &stubComplexChecker{ok: true},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
		},
		{
			name:           "MW-08b should return 401 when the user is not a uuid",
			ctxUser:        "admin",
			complexHeader:  cx.String(),
			checker:        &stubComplexChecker{ok: true},
			expectedStatus: 401,
			expectedMsg:    "invalid user ID",
		},
		{
			name:           "MW-08c should return 400 when there is no complex",
			ctxUser:        user.String(),
			checker:        &stubComplexChecker{ok: true},
			expectedStatus: 400,
			expectedMsg:    "complex ID is required",
		},
		{
			name:           "MW-08d should return 400 when the complex is invalid",
			ctxUser:        user.String(),
			complexHeader:  "xyz",
			checker:        &stubComplexChecker{ok: true},
			expectedStatus: 400,
			expectedMsg:    "invalid complex ID format",
		},
		{
			name:           "MW-08e should return 500 when the checker fails",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stubComplexChecker{err: boom},
			expectedStatus: 500,
			expectedMsg:    "failed to verify complex access",
			expectedCalls:  1,
		},
		{
			name:           "MW-08f should still return 500 when the checker fails even with ok=true",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stubComplexChecker{ok: true, err: boom},
			expectedStatus: 500,
			expectedMsg:    "failed to verify complex access",
			expectedCalls:  1,
		},
		{
			name:           "MW-08g should return 403 when the user does not belong to the complex",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stubComplexChecker{ok: false},
			expectedStatus: 403,
			expectedMsg:    "you do not have access to this complex",
			expectedCalls:  1,
		},
		{
			name:           "MW-08h should run the handler when the user belongs to the complex",
			ctxUser:        user.String(),
			complexHeader:  cx.String(),
			checker:        &stubComplexChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctxWithUser(tc.ctxUser, "", ""))
			if tc.complexHeader != "" {
				req.Header.Set("X-Complex-ID", tc.complexHeader)
			}

			rec := serve(RequireComplexAccessMiddleware(tc.checker)(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalls, tc.checker.calls)
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.calls, "next no debe ejecutarse")
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			assert.Equal(t, 1, next.calls)
			assert.Equal(t, cx.String(), GetComplexID(next.ctx))
			assert.Equal(t, user, tc.checker.gotUser)
			assert.Equal(t, cx, tc.checker.gotComplex)
			assert.Equal(t, user.String(), GetUserID(next.ctx), "el usuario debe conservarse en el contexto")
		})
	}
}

// Caso MW-08b · Precedencia extractComplexID
// Técnica: Tabla de decisión.
// Entrada: 6 fuentes con UUID distintos (11 combinaciones)
// Debe hacer / esperado: Gana la primera no vacía (el checker recibe ese UUID); primera inválida →
// 400 aunque haya posterior válida; posteriores inválidas ignoradas si la primera es válida;
// ninguna → complex ID is required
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
			name:            "MW-08b-1 should pick the complexId url param when every source is present",
			in:              sources{ids[0], ids[1], ids[2], ids[3], ids[4], ids[5]},
			expectedComplex: ids[0],
		},
		{
			name:            "MW-08b-2 should pick complex_id when there is no complexId param",
			in:              sources{"", ids[1], ids[2], ids[3], ids[4], ids[5]},
			expectedComplex: ids[1],
		},
		{
			name:            "MW-08b-3 should pick the claim when there are no url params",
			in:              sources{"", "", ids[2], ids[3], ids[4], ids[5]},
			expectedComplex: ids[2],
		},
		{
			name:            "MW-08b-4 should pick the header when there is no claim",
			in:              sources{"", "", "", ids[3], ids[4], ids[5]},
			expectedComplex: ids[3],
		},
		{
			name:            "MW-08b-5 should pick the complex_id query when there is no header",
			in:              sources{"", "", "", "", ids[4], ids[5]},
			expectedComplex: ids[4],
		},
		{
			name:            "MW-08b-6 should pick the complexId query when it is the only source",
			in:              sources{"", "", "", "", "", ids[5]},
			expectedComplex: ids[5],
		},
		{
			name:        "MW-08b-7 should return 400 when the url param is invalid even if the claim is valid",
			in:          sources{"basura", "", ids[2], "", "", ""},
			expectedMsg: "invalid complex ID format",
		},
		{
			name:        "MW-08b-8 should return 400 when the claim is invalid even if the header is valid",
			in:          sources{"", "", "basura", ids[3], "", ""},
			expectedMsg: "invalid complex ID format",
		},
		{
			name:        "MW-08b-9 should return 400 when the header is invalid even if the query is valid",
			in:          sources{"", "", "", "basura", ids[4], ""},
			expectedMsg: "invalid complex ID format",
		},
		{
			name:            "MW-08b-10 should ignore later invalid candidates when an earlier one is valid",
			in:              sources{"", "", ids[2], "basura", "basura", "basura"},
			expectedComplex: ids[2],
		},
		{
			name:        "MW-08b-11 should return 400 when there is no source at all",
			in:          sources{},
			expectedMsg: "complex ID is required",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			checker := &stubComplexChecker{ok: true}
			next := &spyNext{}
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
				assert.Zero(t, checker.calls)
				assert.Zero(t, next.calls)
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			assert.Equal(t, 200, rec.Code)
			assert.Equal(t, tc.expectedComplex, checker.gotComplex.String())
			assert.Equal(t, tc.expectedComplex, GetComplexID(next.ctx))
		})
	}
}

// ---------------------------------------------------------------------------
// MW-09: RequireUnitAccessMiddleware
// ---------------------------------------------------------------------------

// Caso MW-09 · RequireUnitAccess
// Técnica: Tabla de decisión.
// Entrada: análogo a MW-08 + las 4 fuentes de unidad y precedencia
// Debe hacer / esperado: 401/401/400/400/500/403/200; mapeo de cada fuente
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
		checker        *stubUnitChecker
		expectedStatus int
		expectedMsg    string
		expectedCalls  int
		expectedUnit   uuid.UUID
	}{
		{
			name:           "MW-09a should return 401 when there is no user",
			urlUnitId:      unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
		},
		{
			name:           "MW-09b should return 401 when the user is not a uuid",
			ctxUser:        "admin",
			urlUnitId:      unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 401,
			expectedMsg:    "authentication required",
		},
		{
			name:           "MW-09c should return 400 when there is no unit",
			ctxUser:        user.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 400,
			expectedMsg:    "unit ID is required",
		},
		{
			name:           "MW-09d should return 400 when the unit is invalid",
			ctxUser:        user.String(),
			urlUnitId:      "xyz",
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 400,
			expectedMsg:    "invalid unit ID format",
		},
		{
			name:           "MW-09e should return 500 when the checker fails",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			checker:        &stubUnitChecker{err: boom},
			expectedStatus: 500,
			expectedMsg:    "failed to verify unit access",
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09f should return 403 when the user does not belong to the unit",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			checker:        &stubUnitChecker{ok: false},
			expectedStatus: 403,
			expectedMsg:    "you do not have access to this unit",
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09g should run the handler when the unitId url param belongs to the user",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09h should read the unit_id url param when it is the only source",
			ctxUser:        user.String(),
			urlUnit_id:     unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09i should read the unit_id query when it is the only source",
			ctxUser:        user.String(),
			qUnit_id:       unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09j should read the unitId query when it is the only source",
			ctxUser:        user.String(),
			qUnitId:        unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09k should prefer the url param over the query when both are present",
			ctxUser:        user.String(),
			urlUnitId:      unit.String(),
			qUnit_id:       other.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
			expectedUnit:   unit,
		},
		{
			name:           "MW-09l should return 400 when the first candidate is invalid even if the query is valid",
			ctxUser:        user.String(),
			urlUnitId:      "basura",
			qUnit_id:       unit.String(),
			checker:        &stubUnitChecker{ok: true},
			expectedStatus: 400,
			expectedMsg:    "invalid unit ID format",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}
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
			assert.Equal(t, tc.expectedCalls, tc.checker.calls)
			if tc.expectedCalls > 0 {
				assert.Equal(t, tc.expectedUnit, tc.checker.gotUnit)
				assert.Equal(t, user, tc.checker.gotUser)
			}
			if tc.expectedStatus != 200 {
				assert.Zero(t, next.calls, "next no debe ejecutarse")
				assert.Equal(t, tc.expectedMsg, errorMessage(t, rec))
				return
			}
			assert.Equal(t, 1, next.calls)
		})
	}
}

// ---------------------------------------------------------------------------
// MW-10: RequireRoleMiddleware
// ---------------------------------------------------------------------------

// Caso MW-10 · RequireRole
// Técnica: Partición en clases de equivalencia.
// Entrada: rol en lista (1.º/2.º), fuera, sin rol, lista vacía, guard vs GUARD
// Debe hacer / esperado: 200 / 403 con mensaje; next 0 veces en 403
func TestRequireRoleMiddleware_MW10(t *testing.T) {
	testCases := []struct {
		name           string
		role           string
		allowed        []string
		expectedStatus int
	}{
		{
			name:           "MW-10a should run the handler when the role is in the list",
			role:           "GUARD",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 200,
		},
		{
			name:           "MW-10b should run the handler when the role is the second of the list",
			role:           "ADMIN",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 200,
		},
		{
			name:           "MW-10c should return 403 when the role is not in the list",
			role:           "RESIDENT",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 403,
		},
		{
			name:           "MW-10d should return 403 when there is no role in the context",
			role:           "",
			allowed:        []string{"GUARD", "ADMIN"},
			expectedStatus: 403,
		},
		{
			name:           "MW-10e should return 403 when the allowed list is empty",
			role:           "ADMIN",
			allowed:        nil,
			expectedStatus: 403,
		},
		{
			name:           "MW-10f should return 403 when the role differs only by case",
			role:           "guard",
			allowed:        []string{"GUARD"},
			expectedStatus: 403,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctxWithUser("", "", tc.role))

			rec := serve(RequireRoleMiddleware(tc.allowed...)(next), req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus == 200 {
				assert.Equal(t, 1, next.calls)
				return
			}
			assert.Zero(t, next.calls, "next no debe ejecutarse")
			assert.Equal(t, "your role does not have access to this operation", errorMessage(t, rec))
		})
	}
}

// ---------------------------------------------------------------------------
// MW-11: OptionalAuthMiddleware
// ---------------------------------------------------------------------------

// Caso MW-11 · OptionalAuth
// Técnica: Partición en clases de equivalencia.
// Entrada: sin cabecera, basura, vencido, firma alterada, esquema Token, válido
// Debe hacer / esperado: siempre 200 y next 1 vez; usuario en ctx solo con token válido; sin
// identidad parcial en los demás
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
			name:      "MW-11a should continue without identity when there is no header",
			header:    "",
			setHeader: false,
		},
		{
			name:      "MW-11b should continue without identity when the token is garbage",
			header:    "Bearer basura",
			setHeader: true,
		},
		{
			name:      "MW-11c should continue without identity when the token is expired",
			header:    "Bearer " + expired,
			setHeader: true,
		},
		{
			name:      "MW-11d should continue without identity when the signature was tampered",
			header:    "Bearer " + tampered,
			setHeader: true,
		},
		{
			name:      "MW-11e should continue without identity when the scheme is not Bearer",
			header:    "Token " + good,
			setHeader: true,
		},
		{
			name:         "MW-11f should load the identity when the token is valid",
			header:       "Bearer " + good,
			setHeader:    true,
			expectedUser: user,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.setHeader {
				req.Header.Set("Authorization", tc.header)
			}

			rec := serve(OptionalAuthMiddleware(next), req)

			assert.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, 1, next.calls)
			assert.Equal(t, tc.expectedUser, GetUserID(next.ctx))
			if tc.expectedUser != "" {
				assert.Equal(t, cx, GetComplexID(next.ctx))
				assert.Equal(t, "GUARD", GetUserRole(next.ctx))
				return
			}
			assert.Empty(t, GetComplexID(next.ctx), "no debe haber identidad parcial")
			assert.Empty(t, GetUserRole(next.ctx), "no debe haber identidad parcial")
		})
	}
}

// ---------------------------------------------------------------------------
// MW-12: ApplyEnvironmentAuth
// ---------------------------------------------------------------------------

// Caso MW-12 · ApplyEnvironmentAuth
// Técnica: Partición en clases de equivalencia.
// Entrada: ENV "", production, staging, Development, development × sin/ inválido/ válido token
// (router chi real)
// Debe hacer / esperado: todo salvo development exacto exige token (401); development: pasa sin
// token, token inválido sin usuario, válido con usuario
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
			name:           "MW-12a should require a token when ENV is empty",
			env:            "",
			expectedStatus: 401,
		},
		{
			name:           "MW-12b should require a token when ENV is production",
			env:            "production",
			expectedStatus: 401,
		},
		{
			name:           "MW-12c should load the user when ENV is production and the token is valid",
			env:            "production",
			token:          good,
			expectedStatus: 200,
			expectedUser:   user,
			expectedCalled: true,
		},
		{
			name:           "MW-12d should require a token when ENV is an unknown value like staging",
			env:            "staging",
			expectedStatus: 401,
		},
		{
			name:           "MW-12e should require a token when ENV is Development with a capital (fail-closed)",
			env:            "Development",
			expectedStatus: 401,
		},
		{
			name:           "MW-12f should let the request pass when ENV is development and there is no token",
			env:            "development",
			expectedStatus: 200,
			expectedCalled: true,
		},
		{
			name:           "MW-12g should pass without a user when ENV is development and the token is invalid",
			env:            "development",
			token:          "basura",
			expectedStatus: 200,
			expectedCalled: true,
		},
		{
			name:           "MW-12h should load the user when ENV is development and the token is valid",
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
			next := &spyNext{}
			r := chi.NewRouter()
			ApplyEnvironmentAuth(r)
			r.Get("/", next.ServeHTTP)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}

			rec := serve(r, req)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalled, next.calls == 1)
			if tc.expectedCalled {
				assert.Equal(t, tc.expectedUser, GetUserID(next.ctx))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// MW-13 / MW-14: casos adicionales (helpers de contexto, generación de JWT, RequireStaff)
// ---------------------------------------------------------------------------

// Caso MW-13 · Generación JWT y getters de contexto (caso adicional, no estaba en el plan)
// Técnica: Partición en clases de equivalencia.
// Entrada: claims del token, iat/exp ≈ 24 h (±2 s), ctx vacío, valores no UUID, valor no string
// bajo la clave
// Debe hacer / esperado: claims coherentes; getters devuelven "" / error
func TestGenerateJWT_MW13(t *testing.T) {
	t.Setenv("JWT_SECRET", unitSecret)
	user, cx := uuid.NewString(), uuid.NewString()
	empty := context.Background()

	testCases := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "should return coherent claims with a ~24h lifetime when a JWT is generated",
			check: func(t *testing.T) {
				before := time.Now().Unix()
				token := validToken(t, user, "ADMIN", cx)
				after := time.Now().Unix()

				c, err := ValidateJWT(token)

				require.NoError(t, err)
				assert.Equal(t, user, c.UserID)
				assert.Equal(t, "u@x.co", c.Email)
				assert.Equal(t, "ADMIN", c.Role)
				assert.Equal(t, cx, c.ComplexID)
				assert.GreaterOrEqual(t, c.IssuedAt, before)
				assert.LessOrEqual(t, c.IssuedAt, after)
				// Margen de ±2 s alrededor de 24 h por redondeo a segundos.
				assert.InDelta(t, int64(24*time.Hour/time.Second), c.ExpiresAt-c.IssuedAt, 2)
			},
		},
		{
			name: "should return empty strings when the context has no values",
			check: func(t *testing.T) {
				assert.Empty(t, GetUserID(empty))
				assert.Empty(t, GetComplexID(empty))
				assert.Empty(t, GetUserRole(empty))
			},
		},
		{
			name: "should fail when GetUserIDAsUUID has no user",
			check: func(t *testing.T) {
				_, err := GetUserIDAsUUID(empty)
				assert.Error(t, err)
			},
		},
		{
			name: "should fail when GetComplexIDAsUUID has no complex",
			check: func(t *testing.T) {
				_, err := GetComplexIDAsUUID(empty)
				assert.Error(t, err)
			},
		},
		{
			name: "should fail when GetUserIDAsUUID has a non-uuid value",
			check: func(t *testing.T) {
				_, err := GetUserIDAsUUID(ctxWithUser("no-uuid", "", ""))
				assert.Error(t, err)
			},
		},
		{
			name: "should fail when GetComplexIDAsUUID has a non-uuid value",
			check: func(t *testing.T) {
				_, err := GetComplexIDAsUUID(ctxWithUser("", "no-uuid", ""))
				assert.Error(t, err)
			},
		},
		{
			name: "should not count a non-string value as the user when it sits under the same key",
			check: func(t *testing.T) {
				assert.Empty(t, GetUserID(context.WithValue(empty, UserIDKey, 42)))
			},
		},
		{
			name: "should return the user as uuid when the context has a valid user",
			check: func(t *testing.T) {
				got, err := GetUserIDAsUUID(ctxWithUser(user, "", ""))

				require.NoError(t, err)
				assert.Equal(t, user, got.String())
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t)
		})
	}
}

// Caso MW-14 · Ramas de RequireStaff no cubiertas por E5-E7 (extra)
// Técnica: Tabla de decisión.
// Entrada: sin usuario, usuario no UUID, complejo no UUID, no staff, staff
// Debe hacer / esperado: 401/401/400/403 (mensaje you are not GUARD of this complex)/200; el
// checker recibe el rol del claim
func TestRequireStaffMiddleware_MW14(t *testing.T) {
	user, cx := uuid.NewString(), uuid.NewString()

	testCases := []struct {
		name           string
		ctx            context.Context
		checker        *stubStaffChecker
		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "MW-14a should return 401 when there is no user",
			ctx:            ctxWithUser("", cx, "GUARD"),
			checker:        &stubStaffChecker{ok: true},
			expectedStatus: 401,
		},
		{
			name:           "MW-14b should return 401 when the user is not a uuid",
			ctx:            ctxWithUser("x", cx, "GUARD"),
			checker:        &stubStaffChecker{ok: true},
			expectedStatus: 401,
		},
		{
			name:           "MW-14c should return 400 when the complex in the context is not a uuid",
			ctx:            ctxWithUser(user, "x", "GUARD"),
			checker:        &stubStaffChecker{ok: true},
			expectedStatus: 400,
		},
		{
			name:           "MW-14d should return 403 when the user is not staff of the complex",
			ctx:            ctxWithUser(user, cx, "GUARD"),
			checker:        &stubStaffChecker{ok: false},
			expectedStatus: 403,
			expectedCalls:  1,
		},
		{
			name:           "MW-14e should run the handler when the user is staff of the complex",
			ctx:            ctxWithUser(user, cx, "ADMIN"),
			checker:        &stubStaffChecker{ok: true},
			expectedStatus: 200,
			expectedCalls:  1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			next := &spyNext{}

			rec := serve(RequireStaffMiddleware(tc.checker, "GUARD", "ADMIN")(next), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx))

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalls, tc.checker.calls)
			assert.Equal(t, tc.expectedStatus == 200, next.calls == 1)
			if tc.expectedCalls == 1 {
				assert.Equal(t, GetUserRole(tc.ctx), tc.checker.gotRole, "el checker debe recibir el rol del claim")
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

// spyNext es un SPY del handler siguiente: registra si se invocó y el contexto
// con el que se invocó.
type spyNext struct {
	calls int
	ctx   context.Context
}

func (s *spyNext) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	s.calls++
	s.ctx = r.Context()
}

// stubComplexChecker es un STUB (respuesta fija) con SPY de argumentos. Supone
// que el middleware llama a IsUserAssociatedWithComplex exactamente con el
// usuario y el complejo ya parseados.
type stubComplexChecker struct {
	ok         bool
	err        error
	calls      int
	gotUser    uuid.UUID
	gotComplex uuid.UUID
}

func (s *stubComplexChecker) IsUserAssociatedWithComplex(_ context.Context, u, c uuid.UUID) (bool, error) {
	s.calls++
	s.gotUser, s.gotComplex = u, c
	return s.ok, s.err
}

// stubUnitChecker: igual que el anterior, para unidades.
type stubUnitChecker struct {
	ok      bool
	err     error
	calls   int
	gotUser uuid.UUID
	gotUnit uuid.UUID
}

func (s *stubUnitChecker) IsUserAssociatedWithUnit(_ context.Context, u, unit uuid.UUID) (bool, error) {
	s.calls++
	s.gotUser, s.gotUnit = u, unit
	return s.ok, s.err
}

// stubStaffChecker: STUB + SPY para RequireStaffMiddleware (ramas que no cubren
// los casos existentes MW-E5..E7).
type stubStaffChecker struct {
	ok      bool
	calls   int
	gotRole string
}

func (s *stubStaffChecker) IsStaffOfComplex(_ context.Context, _, _ uuid.UUID, role string) (bool, error) {
	s.calls++
	s.gotRole = role
	return s.ok, nil
}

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
