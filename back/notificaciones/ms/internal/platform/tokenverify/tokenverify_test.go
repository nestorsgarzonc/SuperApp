package tokenverify

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	user   = "10000000-0000-0000-0000-000000000001"
	issuer = "http://auth:8081"
	aud    = "superapp-api"
	hsKey  = "dev-secret"
)

func TestSubject_Valid(t *testing.T) {
	exp := time.Now().Add(time.Hour).Unix()
	testCases := []struct {
		name  string
		token func(t *testing.T, key *rsa.PrivateKey) string

		expectedSubject string
		expectedErr     error
	}{
		{
			name: "should return the subject when the token is a valid auth RS256 token",
			token: func(t *testing.T, key *rsa.PrivateKey) string {
				return rs(t, key, jwt.MapClaims{"iss": issuer, "aud": aud, "sub": user, "exp": exp})
			},
			expectedSubject: user,
			expectedErr:     nil,
		},
		{
			name: "should return the user id when the token is a valid dev-login HS256 token",
			token: func(t *testing.T, _ *rsa.PrivateKey) string {
				return hs(t, hsKey, jwt.MapClaims{"user_id": user, "exp": exp})
			},
			expectedSubject: user,
			expectedErr:     nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v, key := setup(t)

			id, err := v.Subject(context.Background(), tc.token(t, key))

			require.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedSubject, id.String())
		})
	}
}

func TestSubject_Rejected(t *testing.T) {
	exp := time.Now().Add(time.Hour).Unix()
	testCases := []struct {
		name  string
		token func(t *testing.T, key *rsa.PrivateKey) string

		expectedErr error
	}{
		{
			name: "should return ErrInvalidToken when the RS256 token is signed with another key",
			token: func(t *testing.T, _ *rsa.PrivateKey) string {
				other, _ := rsa.GenerateKey(rand.Reader, 2048)
				return rs(t, other, jwt.MapClaims{"iss": issuer, "aud": aud, "sub": user, "exp": exp})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the issuer is wrong",
			token: func(t *testing.T, key *rsa.PrivateKey) string {
				return rs(t, key, jwt.MapClaims{"iss": "evil", "aud": aud, "sub": user, "exp": exp})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the audience is wrong",
			token: func(t *testing.T, key *rsa.PrivateKey) string {
				return rs(t, key, jwt.MapClaims{"iss": issuer, "aud": "other", "sub": user, "exp": exp})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the token is expired",
			token: func(t *testing.T, key *rsa.PrivateKey) string {
				return rs(t, key, jwt.MapClaims{"iss": issuer, "aud": aud, "sub": user, "exp": time.Now().Add(-time.Hour).Unix()})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the token has no exp",
			token: func(t *testing.T, key *rsa.PrivateKey) string {
				return rs(t, key, jwt.MapClaims{"iss": issuer, "aud": aud, "sub": user})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the subject is not a UUID",
			token: func(t *testing.T, key *rsa.PrivateKey) string {
				return rs(t, key, jwt.MapClaims{"iss": issuer, "aud": aud, "sub": "abc", "exp": exp})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the HS256 token uses the wrong key",
			token: func(t *testing.T, _ *rsa.PrivateKey) string {
				return hs(t, "guess", jwt.MapClaims{"user_id": user, "exp": exp})
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the token uses alg none",
			token: func(*testing.T, *rsa.PrivateKey) string {
				return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"`+user+`"}`)) + "."
			},
			expectedErr: ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the token is unsigned junk",
			token: func(*testing.T, *rsa.PrivateKey) string {
				return "x." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"`+user+`"}`)) + ".sig"
			},
			expectedErr: ErrInvalidToken,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v, key := setup(t)

			_, err := v.Subject(context.Background(), tc.token(t, key))

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestNew(t *testing.T) {
	testCases := []struct {
		name         string
		config       Config
		useRS256     bool
		expectedErr  error
		expectNewErr bool
	}{
		{
			name:        "should reject an RS256 token when only HS256 is configured",
			config:      Config{HS256Key: hsKey},
			useRS256:    true,
			expectedErr: ErrInvalidToken,
		},
		{
			name:         "should not create a verifier when no keys are configured",
			config:       Config{},
			expectNewErr: true,
			expectedErr:  nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := New(tc.config)

			if tc.expectNewErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			key, _ := rsa.GenerateKey(rand.Reader, 2048)
			raw := rs(t, key, jwt.MapClaims{"iss": issuer, "aud": aud, "sub": user, "exp": time.Now().Add(time.Hour).Unix()})
			_, err = v.Subject(context.Background(), raw)
			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func setup(t *testing.T) (*Verifier, *rsa.PrivateKey) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "kid": "k1",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)
	v, err := New(Config{JWKSURL: srv.URL, Issuer: issuer, Audience: aud, HS256Key: hsKey})
	require.NoError(t, err)
	return v, key
}

func rs(t *testing.T, key *rsa.PrivateKey, c jwt.MapClaims) string {
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	tok.Header["kid"] = "k1"
	raw, err := tok.SignedString(key)
	require.NoError(t, err)
	return raw
}

func hs(t *testing.T, secret string, c jwt.MapClaims) string {
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
	require.NoError(t, err)
	return raw
}
