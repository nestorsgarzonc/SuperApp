package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCORSApply_CR01(t *testing.T) {
	const allowed = "http://localhost:3000"
	testCases := []struct {
		name                 string
		allowedOrigins       []string
		method               string
		origin               string
		requestMethod        string
		expectedAnswered     bool
		expectedAllowOrigin  string
		expectedPreflightSet bool
	}{
		{
			name:                 "should not add headers when the request has no Origin",
			allowedOrigins:       []string{allowed},
			method:               "GET",
			expectedAnswered:     false,
			expectedAllowOrigin:  "",
			expectedPreflightSet: false,
		},
		{
			name:                 "should not answer when the request has no Origin even if it is OPTIONS",
			allowedOrigins:       []string{allowed},
			method:               "OPTIONS",
			requestMethod:        "POST",
			expectedAnswered:     false,
			expectedAllowOrigin:  "",
			expectedPreflightSet: false,
		},
		{
			name:                 "should set Allow-Origin when the origin is allowed and the request is simple",
			allowedOrigins:       []string{allowed},
			method:               "GET",
			origin:               allowed,
			expectedAllowOrigin:  allowed,
			expectedAnswered:     false,
			expectedPreflightSet: false,
		},
		{
			name:                 "should echo the origin when it is allowed and has a trailing slash",
			allowedOrigins:       []string{allowed},
			method:               "GET",
			origin:               allowed + "/",
			expectedAllowOrigin:  allowed + "/",
			expectedAnswered:     false,
			expectedPreflightSet: false,
		},
		{
			name:                 "should not set Allow-Origin when the origin is not allowed",
			allowedOrigins:       []string{allowed},
			method:               "GET",
			origin:               "https://evil.example",
			expectedAnswered:     false,
			expectedAllowOrigin:  "",
			expectedPreflightSet: false,
		},
		{
			name:                 "should not set Allow-Origin when the origin is a lookalike subdomain",
			allowedOrigins:       []string{allowed},
			method:               "GET",
			origin:               "http://localhost:3000.evil.example",
			expectedAnswered:     false,
			expectedAllowOrigin:  "",
			expectedPreflightSet: false,
		},
		{
			name:                 "should answer the preflight with Allow headers when the origin is allowed",
			allowedOrigins:       []string{allowed},
			method:               "OPTIONS",
			origin:               allowed,
			requestMethod:        "POST",
			expectedAnswered:     true,
			expectedAllowOrigin:  allowed,
			expectedPreflightSet: true,
		},
		{
			name:                 "should answer the preflight without Allow headers when the origin is not allowed",
			allowedOrigins:       []string{allowed},
			method:               "OPTIONS",
			origin:               "https://evil.example",
			requestMethod:        "POST",
			expectedAnswered:     true,
			expectedAllowOrigin:  "",
			expectedPreflightSet: false,
		},
		{
			name:                 "should not treat OPTIONS as preflight when there is no Request-Method",
			allowedOrigins:       []string{allowed},
			method:               "OPTIONS",
			origin:               allowed,
			expectedAllowOrigin:  allowed,
			expectedAnswered:     false,
			expectedPreflightSet: false,
		},
		{
			name:                 "should allow any origin when the list is a wildcard",
			allowedOrigins:       []string{"*"},
			method:               "GET",
			origin:               "https://cualquiera.example",
			expectedAllowOrigin:  "*",
			expectedAnswered:     false,
			expectedPreflightSet: false,
		},
		{
			name:                 "should answer the preflight for any origin when the list is a wildcard",
			allowedOrigins:       []string{"*"},
			method:               "OPTIONS",
			origin:               "https://cualquiera.example",
			requestMethod:        "DELETE",
			expectedAnswered:     true,
			expectedAllowOrigin:  "*",
			expectedPreflightSet: true,
		},
		{
			name:                 "should answer the preflight without Allow headers when the list is empty",
			method:               "OPTIONS",
			origin:               allowed,
			requestMethod:        "POST",
			expectedAnswered:     true,
			expectedAllowOrigin:  "",
			expectedPreflightSet: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			answered := newCORS(tc.allowedOrigins).apply(rec, corsRequest(tc.method, tc.origin, tc.requestMethod))

			h := rec.Header()
			assert.Equal(t, tc.expectedAnswered, answered)
			if answered {
				assert.Equal(t, http.StatusNoContent, rec.Code)
			}
			assert.Equal(t, tc.expectedAllowOrigin, h.Get("Access-Control-Allow-Origin"))
			assert.Equal(t, tc.expectedPreflightSet, h.Get("Access-Control-Allow-Methods") != "")
			if tc.expectedPreflightSet {
				assert.Equal(t, corsHeaders, h.Get("Access-Control-Allow-Headers"))
				assert.Equal(t, "600", h.Get("Access-Control-Max-Age"))
			}
			if tc.expectedAllowOrigin != "" {
				assert.Equal(t, "X-Request-ID, Retry-After", h.Get("Access-Control-Expose-Headers"))
			}
			if tc.origin != "" {
				assert.Equal(t, "Origin", h.Get("Vary"), "caches must vary by origin")
			}
			assert.Empty(t, h.Get("Access-Control-Allow-Credentials"), "credentials must never be allowed")
		})
	}
}

func TestCORSApply_CR02(t *testing.T) {
	testCases := []struct {
		name            string
		expectedHeaders string
		expectedMethods string
	}{
		{
			name:            "should allow only the documented headers and methods when the preflight origin is allowed",
			expectedHeaders: "Authorization, Content-Type, X-Complex-ID, X-Request-ID",
			expectedMethods: "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			newCORS([]string{"http://localhost:3000"}).apply(rec, corsRequest("OPTIONS", "http://localhost:3000", "POST"))

			assert.Equal(t, tc.expectedHeaders, rec.Header().Get("Access-Control-Allow-Headers"))
			assert.Equal(t, tc.expectedMethods, rec.Header().Get("Access-Control-Allow-Methods"))
		})
	}
}

func corsRequest(method, origin, requestMethod string) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/access", nil)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if requestMethod != "" {
		r.Header.Set("Access-Control-Request-Method", requestMethod)
	}
	return r
}
