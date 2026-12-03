package authn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/testdoubles/stub"
	"superapp/api-gateway/internal/testutil"
)

const (
	issuer   = "http://auth:8081"
	audience = "superapp-api"
	kid      = "k1"
	userID   = "10000000-0000-0000-0000-000000000001"
	sid      = "session-1"
	devKey   = "dev-hs256-secret-for-tests"
)

func TestVerify_ValidRS256Token_AN01(t *testing.T) {
	testCases := []struct {
		name string
		sub  string

		expectedIdentity Identity
	}{
		{
			name:             "should return the identity when the subject is canonical",
			sub:              userID,
			expectedIdentity: Identity{UserID: userID, SessionID: sid},
		},
		{
			name:             "should return the canonical user id when the subject is uppercase",
			sub:              strings.ToUpper(userID),
			expectedIdentity: Identity{UserID: userID, SessionID: sid},
		},
	}

	key, _, _ := keys(t)
	v := newVerifier(stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey)), "")
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			raw := testutil.SignRS256(t, key, kid, with(validClaims(), "sub", tc.sub))

			id, err := v.Verify(context.Background(), raw)

			require.NoError(t, err)
			assert.Equal(t, tc.expectedIdentity, id)
		})
	}
}

func TestVerify_RS256Claims_AN02(t *testing.T) {
	now := time.Now()
	testCases := []struct {
		name          string
		claims        jwt.MapClaims
		expectedValid bool
	}{
		{
			name:          "should reject the token when expired 1 minute ago",
			claims:        with(validClaims(), "exp", now.Add(-time.Minute).Unix()),
			expectedValid: false,
		},
		{
			name:          "should accept the token when expired 2 seconds ago inside the leeway",
			claims:        with(validClaims(), "exp", now.Add(-2*time.Second).Unix()),
			expectedValid: true,
		},
		{
			name:          "should reject the token when expired 10 seconds ago outside the leeway",
			claims:        with(validClaims(), "exp", now.Add(-10*time.Second).Unix()),
			expectedValid: false,
		},
		{
			name:          "should reject the token when exp is missing",
			claims:        with(validClaims(), "exp", nil),
			expectedValid: false,
		},
		{
			name:          "should reject the token when the issuer is another one",
			claims:        with(validClaims(), "iss", "http://evil"),
			expectedValid: false,
		},
		{
			name:          "should reject the token when the issuer is missing",
			claims:        with(validClaims(), "iss", nil),
			expectedValid: false,
		},
		{
			name:          "should reject the token when the audience is another one",
			claims:        with(validClaims(), "aud", []string{"otra-api"}),
			expectedValid: false,
		},
		{
			name:          "should reject the token when the audience is missing",
			claims:        with(validClaims(), "aud", nil),
			expectedValid: false,
		},
		{
			name:          "should accept the token when the audience is a plain string",
			claims:        with(validClaims(), "aud", audience),
			expectedValid: true,
		},
		{
			name:          "should accept the token when the audience is among several",
			claims:        with(validClaims(), "aud", []string{"x", audience}),
			expectedValid: true,
		},
		{
			name:          "should reject the token when it was issued in the future",
			claims:        with(validClaims(), "iat", now.Add(time.Minute).Unix()),
			expectedValid: false,
		},
		{
			name:          "should reject the token when nbf is in the future",
			claims:        with(validClaims(), "nbf", now.Add(time.Minute).Unix()),
			expectedValid: false,
		},
		{
			name:          "should reject the token when sub is not a uuid",
			claims:        with(validClaims(), "sub", "admin"),
			expectedValid: false,
		},
		{
			name:          "should reject the token when sub is missing",
			claims:        with(validClaims(), "sub", nil),
			expectedValid: false,
		},
		{
			name:          "should reject the token when sid is missing",
			claims:        with(validClaims(), "sid", nil),
			expectedValid: false,
		},
		{
			name:          "should reject the token when sid is empty",
			claims:        with(validClaims(), "sid", ""),
			expectedValid: false,
		},
	}

	key, _, _ := keys(t)
	v := newVerifier(stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey)), "")
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			raw := testutil.SignRS256(t, key, kid, tc.claims)

			_, err := v.Verify(context.Background(), raw)

			if tc.expectedValid {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, ErrInvalidToken)
		})
	}
}

