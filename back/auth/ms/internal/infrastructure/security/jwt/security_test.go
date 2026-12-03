package jwt

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokens_Verify(t *testing.T) {
	testCases := []struct {
		name            string
		verifyWithOther bool
		expectedErr     bool
	}{
		{
			name:        "should verify the claims and publish one JWKS key when the token is signed by the same key",
			expectedErr: false,
		},
		{
			name:            "should reject the token when it is verified with a different key",
			verifyWithOther: true,
			expectedErr:     true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tokens := loadTokens(t, time.Minute)
			raw, _, err := tokens.Issue("user-1", "session-1")
			require.NoError(t, err)
			verifier := tokens
			if tc.verifyWithOther {
				verifier = loadTokens(t, time.Minute)
			}

			claims, err := verifier.Verify(raw)

			if tc.expectedErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "user-1", claims.Subject)
			assert.Equal(t, "session-1", claims.SessionID)
			keys := verifier.JWKS()["keys"].([]jwk)
			require.Len(t, keys, 1)
			assert.NotEmpty(t, keys[0].Kid)
		})
	}
}

func TestTokens_Expiry(t *testing.T) {
	testCases := []struct {
		name string
		ttl  time.Duration

		expectedErr bool
	}{
		{
			name:        "should reject the token when its TTL is already in the past",
			ttl:         -time.Minute,
			expectedErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tokens := loadTokens(t, tc.ttl)
			raw, _, err := tokens.Issue("u", "s")
			require.NoError(t, err)

			_, err = tokens.Verify(raw)

			assert.Equal(t, tc.expectedErr, err != nil)
		})
	}
}

// loadTokens writes a fresh RSA key to disk and loads it like production does.
func loadTokens(t *testing.T, ttl time.Duration) *Tokens {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "private.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	require.NoError(t, os.WriteFile(path, data, 0600))
	tokens, err := LoadTokens(path, "https://auth.example.test", "superapp-api", ttl)
	require.NoError(t, err)
	return tokens
}
