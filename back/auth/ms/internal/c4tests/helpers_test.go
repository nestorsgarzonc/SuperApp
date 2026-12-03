package c4tests

// Utilidades de las pruebas C4. Los dobles viven en internal/testdoubles.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	authlogin "superapp/auth/internal/core/usecases/auth/login"
	authlogout "superapp/auth/internal/core/usecases/auth/logout"
	authrefresh "superapp/auth/internal/core/usecases/auth/refresh"
	authregister "superapp/auth/internal/core/usecases/auth/register"
	"superapp/auth/internal/core/usecases/contracts"
	"superapp/auth/internal/testdoubles/fake"
	"superapp/auth/internal/testdoubles/stub"
)

const (
	okEmail    = "ana@example.test"
	okPassword = "Correct#Pass12"
	thirtyDays = 30 * 24 * time.Hour
)

var ctx = context.Background()

// env arma los cuatro casos de uso reales sobre los dobles.
type env struct {
	repo     *fake.Repository
	pw       *fake.Passwords
	login    *authlogin.UseCase
	register *authregister.UseCase
	refresh  *authrefresh.UseCase
	logout   *authlogout.UseCase
}

func newEnv(refreshTTL time.Duration) *env {
	repo := fake.NewRepository()
	pw := &fake.Passwords{}
	var seq atomic.Int64
	ids := func() string { return fmt.Sprintf("id-%d", seq.Add(1)) }
	cfg := contracts.Config{AccessTTL: 15 * time.Minute, RefreshTTL: refreshTTL}
	return &env{
		repo:     repo,
		pw:       pw,
		login:    authlogin.New(repo, repo, pw, stub.Signer{}, ids, cfg),
		register: authregister.New(repo, pw, ids),
		refresh:  authrefresh.New(repo, stub.Signer{}, ids, cfg),
		logout:   authlogout.New(repo),
	}
}

// loggedIn crea un usuario activo, inicia sesión y devuelve el refresh token.
func (e *env) loggedIn(t *testing.T) (userID, refreshToken string) {
	t.Helper()
	u := e.repo.SeedUser(okEmail, okPassword, "ACTIVE")
	res, err := e.login.Execute(ctx, authlogin.Requester{Email: okEmail, Password: okPassword})
	require.NoError(t, err, "login de preparación")
	return u.ID, res.Tokens.RefreshToken
}

func post(h http.Handler, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
