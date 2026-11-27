// Package stub contiene dobles con respuestas fijas (STUBs).
package stub

import (
	"context"
	"time"

	"superapp/auth/internal/core/domain"
	"superapp/auth/internal/core/ports/security"
	"superapp/auth/internal/core/usecases/auth/login"
)

type Tokens struct{}

func (Tokens) Issue(string, string) (string, time.Time, error) {
	return "signed-access-token", time.Now().Add(time.Minute), nil
}
func (Tokens) Verify(string) (*security.TokenClaims, error) { return nil, nil }
func (Tokens) JWKS() map[string]any                         { return nil }

// LoginFailure es un caso de uso de login que siempre falla con credenciales inválidas.
type LoginFailure struct{}

func (LoginFailure) Execute(context.Context, login.Requester) (login.Presenter, error) {
	return login.Presenter{}, domain.ErrInvalidCredentials
}
