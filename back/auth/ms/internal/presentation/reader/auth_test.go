package reader

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"superapp/auth/internal/core/usecases/auth/login"
	"superapp/auth/internal/core/usecases/auth/register"
)

func TestLoginRequest(t *testing.T) {
	testCases := []struct {
		name       string
		body       string
		userAgent  string
		expected   login.Requester
		expectedOK bool
	}{
		{
			name:      "should map the JSON body and User-Agent to the login requester when the body is valid",
			body:      `{"email":"user@example.com","password":"secret","device_name":"laptop"}`,
			userAgent: "test-client",
			expected: login.Requester{
				Email:     "user@example.com",
				Password:  "secret",
				Device:    "laptop",
				UserAgent: "test-client",
			},
			expectedOK: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			r.Header.Set("User-Agent", tc.userAgent)

			request, ok := LoginRequest(httptest.NewRecorder(), r)

			assert.Equal(t, tc.expectedOK, ok)
			assert.Equal(t, tc.expected.Email, request.Email)
			assert.Equal(t, tc.expected.Password, request.Password)
			assert.Equal(t, tc.expected.Device, request.Device)
			assert.Equal(t, tc.expected.UserAgent, request.UserAgent)
		})
	}
}

func TestRegisterRequest(t *testing.T) {
	testCases := []struct {
		name       string
		body       string
		expected   register.Requester
		expectedOK bool
	}{
		{
			name:       "should map the JSON body to the register requester when the body is valid",
			body:       `{"email":"user@example.com","password":"secret","full_name":"Test User"}`,
			expected:   register.Requester{Email: "user@example.com", Password: "secret", Name: "Test User"},
			expectedOK: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))

			request, ok := RegisterRequest(httptest.NewRecorder(), r)

			assert.Equal(t, tc.expectedOK, ok)
			assert.Equal(t, tc.expected.Email, request.Email)
			assert.Equal(t, tc.expected.Password, request.Password)
			assert.Equal(t, tc.expected.Name, request.Name)
		})
	}
}

func TestRefreshRequest(t *testing.T) {
	testCases := []struct {
		name          string
		body          string
		expectedToken string
		expectedOK    bool
	}{
		{
			name:          "should map the refresh token when the body is valid",
			body:          `{"refresh_token":"refresh-value"}`,
			expectedToken: "refresh-value",
			expectedOK:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))

			request, ok := RefreshRequest(httptest.NewRecorder(), r)

			assert.Equal(t, tc.expectedOK, ok)
			assert.Equal(t, tc.expectedToken, request.RefreshToken)
		})
	}
}

func TestLogoutRequest(t *testing.T) {
	testCases := []struct {
		name          string
		body          string
		expectedToken string
		expectedOK    bool
	}{
		{
			name:          "should map the refresh token when the body is valid",
			body:          `{"refresh_token":"refresh-value"}`,
			expectedToken: "refresh-value",
			expectedOK:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))

			request, ok := LogoutRequest(httptest.NewRecorder(), r)

			assert.Equal(t, tc.expectedOK, ok)
			assert.Equal(t, tc.expectedToken, request.RefreshToken)
		})
	}
}
