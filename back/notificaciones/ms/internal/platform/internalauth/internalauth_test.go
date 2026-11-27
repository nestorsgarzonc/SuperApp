package internalauth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMiddleware(t *testing.T) {
	testCases := []struct {
		name           string
		secret         string
		header         string
		expectedStatus int
	}{
		{
			name:           "should pass the request when the header matches the secret",
			secret:         "s3cret",
			header:         "s3cret",
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "should return 401 when the secret header is missing",
			secret:         "s3cret",
			header:         "",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 401 when the secret header is wrong",
			secret:         "s3cret",
			header:         "wrong",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should pass the request when the configured secret is empty (development)",
			secret:         "",
			header:         "",
			expectedStatus: http.StatusNoContent,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			status := serve(tc.secret, tc.header)

			assert.Equal(t, tc.expectedStatus, status)
		})
	}
}

func serve(secret, header string) int {
	h := Middleware(secret)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, "/internal/notifications", nil)
	if header != "" {
		req.Header.Set(HeaderSecret, header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}
