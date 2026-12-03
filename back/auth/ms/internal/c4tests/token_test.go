package c4tests

import (
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authjwt "superapp/auth/internal/infrastructure/security/jwt"
	"superapp/auth/internal/testutil"
)

const (
	tkIssuer   = "https://auth.example.test"
	tkAudience = "superapp-api"
)

func TestTokens_Issue(t *testing.T) {
	testCases := []struct {
		name           string
		ttl            time.Duration
		expectedClaims []string
	}{
		{
			name:           "should carry every expected claim signed with RS256 when issuing",
			ttl:            15 * time.Minute,
			expectedClaims: []string{"iss", "sub", "aud", "iat", "nbf", "exp", "sid", "jti"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := testutil.WriteRSAKey(t, 2048)
			tokens := loadTokens(t, path, tkIssuer, tkAudience, tc.ttl)

			raw, expires, err := tokens.Issue("user-1", "session-1")

			require.NoError(t, err)
			claims, err := tokens.Verify(raw)
			require.NoError(t, err)
			assert.Equal(t, "user-1", claims.Subject)
			assert.Equal(t, "session-1", claims.SessionID)
			assert.InDelta(t, tc.ttl.Seconds(), time.Until(expires).Seconds(), 60)
			parsed, _, err := gojwt.NewParser().ParseUnverified(raw, gojwt.MapClaims{})
			require.NoError(t, err)
			body := parsed.Claims.(gojwt.MapClaims)
			for _, claim := range tc.expectedClaims {
				assert.Contains(t, body, claim)
			}
			assert.Equal(t, tkIssuer, body["iss"])
			assert.Equal(t, "RS256", parsed.Method.Alg())
		})
	}
}

func TestTokens_Verify(t *testing.T) {
	type tokenBuilder func(t *testing.T, tokens *authjwt.Tokens, path string, key *rsa.PrivateKey) string
	testCases := []struct {
		name          string
		token         tokenBuilder
		expectedValid bool
	}{
		{
			name: "should accept the token when it is signed by hand with the right kid",
			token: func(t *testing.T, tokens *authjwt.Tokens, _ string, key *rsa.PrivateKey) string {
				return testutil.SignToken(t, gojwt.SigningMethodRS256, validClaims("s1"), kidOf(t, tokens), key)
			},
			expectedValid: true,
		},
		{
			name: "should reject the token when it is expired",
			token: func(t *testing.T, _ *authjwt.Tokens, path string, _ *rsa.PrivateKey) string {
				return issue(t, loadTokens(t, path, tkIssuer, tkAudience, -time.Minute))
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when the payload is tampered",
			token: func(t *testing.T, tokens *authjwt.Tokens, _ string, _ *rsa.PrivateKey) string {
				return tamperSubject(t, issue(t, tokens))
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when it is signed with HS256",
			token: func(t *testing.T, tokens *authjwt.Tokens, _ string, _ *rsa.PrivateKey) string {
				return testutil.SignToken(t, gojwt.SigningMethodHS256, validClaims("s1"), kidOf(t, tokens), []byte("clave-simetrica-de-prueba-0123456789"))
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when the algorithm is none",
			token: func(t *testing.T, tokens *authjwt.Tokens, _ string, _ *rsa.PrivateKey) string {
				return testutil.SignToken(t, gojwt.SigningMethodNone, validClaims("s1"), kidOf(t, tokens), gojwt.UnsafeAllowNoneSignatureType)
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when the kid is unknown",
			token: func(t *testing.T, _ *authjwt.Tokens, _ string, key *rsa.PrivateKey) string {
				return testutil.SignToken(t, gojwt.SigningMethodRS256, validClaims("s1"), "otra-llave", key)
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when it is signed with another key",
			token: func(t *testing.T, _ *authjwt.Tokens, _ string, _ *rsa.PrivateKey) string {
				otherPath, _ := testutil.WriteRSAKey(t, 2048)
				return issue(t, loadTokens(t, otherPath, tkIssuer, tkAudience, time.Minute))
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when the issuer is another one",
			token: func(t *testing.T, _ *authjwt.Tokens, path string, _ *rsa.PrivateKey) string {
				return issue(t, loadTokens(t, path, "https://otro-emisor.example.test", tkAudience, time.Minute))
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when the audience is another one",
			token: func(t *testing.T, _ *authjwt.Tokens, path string, _ *rsa.PrivateKey) string {
				return issue(t, loadTokens(t, path, tkIssuer, "otra-api", time.Minute))
			},
			expectedValid: false,
		},
		{
			name: "should reject the token when it has no session id",
			token: func(t *testing.T, tokens *authjwt.Tokens, _ string, key *rsa.PrivateKey) string {
				return testutil.SignToken(t, gojwt.SigningMethodRS256, validClaims(""), kidOf(t, tokens), key)
			},
			expectedValid: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			path, key := testutil.WriteRSAKey(t, 2048)
			tokens := loadTokens(t, path, tkIssuer, tkAudience, time.Minute)
			raw := tc.token(t, tokens, path, key)

			_, err := tokens.Verify(raw)

			assert.Equal(t, tc.expectedValid, err == nil, "err = %v", err)
		})
	}
}

func TestLoadTokens(t *testing.T) {
	testCases := []struct {
		name          string
		bits          int
		expectedValid bool
	}{
		{
			name:          "should load the key when it has 2048 bits",
			bits:          2048,
			expectedValid: true,
		},
		{
			name:          "should refuse the key when it has fewer than 2048 bits",
			bits:          1024,
			expectedValid: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := testutil.WriteRSAKey(t, tc.bits)

			_, err := authjwt.LoadTokens(path, tkIssuer, tkAudience, time.Minute)

			assert.Equal(t, tc.expectedValid, err == nil, "err = %v", err)
		})
	}
}

func loadTokens(t *testing.T, path, issuer, audience string, ttl time.Duration) *authjwt.Tokens {
	t.Helper()
	tokens, err := authjwt.LoadTokens(path, issuer, audience, ttl)
	require.NoError(t, err)
	return tokens
}

func issue(t *testing.T, tokens *authjwt.Tokens) string {
	t.Helper()
	raw, _, err := tokens.Issue("user-1", "session-1")
	require.NoError(t, err)
	return raw
}

// kidOf lee el kid publicado en el JWKS (sin depender de tipos internos).
func kidOf(t *testing.T, tokens *authjwt.Tokens) string {
	t.Helper()
	raw, err := json.Marshal(tokens.JWKS())
	require.NoError(t, err)
	var doc struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	require.Len(t, doc.Keys, 1)
	return doc.Keys[0].Kid
}

func validClaims(sid string) gojwt.MapClaims {
	now := time.Now()
	return gojwt.MapClaims{
		"iss": tkIssuer, "sub": "user-1", "aud": []string{tkAudience},
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		"sid": sid, "jti": sid,
	}
}

// tamperSubject cambia el sub conservando la firma original.
func tamperSubject(t *testing.T, raw string) string {
	t.Helper()
	parts := strings.Split(raw, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, json.Unmarshal(payload, &claims))
	claims["sub"] = "atacante"
	forged, err := json.Marshal(claims)
	require.NoError(t, err)
	parts[1] = base64.RawURLEncoding.EncodeToString(forged)
	return strings.Join(parts, ".")
}