func TestVerify_SignatureAndAlgorithm_AN03(t *testing.T) {
	key, other, _ := keys(t)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	parts := strings.Split(testutil.SignRS256(t, key, kid, validClaims()), ".")
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"`+issuer+`","aud":"`+audience+`","sub":"10000000-0000-0000-0000-000000000009","sid":"x","exp":9999999999}`)) + "." + parts[2]
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + parts[1] + "."
	signWith := func(t *testing.T, method jwt.SigningMethod, signingKey any) string {
		token := jwt.NewWithClaims(method, validClaims())
		token.Header["kid"] = kid
		raw, err := token.SignedString(signingKey)
		require.NoError(t, err)
		return raw
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	confusion := signWith(t, jwt.SigningMethodHS256, publicDER)

	testCases := []struct {
		name  string
		token string

		expectedIdentity Identity
		expectedErr      error
	}{
		{
			name:             "should reject the token when the token is signed with another key",
			token:            testutil.SignRS256(t, other, kid, validClaims()),
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the header has no kid",
			token:            testutil.SignRS256(t, key, "", validClaims()),
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the kid is unknown",
			token:            testutil.SignRS256(t, key, "otro", validClaims()),
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the payload was tampered",
			token:            tampered,
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the algorithm is none",
			token:            none,
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when it is HS256 signed with the RSA public key",
			token:            confusion,
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the algorithm is RS512",
			token:            signWith(t, jwt.SigningMethodRS512, key),
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the algorithm is PS256",
			token:            signWith(t, jwt.SigningMethodPS256, key),
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the algorithm is ES256",
			token:            signWith(t, jwt.SigningMethodES256, ecKey),
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the text is not a jwt",
			token:            "abc",
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the token is empty",
			token:            "",
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
		{
			name:             "should reject the token when the token has only two segments",
			token:            parts[0] + "." + parts[1],
			expectedIdentity: Identity{},
			expectedErr:      ErrInvalidToken,
		},
	}

	v := newVerifier(stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey)), "")
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := v.Verify(context.Background(), tc.token)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedIdentity, id)
		})
	}
}

func TestVerify_DevHS256Token_AN04(t *testing.T) {
	exp := time.Now().Add(time.Hour).Unix()
	otherUser := "10000000-0000-0000-0000-000000000002"
	testCases := []struct {
		name             string
		configuredSecret string
		signingSecret    string
		claims           jwt.MapClaims
		expectedIdentity Identity
		expectedErr      error
	}{
		{
			name:             "should accept it as a dev token when user_id is set",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": userID, "exp": exp, "role": "ADMIN", "complex_id": "x"},
			expectedIdentity: Identity{UserID: userID, DevToken: true},
			expectedErr:      nil,
		},
		{
			name:             "should accept it as a dev token when only sub is set",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"sub": userID, "exp": exp},
			expectedIdentity: Identity{UserID: userID, DevToken: true},
			expectedErr:      nil,
		},
		{
			name:             "should accept it as a dev token when both user_id and sub are set",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": userID, "sub": otherUser, "exp": exp},
			expectedIdentity: Identity{UserID: userID, DevToken: true},
			expectedErr:      nil,
		},
		{
			name:             "should accept it as a dev token when it expired 2 seconds ago inside the leeway",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": userID, "exp": time.Now().Add(-2 * time.Second).Unix()},
			expectedIdentity: Identity{UserID: userID, DevToken: true},
			expectedErr:      nil,
		},
		{
			name:             "should reject the token when the secret is another one",
			configuredSecret: devKey,
			signingSecret:    "otro-secreto",
			claims:           jwt.MapClaims{"user_id": userID, "exp": exp},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
		{
			name:             "should reject the token when the token expired a minute ago",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": userID, "exp": time.Now().Add(-time.Minute).Unix()},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
		{
			name:             "should reject the token when exp is missing",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": userID},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
		{
			name:             "should reject the token when user_id is not a uuid",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": "admin", "exp": exp},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
		{
			name:             "should reject the token when there is no user",
			configuredSecret: devKey,
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"exp": exp},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
		{
			name:             "should reject the token when DEV_HS256_SECRET is not configured",
			configuredSecret: "",
			signingSecret:    devKey,
			claims:           jwt.MapClaims{"user_id": userID, "exp": exp},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
		{
			name:             "should reject the token when DEV_HS256_SECRET is not configured and the signing secret is empty",
			configuredSecret: "",
			signingSecret:    "",
			claims:           jwt.MapClaims{"user_id": userID, "exp": exp},
			expectedErr:      ErrInvalidToken,
			expectedIdentity: Identity{},
		},
	}

	key, _, _ := keys(t)
	jwks := stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey))
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v := newVerifier(jwks, tc.configuredSecret)
			raw := testutil.SignHS256(t, tc.signingSecret, tc.claims)

			id, err := v.Verify(context.Background(), raw)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedIdentity, id)
		})
	}
}

func TestWarm_DiscardedKeys_AN05(t *testing.T) {
	key, other, small := keys(t)
	badKey := func(mutate func(map[string]string)) map[string]string {
		k := testutil.RSAJWK("bad", &other.PublicKey)
		mutate(k)
		return k
	}
	testCases := []struct {
		name string
		key  map[string]string

		expectedKeys  int
		expectedKeyID string
	}{
		{
			name: "should load only the valid key when kty is EC",
			key: badKey(func(k map[string]string) {
				k["kty"] = "EC"
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when kid is empty",
			key: badKey(func(k map[string]string) {
				k["kid"] = ""
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when use is enc",
			key: badKey(func(k map[string]string) {
				k["use"] = "enc"
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when n is not base64",
			key: badKey(func(k map[string]string) {
				k["n"] = "***"
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when e is not base64",
			key: badKey(func(k map[string]string) {
				k["e"] = "***"
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name:          "should load only the valid key when the key has 1024 bits",
			key:           testutil.RSAJWK("bad", &small.PublicKey),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when the exponent is 1",
			key: badKey(func(k map[string]string) {
				k["e"] = base64.RawURLEncoding.EncodeToString([]byte{1})
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when the exponent is 2^31",
			key: badKey(func(k map[string]string) {
				k["e"] = base64.RawURLEncoding.EncodeToString(big.NewInt(1 << 31).Bytes())
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
		{
			name: "should load only the valid key when the exponent is 2^64",
			key: badKey(func(k map[string]string) {
				k["e"] = base64.RawURLEncoding.EncodeToString(new(big.Int).Lsh(big.NewInt(1), 64).Bytes())
			}),
			expectedKeys:  1,
			expectedKeyID: kid,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v := newVerifier(stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey), tc.key), "")

			err := v.Warm(context.Background())

			require.NoError(t, err)
			assert.Len(t, v.jwks.keys, tc.expectedKeys)
			assert.NotNil(t, v.jwks.keys[tc.expectedKeyID])
		})
	}
}

func TestWarm_AcceptedKeys_AN05(t *testing.T) {
	key, _, _ := keys(t)
	testCases := []struct {
		name             string
		mutate           func(map[string]string)
		expectedExponent int
	}{
		{
			name:             "should accept the key when use is empty",
			mutate:           func(k map[string]string) { delete(k, "use") },
			expectedExponent: key.E,
		},
		{
			name:             "should accept the key when the exponent is the minimum 3",
			mutate:           func(k map[string]string) { k["e"] = base64.RawURLEncoding.EncodeToString([]byte{3}) },
			expectedExponent: 3,
		},
		{
			name: "should accept the key when the exponent is the maximum 2^31-1",
			mutate: func(k map[string]string) {
				k["e"] = base64.RawURLEncoding.EncodeToString(big.NewInt(1<<31 - 1).Bytes())
			},
			expectedExponent: 1<<31 - 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			jwk := testutil.RSAJWK(kid, &key.PublicKey)
			tc.mutate(jwk)
			v := newVerifier(stub.NewJWKSServer(t, jwk), "")

			err := v.Warm(context.Background())

			require.NoError(t, err)
			require.NotNil(t, v.jwks.keys[kid])
			assert.Equal(t, tc.expectedExponent, v.jwks.keys[kid].E)
		})
	}
}

func TestWarm_UnusableJWKS_AN06(t *testing.T) {
	key, _, small := keys(t)
	testCases := []struct {
		name  string
		setup func(f *stub.JWKSServer)

		expectedWarmErr   bool
		expectedReady     bool
		expectedVerifyErr error
	}{
		{
			name:              "should fail and stay not ready when the jwks answers 500",
			setup:             func(f *stub.JWKSServer) { f.Respond(500, "") },
			expectedWarmErr:   true,
			expectedReady:     false,
			expectedVerifyErr: ErrInvalidToken,
		},
		{
			name:              "should fail and stay not ready when the jwks json is invalid",
			setup:             func(f *stub.JWKSServer) { f.Respond(200, `{"keys":`) },
			expectedWarmErr:   true,
			expectedReady:     false,
			expectedVerifyErr: ErrInvalidToken,
		},
		{
			name:              "should fail and stay not ready when the jwks has no keys",
			setup:             func(f *stub.JWKSServer) { f.Serve() },
			expectedWarmErr:   true,
			expectedReady:     false,
			expectedVerifyErr: ErrInvalidToken,
		},
		{
			name:              "should fail and stay not ready when the jwks only has bad keys",
			setup:             func(f *stub.JWKSServer) { f.Serve(testutil.RSAJWK(kid, &small.PublicKey)) },
			expectedWarmErr:   true,
			expectedReady:     false,
			expectedVerifyErr: ErrInvalidToken,
		},
		{
			name:              "should fail and stay not ready when the jwks server is down",
			setup:             func(f *stub.JWKSServer) { f.Close() },
			expectedWarmErr:   true,
			expectedReady:     false,
			expectedVerifyErr: ErrInvalidToken,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewJWKSServer(t)
			tc.setup(f)
			v := newVerifier(f, "")

			warmErr := v.Warm(context.Background())
			_, verifyErr := v.Verify(context.Background(), testutil.SignRS256(t, key, kid, validClaims()))

			assert.Equal(t, tc.expectedWarmErr, warmErr != nil)
			assert.Equal(t, tc.expectedReady, v.Ready())
			assert.ErrorIs(t, verifyErr, tc.expectedVerifyErr)
		})
	}
}

func TestWarm_InvalidURL_AN06(t *testing.T) {
	testCases := []struct {
		name string
		url  string

		expectedErr bool
	}{
		{
			name:        "should fail when the jwks url is malformed",
			url:         "http://[::1",
			expectedErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v := NewVerifier(Config{JWKSURL: tc.url, Issuer: issuer, Audience: audience})

			err := v.Warm(context.Background())

			assert.Equal(t, tc.expectedErr, err != nil)
		})
	}
}

func TestVerify_LazyLoad_AN07(t *testing.T) {
	testCases := []struct {
		name          string
		verifications int
		expectedCalls int64
	}{
		{
			name:          "should download the jwks only once when two tokens are verified without Warm",
			verifications: 2,
			expectedCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			key, _, _ := keys(t)
			f := stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey))
			v := newVerifier(f, "")
			readyBefore := v.Ready()
			raw := testutil.SignRS256(t, key, kid, validClaims())

			for i := 0; i < tc.verifications; i++ {
				_, err := v.Verify(context.Background(), raw)
				require.NoError(t, err, "verification %d", i)
			}

			assert.False(t, readyBefore)
			assert.True(t, v.Ready())
			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestVerify_KeyRotation_AN08(t *testing.T) {
	testCases := []struct {
		name          string
		lastTryAgo    time.Duration
		expectedErr   error
		expectedCalls int64
	}{
		{
			name:          "should not fetch the jwks again when a new kid arrives inside the minimum interval",
			lastTryAgo:    0,
			expectedErr:   ErrInvalidToken,
			expectedCalls: 1,
		},
		{
			name:          "should fetch once and accept the rotated key when the minimum interval has passed",
			lastTryAgo:    jwksRefreshMinInterval,
			expectedCalls: 2,
			expectedErr:   nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			key, other, _ := keys(t)
			f := stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey))
			v := newVerifier(f, "")
			require.NoError(t, v.Warm(context.Background()))
			f.Serve(testutil.RSAJWK(kid, &key.PublicKey), testutil.RSAJWK("k2", &other.PublicKey))
			v.jwks.lastTry = time.Now().Add(-tc.lastTryAgo)

			_, rotatedErr := v.Verify(context.Background(), testutil.SignRS256(t, other, "k2", validClaims()))
			_, previousErr := v.Verify(context.Background(), testutil.SignRS256(t, key, kid, validClaims()))

			assert.ErrorIs(t, rotatedErr, tc.expectedErr)
			assert.NoError(t, previousErr)
			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestVerify_StaleCache_AN09(t *testing.T) {
	testCases := []struct {
		name          string
		setup         func(v *Verifier, f *stub.JWKSServer, other *rsa.PrivateKey)
		expectedErr   error
		expectedCalls int64
	}{
		{
			name: "should refresh and accept the token when the cache is stale and auth answers",
			setup: func(v *Verifier, f *stub.JWKSServer, other *rsa.PrivateKey) {
				makeStale(v)
			},
			expectedCalls: 2,
			expectedErr:   nil,
		},
		{
			name: "should keep using the cached keys when the cache is stale and auth is down",
			setup: func(v *Verifier, f *stub.JWKSServer, other *rsa.PrivateKey) {
				makeStale(v)
				f.Respond(503, "")
			},
			expectedCalls: 2,
			expectedErr:   nil,
		},
		{
			name: "should reject the token when the cache is stale and auth retired the key",
			setup: func(v *Verifier, f *stub.JWKSServer, other *rsa.PrivateKey) {
				makeStale(v)
				f.Serve(testutil.RSAJWK("k2", &other.PublicKey))
			},
			expectedErr:   ErrInvalidToken,
			expectedCalls: 2,
		},
		{
			name: "should use the cache without downloading when the last attempt was recent",
			setup: func(v *Verifier, f *stub.JWKSServer, other *rsa.PrivateKey) {
				makeStale(v)
				v.jwks.lastTry = time.Now()
			},
			expectedCalls: 1,
			expectedErr:   nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			key, other, _ := keys(t)
			f := stub.NewJWKSServer(t, testutil.RSAJWK(kid, &key.PublicKey))
			v := newVerifier(f, "")
			require.NoError(t, v.Warm(context.Background()))
			tc.setup(v, f, other)

			_, err := v.Verify(context.Background(), testutil.SignRS256(t, key, kid, validClaims()))

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestNewVerifier_AN10(t *testing.T) {
	testCases := []struct {
		name            string
		expectedTimeout time.Duration
	}{
		{
			name:            "should set a 3s http client when the config has none",
			expectedTimeout: 3 * time.Second,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v := NewVerifier(Config{JWKSURL: "http://auth/jwks"})

			require.NotNil(t, v.cfg.HTTPClient)
			assert.Equal(t, tc.expectedTimeout, v.cfg.HTTPClient.Timeout)
		})
	}
}

// RSA keys are slow to generate; the tests share them.
var (
	keyOnce          sync.Once
	mainKey, otherKy *rsa.PrivateKey
	smallKey         *rsa.PrivateKey
)

func keys(t *testing.T) (*rsa.PrivateKey, *rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	keyOnce.Do(func() {
		mainKey, _ = rsa.GenerateKey(rand.Reader, 2048)
		otherKy, _ = rsa.GenerateKey(rand.Reader, 2048)
		smallKey, _ = rsa.GenerateKey(rand.Reader, 1024)
	})
	return mainKey, otherKy, smallKey
}

func newVerifier(f *stub.JWKSServer, devSecret string) *Verifier {
	return NewVerifier(Config{JWKSURL: f.URL, Issuer: issuer, Audience: audience, DevHS256Secret: devSecret})
}

func validClaims() jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{
		"iss": issuer, "aud": []string{audience}, "sub": userID, "sid": sid,
		"iat": now.Unix(), "exp": now.Add(15 * time.Minute).Unix(),
	}
}

func with(c jwt.MapClaims, kv ...any) jwt.MapClaims {
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == nil {
			delete(c, kv[i].(string))
		} else {
			c[kv[i].(string)] = kv[i+1]
		}
	}
	return c
}

func makeStale(v *Verifier) {
	v.jwks.fetchedAt = time.Now().Add(-jwksCacheTTL - time.Second)
	v.jwks.lastTry = time.Now().Add(-jwksRefreshMinInterval - time.Second)
}
