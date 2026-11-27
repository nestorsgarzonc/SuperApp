package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"superapp/auth/internal/core/domain"
	"superapp/auth/internal/core/usecases/auth/login"
	shared "superapp/auth/internal/presentation/shared"
)

func TestInvalidLogin(t *testing.T) {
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
			api := New(shared.Services{Login: loginFailureUseCase{}}, nil)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(tc.body))
			w := httptest.NewRecorder()

			api.ServeHTTP(w, r)

			assert.Equal(t, tc.expectedStatus, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), tc.leakedValue)
			assert.Contains(t, w.Body.String(), tc.expectedContains)
		})
	}
}

type loginFailureUseCase struct{}

func (loginFailureUseCase) Execute(context.Context, login.Requester) (login.Presenter, error) {
	return login.Presenter{}, domain.ErrInvalidCredentials
}
