package c4tests

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	api "superapp/auth/internal"
	"superapp/auth/internal/core/domain"
	shared "superapp/auth/internal/presentation/shared"
	"superapp/auth/internal/testdoubles/stub"
)

func TestHandler_ErrorMapping(t *testing.T) {
	testCases := []struct {
		name           string
		err            error
		expectedStatus int
		expectedAbsent []string
	}{
		{
			name:           "should return 401 when the token is invalid",
			err:            domain.ErrInvalidToken,
			expectedStatus: http.StatusUnauthorized,
			expectedAbsent: nil,
		},
		{
			name:           "should return 401 when the credentials are invalid",
			err:            domain.ErrInvalidCredentials,
			expectedStatus: http.StatusUnauthorized,
			expectedAbsent: nil,
		},
		{
			name:           "should return 403 when the action is forbidden",
			err:            domain.ErrForbidden,
			expectedStatus: http.StatusForbidden,
			expectedAbsent: nil,
		},
		{
			name:           "should return 403 when the account is disabled",
			err:            domain.ErrAccountDisabled,
			expectedStatus: http.StatusForbidden,
			expectedAbsent: nil,
		},
		{
			name:           "should return 404 when the resource is not found",
			err:            domain.ErrNotFound,
			expectedStatus: http.StatusNotFound,
			expectedAbsent: nil,
		},
		{
			name:           "should return 409 when there is a conflict",
			err:            domain.ErrConflict,
			expectedStatus: http.StatusConflict,
			expectedAbsent: nil,
		},
		{
			name:           "should return 409 when the email is taken",
			err:            domain.ErrEmailTaken,
			expectedStatus: http.StatusConflict,
			expectedAbsent: nil,
		},
		{
			name:           "should return 400 when the argument is invalid",
			err:            domain.ErrInvalidArgument,
			expectedStatus: http.StatusBadRequest,
			expectedAbsent: nil,
		},
		{
			name:           "should return 500 without leaking details when the error is unknown",
			err:            errors.New("pq: password authentication failed for user admin"),
			expectedStatus: http.StatusInternalServerError,
			expectedAbsent: []string{"pq:", "admin"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := api.New(shared.Services{Refresh: &stub.Refresh{Err: tc.err}}, nil)

			w := post(h, "/api/v1/auth/refresh", `{"refresh_token":"abc"}`)

			assert.Equal(t, tc.expectedStatus, w.Code)
			for _, absent := range tc.expectedAbsent {
				assert.NotContains(t, w.Body.String(), absent)
			}
		})
	}
}

func TestHandler_RejectedBody(t *testing.T) {
	testCases := []struct {
		name string
		body string

		expectedStatus int
		expectedCalls  int
	}{
		{
			name:           "should return 400 without calling the use case when the body exceeds 1MB",
			body:           `{"refresh_token":"` + strings.Repeat("a", (1<<20)+10) + `"}`,
			expectedStatus: http.StatusBadRequest,
			expectedCalls:  0,
		},
		{
			name:           "should return 400 without calling the use case when there is an unknown field",
			body:           `{"refresh_token":"abc","extra":1}`,
			expectedStatus: http.StatusBadRequest,
			expectedCalls:  0,
		},
		{
			name:           "should return 400 without calling the use case when there are two json values",
			body:           `{"refresh_token":"abc"}{"refresh_token":"abc"}`,
			expectedStatus: http.StatusBadRequest,
			expectedCalls:  0,
		},
		{
			name:           "should return 400 without calling the use case when the json is invalid",
			body:           `{"refresh_token":`,
			expectedStatus: http.StatusBadRequest,
			expectedCalls:  0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			useCase := &stub.Refresh{}
			h := api.New(shared.Services{Refresh: useCase}, nil)

			w := post(h, "/api/v1/auth/refresh", tc.body)

			assert.Equal(t, tc.expectedStatus, w.Code)
			assert.Equal(t, tc.expectedCalls, useCase.Calls)
		})
	}
}

func TestHandler_Method(t *testing.T) {
	testCases := []struct {
		name           string
		method         string
		expectedStatus int
	}{
		{
			name:           "should return 405 when the method is not supported",
			method:         "TRACE",
			expectedStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := api.New(shared.Services{}, nil)
			w := httptest.NewRecorder()

			h.ServeHTTP(w, httptest.NewRequest(tc.method, "/api/v1/auth/login", nil))

			assert.Equal(t, tc.expectedStatus, w.Code)
		})
	}
}

func TestHandler_Login(t *testing.T) {
	testCases := []struct {
		name             string
		seedUser         bool
		body             string
		expectedStatus   int
		expectedContains string
		expectedAbsent   string
	}{
		{
			name:             "should return 400 without creating a session when the device name exceeds 128 characters",
			seedUser:         true,
			body:             `{"email":"` + okEmail + `","password":"` + okPassword + `","device_name":"` + strings.Repeat("d", 129) + `"}`,
			expectedStatus:   http.StatusBadRequest,
			expectedContains: "",
			expectedAbsent:   "",
		},
		{
			name:             "should return a generic 401 without naming the email when the login fails",
			body:             `{"email":"nadie@example.test","password":"x"}`,
			expectedStatus:   http.StatusUnauthorized,
			expectedContains: "invalid_credentials",
			expectedAbsent:   "nadie@example.test",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			if tc.seedUser {
				e.repo.SeedUser(okEmail, okPassword, "ACTIVE")
			}
			h := api.New(shared.Services{Login: e.login}, nil)

			w := post(h, "/api/v1/auth/login", tc.body)

			assert.Equal(t, tc.expectedStatus, w.Code)
			assert.Zero(t, e.repo.CreateSessionCalls)
			assert.Contains(t, w.Body.String(), tc.expectedContains)
			if tc.expectedAbsent != "" {
				assert.NotContains(t, w.Body.String(), tc.expectedAbsent)
			}
		})
	}
}
