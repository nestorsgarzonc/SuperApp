package middleware

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Caso MW-S1 · Validación RS256 (semiintegración)
// Técnica: Partición en clases de equivalencia.
// Entrada: JWKS real
// Debe hacer / esperado: —
// Usa un servidor JWKS real (httptest.Server), claves RSA 2048 y los globales verifier/roleResolver: no es unitario estricto.
func TestMWS1_ValidacionRS256(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	setupRS256(t, key, "k1")
	user := uuid.NewString()
	mutate := func(f func(map[string]any)) map[string]any { c := goodClaims(user); f(c); return c }

	testCases := []struct {
		name       string
		token      string
		expectedOK bool
	}{
		{name: "should accept the token when it is valid", token: signRS256(t, key, "k1", goodClaims(user)), expectedOK: true},
		{name: "should reject the token when the issuer is wrong", token: signRS256(t, key, "k1", mutate(func(c map[string]any) { c["iss"] = "http://evil" }))},
		{name: "should reject the token when the audience is wrong", token: signRS256(t, key, "k1", mutate(func(c map[string]any) { c["aud"] = []string{"other"} }))},
		{name: "should reject the token when it is expired", token: signRS256(t, key, "k1", mutate(func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }))},
		{name: "should reject the token when it has no exp", token: signRS256(t, key, "k1", mutate(func(c map[string]any) { delete(c, "exp") }))},
		{name: "should reject the token when the subject is not a uuid", token: signRS256(t, key, "k1", mutate(func(c map[string]any) { c["sub"] = "admin" }))},
		{name: "should reject the token when it is signed by another key", token: signRS256(t, other, "k1", goodClaims(user))},
		{name: "should reject the token when the kid is unknown", token: signRS256(t, key, "zzz", goodClaims(user))},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			claims, err := ValidateJWTContext(context.Background(), tc.token)

			if !tc.expectedOK {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, user, claims.UserID)
			assert.True(t, claims.fromJWKS)
		})
	}
}

// Caso MW-S2 · RS256 deshabilitado (semiint.)
// Técnica: Adivinación de errores.
// Entrada: —
// Debe hacer / esperado: rechazo
// Depende del global verifier (nil por defecto); usa clave RSA 2048 real.
func TestMWS2_RS256DeshabilitadoSeRechaza(t *testing.T) {
	testCases := []struct {
		name string
	}{
		{name: "should reject an RS256 token when RS256 is not configured"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			key, _ := rsa.GenerateKey(rand.Reader, 2048)

			_, err := ValidateJWTContext(context.Background(), signRS256(t, key, "k1", goodClaims(uuid.NewString())))

			assert.Error(t, err)
		})
	}
}

// Caso MW-S3 · Complejo y rol RS256 (semiint.)
// Técnica: Tabla de decisión.
// Entrada: —
// Debe hacer / esperado: —
// Usa servidor JWKS real y asigna el global roleResolver.
func TestMWS3_RS256ComplejoYRol(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	setupRS256(t, key, "k1")
	user, member, stranger := uuid.New(), uuid.New(), uuid.New()
	roleResolver = func(_ context.Context, u, c uuid.UUID) (string, bool, error) {
		if u == user && c == member {
			return "guard", true, nil
		}
		return "", false, nil
	}
	token := signRS256(t, key, "k1", goodClaims(user.String()))

	testCases := []struct {
		name           string
		complex        string
		expectedStatus int
		expectedRole   string
	}{
		{name: "should return 200 with the GUARD role when the user is a member of the complex", complex: member.String(), expectedStatus: 200, expectedRole: "GUARD"},
		{name: "should return 403 when the user is not a member of the complex", complex: stranger.String(), expectedStatus: 403},
		{name: "should return 400 when the complex id is malformed", complex: "x", expectedStatus: 400},
		{name: "should return 200 without a role when there is no complex", complex: "", expectedStatus: 200},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h, s := gatewayHandler(AuthMiddleware)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if tc.complex != "" {
				req.Header.Set("X-Complex-ID", tc.complex)
			}
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus == 200 {
				assert.Equal(t, user.String(), s.userID)
				assert.Equal(t, tc.expectedRole, s.role)
			}
		})
	}
}

const (
	testIssuer   = "http://auth.test"
	testAudience = "superapp-api"
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func signRS256(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	p, _ := json.Marshal(claims)
	msg := b64(h) + "." + b64(p)
	sum := sha256.Sum256([]byte(msg))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	require.NoError(t, err)
	return msg + "." + b64(sig)
}

func setupRS256(t *testing.T, key *rsa.PrivateKey, kid string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)
	require.NoError(t, ConfigureRS256(RS256Config{JWKSURL: srv.URL, Issuer: testIssuer, Audience: testAudience}))
	t.Cleanup(func() { verifierMu.Lock(); verifier = nil; verifierMu.Unlock(); roleResolver = nil })
}

func goodClaims(user string) map[string]any {
	now := time.Now()
	return map[string]any{"iss": testIssuer, "aud": []string{testAudience}, "sub": user, "sid": "s1",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Minute).Unix()}
}
