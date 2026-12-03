package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	shared "superapp/auth/internal/presentation/shared"
	"superapp/auth/internal/testdoubles/stub"
)

func TestAPI_Login(t *testing.T) {
	testCases := []struct {
		name             string
		body             string
		leakedValue      string
		expectedStatus   int
		expectedContains string
	}{
		{
			name:             "should return a generic 401 without revealing the email when credentials are invalid",
			body:             `{"email":"known@example.test","password":"wrong"}`,
			leakedValue:      "known@example.test",
			expectedStatus:   http.StatusUnauthorized,
			expectedContains: "Invalid email or password",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := New(shared.Services{Login: stub.LoginFailure{}}, nil)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(tc.body))
			w := httptest.NewRecorder()

			api.ServeHTTP(w, r)

			assert.Equal(t, tc.expectedStatus, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), tc.leakedValue)
			assert.Contains(t, w.Body.String(), tc.expectedContains)
		})
	}
}
