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
		expectedAllowHeader string
	}{
		{
			name:   "should answer the preflight without reaching the handler when method is OPTIONS",
			method: http.MethodOptions,
			headers: map[string]string{
				"Origin": "https://app.example.com", "Access-Control-Request-Method": "GET",
			},
			expectedReached:     false,
			expectedStatus:      http.StatusNoContent,
			expectedAllowOrigin: "*",
			expectedAllowHeader: "X-Complex-ID",
		},
		{
			name:                "should carry the allow-origin header when the request has an Origin",
			method:              http.MethodGet,
			headers:             map[string]string{"Origin": "https://app.example.com"},
			expectedReached:     true,
			expectedStatus:      http.StatusUnauthorized,
			expectedAllowOrigin: "*",
			expectedAllowHeader: "",
		},
		{
			name:                "should not set CORS headers when the request has no Origin",
			method:              http.MethodGet,
			expectedReached:     true,
			expectedStatus:      http.StatusUnauthorized,
			expectedAllowOrigin: "",
			expectedAllowHeader: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, reached := serve(tc.method, tc.headers)

			assert.Equal(t, tc.expectedReached, reached)
			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedAllowOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
			assert.Empty(t, rec.Header().Get("Access-Control-Allow-Credentials"))
			assert.Contains(t, rec.Header().Get("Access-Control-Allow-Headers"), tc.expectedAllowHeader)
		})
	}
}

func serve(method string, headers map[string]string) (*httptest.ResponseRecorder, bool) {
	reached := false
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusUnauthorized)
	}))
	req := httptest.NewRequest(method, "/users/me/notifications", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reached
}
