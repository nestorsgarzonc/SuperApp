package stub

import (
	"context"
	"errors"
	"time"

	"superapp/auth/internal/core/ports/security"
	"superapp/auth/internal/core/usecases/auth/refresh"
)

// Signer emite access tokens predecibles "access.<user>.<session>".
type Signer struct{}

func (Signer) Issue(userID, sessionID string) (string, time.Time, error) {
	return "access." + userID + "." + sessionID, time.Now().Add(15 * time.Minute), nil
}

// Verifier acepta solo ValidToken y lo identifica como Subject.
type Verifier struct {
	ValidToken string
	Subject    string
}

func (v Verifier) Verify(raw string) (*security.TokenClaims, error) {
	if raw == v.ValidToken {
		return &security.TokenClaims{Subject: v.Subject, SessionID: "s1"}, nil
	}
	return nil, errors.New("token invalido")
}

// Refresh es un caso de uso de refresh que devuelve Err y cuenta las llamadas.
type Refresh struct {
	Err   error
	Calls int
}

func (s *Refresh) Execute(context.Context, refresh.Requester) (refresh.Presenter, error) {
	s.Calls++
	return refresh.Presenter{}, s.Err
}
