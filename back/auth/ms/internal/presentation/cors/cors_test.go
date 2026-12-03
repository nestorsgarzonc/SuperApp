package cors

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMiddleware(t *testing.T) {
	testCases := []struct {
		name                string
		method              string
		headers             map[string]string
		expectedReached     bool
		expectedStatus      int
		expectedAllowOrigin string
		expectedCredentials string
	}{
		{
			name:   "should answer the preflight before the router when method is OPTIONS",
			method: http.MethodOptions,
			headers: map[string]string{
				"Origin": "https://nestorsgarzonc.github.io", "Access-Control-Request-Method": "POST",
			},
			expectedReached:     false,
			expectedStatus:      http.StatusNoContent,
			expectedAllowOrigin: "*",
			expectedCredentials: "",
		},
		{
			name:                "should allow any origin without credentials when the request has an Origin",
			method:              http.MethodPost,
			headers:             map[string]string{"Origin": "https://anything.example"},
			expectedReached:     true,
			expectedStatus:      http.StatusOK,
			expectedAllowOrigin: "*",
			expectedCredentials: "",
		},
		{
			name:                "should leave the response untouched when the request has no Origin",
			method:              http.MethodPost,
			expectedReached:     true,
			expectedStatus:      http.StatusOK,
			expectedAllowOrigin: "",
			expectedCredentials: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, reached := serve(tc.method, tc.headers)

			assert.Equal(t, tc.expectedReached, reached)
			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedAllowOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
			assert.Equal(t, tc.expectedCredentials, rec.Header().Get("Access-Control-Allow-Credentials"))
		})
	}
}

func serve(method string, headers map[string]string) (*httptest.ResponseRecorder, bool) {
	reached := false
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(method, "/api/v1/auth/login", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reached
}
