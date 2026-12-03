package gatewayauth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMiddleware_Identity(t *testing.T) {
	testCases := []struct {
		name              string
		headers           map[string]string
		expectedUserID    string
		expectedComplexID string
	}{
		{
			name:              "should load user and complex when the gateway secret is valid",
			headers:           map[string]string{HeaderSecret: "s3cret", HeaderUserID: userID, HeaderComplexID: complexID},
			expectedUserID:    userID,
			expectedComplexID: complexID,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			code, id := serve("s3cret", tc.headers)

			require.Equal(t, http.StatusOK, code)
			assert.Equal(t, tc.expectedUserID, id.UserID.String())
			assert.Equal(t, tc.expectedComplexID, id.ComplexID.String())
		})
	}
}

func TestMiddleware_Rejections(t *testing.T) {
	testCases := []struct {
		name           string
		headers        map[string]string
		expectedStatus int
	}{
		{
			name:           "should return 401 when the gateway secret is missing",
			headers:        map[string]string{HeaderUserID: userID},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 401 when the gateway secret is wrong",
			headers:        map[string]string{HeaderSecret: "nope", HeaderUserID: userID},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 401 when the user header is missing",
			headers:        map[string]string{HeaderSecret: "s3cret"},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 401 when the user header is malformed",
			headers:        map[string]string{HeaderSecret: "s3cret", HeaderUserID: "abc"},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 422 when the complex header is malformed",
			headers:        map[string]string{HeaderSecret: "s3cret", HeaderUserID: userID, HeaderComplexID: "abc"},
			expectedStatus: http.StatusUnprocessableEntity,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			code, id := serve("s3cret", tc.headers)

			assert.Equal(t, tc.expectedStatus, code)
			assert.Nil(t, id, "handler must not run")
		})
	}
}

func TestMiddleware_EmptySecret(t *testing.T) {
	testCases := []struct {
		name           string
		headers        map[string]string
		expectedStatus int
	}{
		{
			name:           "should skip the secret check when the configured secret is empty",
			headers:        map[string]string{HeaderUserID: userID},
			expectedStatus: http.StatusOK,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			code, _ := serve("", tc.headers)

			assert.Equal(t, tc.expectedStatus, code)
		})
	}
}

func TestRequireComplex(t *testing.T) {
	testCases := []struct {
		name           string
		headers        map[string]string
		expectedStatus int
	}{
		{
			name:           "should return 422 when the complex header is missing",
			headers:        map[string]string{HeaderUserID: userID},
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:           "should pass the request when the complex header is present",
			headers:        map[string]string{HeaderUserID: userID, HeaderComplexID: complexID},
			expectedStatus: http.StatusOK,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			code, _ := serve("", tc.headers, RequireComplex)

			assert.Equal(t, tc.expectedStatus, code)
		})
	}
}

func TestMiddleware_Bearer(t *testing.T) {
	testCases := []struct {
		name              string
		headers           map[string]string
		expectedStatus    int
		expectedUserID    string
		expectedComplexID string
	}{
		{
			name:              "should use the sub claim and complex header when the bearer has a sub",
			headers:           map[string]string{"Authorization": token(`{"sub":"` + userID + `"}`), HeaderComplexID: complexID},
			expectedStatus:    http.StatusOK,
			expectedUserID:    userID,
			expectedComplexID: complexID,
		},
		{
			name:              "should use the user_id claim when the bearer has no sub",
			headers:           map[string]string{"Authorization": token(`{"user_id":"` + userID + `"}`)},
			expectedStatus:    http.StatusOK,
			expectedUserID:    userID,
			expectedComplexID: "",
		},
		{
			name:              "should return 401 when the bearer is not a jwt",
			headers:           map[string]string{"Authorization": "Bearer abc"},
			expectedStatus:    http.StatusUnauthorized,
			expectedUserID:    "",
			expectedComplexID: "",
		},
		{
			name:              "should return 401 when the bearer subject is malformed",
			headers:           map[string]string{"Authorization": token(`{"sub":"abc"}`)},
			expectedStatus:    http.StatusUnauthorized,
			expectedUserID:    "",
			expectedComplexID: "",
		},
		{
			name:              "should return 401 when the bearer has no subject",
			headers:           map[string]string{"Authorization": token(`{}`)},
			expectedStatus:    http.StatusUnauthorized,
			expectedUserID:    "",
			expectedComplexID: "",
		},
		{
			name:              "should return 401 when the bearer payload is not valid base64",
			headers:           map[string]string{"Authorization": "Bearer x.%%%.sig"},
			expectedStatus:    http.StatusUnauthorized,
			expectedUserID:    "",
			expectedComplexID: "",
		},
		{
			name:              "should return 401 when the gateway secret is wrong even if the bearer is valid",
			headers:           map[string]string{HeaderSecret: "nope", "Authorization": token(`{"sub":"` + userID + `"}`)},
			expectedStatus:    http.StatusUnauthorized,
			expectedUserID:    "",
			expectedComplexID: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			code, id := serve("s3cret", tc.headers)

			assert.Equal(t, tc.expectedStatus, code)
			if tc.expectedStatus != http.StatusOK {
				assert.Nil(t, id)
				return
			}
			assert.Equal(t, tc.expectedUserID, id.UserID.String())
			if tc.expectedComplexID != "" {
				assert.Equal(t, tc.expectedComplexID, id.ComplexID.String())
			}
		})
	}
}

func TestMiddleware_NoVerifier(t *testing.T) {
	testCases := []struct {
		name           string
		headers        map[string]string
		expectedStatus int
	}{
		{
			name:           "should return 401 when a bearer is sent and no verifier is configured",
			headers:        map[string]string{"Authorization": token(`{"sub":"` + userID + `"}`)},
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should keep accepting the gateway path when no verifier is configured",
			headers:        map[string]string{HeaderSecret: "s3cret", HeaderUserID: userID},
			expectedStatus: http.StatusOK,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			bearer = nil
			t.Cleanup(func() { bearer = Unverified{} })

			code, _ := serve("s3cret", tc.headers)

			assert.Equal(t, tc.expectedStatus, code)
		})
	}
}

var (
	userID    = uuid.NewString()
	complexID = uuid.NewString()
)

// bearer is what serve passes to Middleware (legacy unverified decoding by
// default, which the older tests exercise).
var bearer BearerAuth = Unverified{}

func serve(secret string, headers map[string]string, extra ...func(http.Handler) http.Handler) (int, *Identity) {
	var seen *Identity
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := FromContext(r.Context())
		seen = &id
		w.WriteHeader(http.StatusOK)
	})
	for i := len(extra) - 1; i >= 0; i-- {
		h = extra[i](h)
	}
	h = Middleware(secret, bearer)(h)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, seen
}

func token(payload string) string {
	return "Bearer x." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
}
