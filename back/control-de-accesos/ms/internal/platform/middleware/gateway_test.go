package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuthMiddleware_MWE1(t *testing.T) {
	user, cx := uuid.NewString(), uuid.NewString()
	testCases := []struct {
		name            string
		headers         map[string]string
		expectedStatus  int
		expectedUser    string
		expectedComplex string
		expectedRole    string
		expectedCalled  bool
	}{
		{
			name:            "should load the identity when the gateway request is valid",
			headers:         map[string]string{"X-Gateway-Secret": "gw-secret", "X-User-ID": user, "X-Complex-ID": cx, "X-Complex-Role": "guard"},
			expectedStatus:  200,
			expectedUser:    user,
			expectedComplex: cx,
			expectedRole:    "GUARD",
			expectedCalled:  true,
		},
		{
			name:            "should load the user without complex when the gateway request has no complex",
			headers:         map[string]string{"X-Gateway-Secret": "gw-secret", "X-User-ID": user},
			expectedStatus:  200,
			expectedUser:    user,
			expectedCalled:  true,
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should return 401 when the gateway secret is wrong",
			headers:         map[string]string{"X-Gateway-Secret": "nope", "X-User-ID": user},
			expectedStatus:  401,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
			expectedCalled:  false,
		},
		{
			name:            "should return 401 when the user is missing",
			headers:         map[string]string{"X-Gateway-Secret": "gw-secret"},
			expectedStatus:  401,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
			expectedCalled:  false,
		},
		{
			name:            "should return 401 when the user is not a uuid",
			headers:         map[string]string{"X-Gateway-Secret": "gw-secret", "X-User-ID": "admin"},
			expectedStatus:  401,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
			expectedCalled:  false,
		},
		{
			name:            "should return 401 when the complex is not a uuid",
			headers:         map[string]string{"X-Gateway-Secret": "gw-secret", "X-User-ID": user, "X-Complex-ID": "x"},
			expectedStatus:  401,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
			expectedCalled:  false,
		},
		// Identity headers without the secret are just client input: no identity, no JWT -> 401.
		{
			name:            "should return 401 when identity headers are spoofed without the secret",
			headers:         map[string]string{"X-User-ID": user, "X-Complex-Role": "ADMIN"},
			expectedStatus:  401,
			expectedUser:    "",
			expectedComplex: "",
			expectedRole:    "",
			expectedCalled:  false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GATEWAY_SECRET", "gw-secret")
			t.Setenv("JWT_SECRET", "jwt-secret")
			h, s := gatewayHandler(AuthMiddleware)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedCalled, s.called)
			assert.Equal(t, tc.expectedUser, s.userID)
			assert.Equal(t, tc.expectedComplex, s.complexID)
			assert.Equal(t, tc.expectedRole, s.role)
		})
	}
}

func TestAuthMiddleware_MWE2(t *testing.T) {
	testCases := []struct {
		name           string
		configured     string
		header         string
		expectedStatus int
	}{
		{
			name:           "should return 401 when both the configured and the sent secrets are empty",
			configured:     "",
			header:         "",
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GATEWAY_SECRET", tc.configured)
			h, s := gatewayHandler(AuthMiddleware)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("X-Gateway-Secret", tc.header)
			req.Header.Set("X-User-ID", uuid.NewString())
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			assert.Equal(t, tc.expectedStatus, rec.Code, "an empty configured secret must never authenticate anyone")
			assert.False(t, s.called)
		})
	}
}

func TestAuthMiddleware_MWE3(t *testing.T) {
	testCases := []struct {
		name           string
		role           string
		expectedStatus int
	}{
		{
			name:           "should authenticate with the JWT when the gateway path is also enabled",
			role:           "RESIDENT",
			expectedStatus: 200,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GATEWAY_SECRET", "gw-secret")
			t.Setenv("JWT_SECRET", "jwt-secret")
			user := uuid.NewString()
			token, err := GenerateJWT(user, "a@b.c", tc.role, uuid.NewString())
			require.NoError(t, err)
			h, s := gatewayHandler(AuthMiddleware)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, user, s.userID)
			assert.Equal(t, tc.role, s.role)
		})
	}
}

func TestOptionalAuthMiddleware_MWE4(t *testing.T) {
	user := uuid.NewString()
	testCases := []struct {
		name           string
		secret         string
		expectedStatus int
		expectedUser   string
	}{
		{
			name:           "should load the identity when the gateway secret is correct",
			secret:         "gw-secret",
			expectedStatus: 200,
			expectedUser:   user,
		},
		{
			name:           "should return 401 even in optional auth when the gateway secret is wrong",
			secret:         "wrong",
			expectedStatus: http.StatusUnauthorized,
			expectedUser:   "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GATEWAY_SECRET", "gw-secret")
			h, s := gatewayHandler(OptionalAuthMiddleware)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("X-Gateway-Secret", tc.secret)
			req.Header.Set("X-User-ID", user)
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedUser, s.userID)
		})
	}
}

type seen struct {
	called                  bool
	userID, complexID, role string
}

func gatewayHandler(mw func(http.Handler) http.Handler) (http.Handler, *seen) {
	s := &seen{}
	return mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.called = true
		s.userID = GetUserID(r.Context())
		s.complexID = GetComplexID(r.Context())
		s.role = GetUserRole(r.Context())
	})), s
}
