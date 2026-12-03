package c4tests

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	api "superapp/auth/internal"
	"superapp/auth/internal/core/domain"
	authtokens "superapp/auth/internal/core/usecases/auth"
	authlogin "superapp/auth/internal/core/usecases/auth/login"
	authlogout "superapp/auth/internal/core/usecases/auth/logout"
	authrefresh "superapp/auth/internal/core/usecases/auth/refresh"
	appsessions "superapp/auth/internal/core/usecases/sessions"
	shared "superapp/auth/internal/presentation/shared"
)

func TestRefresh_Rotation(t *testing.T) {
	testCases := []struct {
		name               string
		expectedLength     int
		expectedHashLength int
	}{
		{
			name:               "should rotate the token, consume the old one and store only hashes when refreshing",
			expectedLength:     43,
			expectedHashLength: 64,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			_, old := e.loggedIn(t)

			res, err := e.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: old})

			require.NoError(t, err)
			assert.NotEmpty(t, res.Tokens.AccessToken)
			assert.NotEqual(t, old, res.Tokens.RefreshToken)
			assert.Len(t, old, tc.expectedLength, "256 bits in base64")
			assert.Len(t, authtokens.HashRefreshToken(old), tc.expectedHashLength)
			require.Contains(t, e.repo.Tokens, authtokens.HashRefreshToken(old))
			assert.True(t, e.repo.Tokens[authtokens.HashRefreshToken(old)].Consumed)
			assert.Contains(t, e.repo.Tokens, authtokens.HashRefreshToken(res.Tokens.RefreshToken))
			assert.NotContains(t, e.repo.Tokens, old, "the clear token must never be a key")
		})
	}
}

func TestRefresh_Reuse(t *testing.T) {
	testCases := []struct {
		name                   string
		expectedActiveSessions int
	}{
		{
			name:                   "should revoke the whole session when a consumed token is reused",
			expectedActiveSessions: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			userID, old := e.loggedIn(t)
			first, err := e.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: old})
			require.NoError(t, err)

			_, reuseErr := e.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: old})
			_, newTokenErr := e.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: first.Tokens.RefreshToken})

			assert.ErrorIs(t, reuseErr, domain.ErrInvalidToken)
			assert.ErrorIs(t, newTokenErr, domain.ErrInvalidToken)
			assert.Equal(t, tc.expectedActiveSessions, e.repo.ActiveSessions(userID))
		})
	}
}

func TestRefresh_Failure(t *testing.T) {
	errDatabase := errors.New("base de datos caida")
	testCases := []struct {
		name        string
		ttl         time.Duration
		setup       func(e *env, userID, token string) string
		expectedErr error
	}{
		{
			name: "should return ErrInvalidToken when the token is revoked",
			ttl:  thirtyDays,
			setup: func(e *env, _, token string) string {
				e.repo.Tokens[authtokens.HashRefreshToken(token)].Revoked = true
				return token
			},
			expectedErr: domain.ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the token is unknown",
			ttl:  thirtyDays,
			setup: func(*env, string, string) string {
				return "token-que-nunca-se-emitio"
			},
			expectedErr: domain.ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the session is already expired",
			ttl:  -time.Hour,
			setup: func(_ *env, _, token string) string {
				return token
			},
			expectedErr: domain.ErrInvalidToken,
		},
		{
			name: "should return ErrInvalidToken when the user is suspended",
			ttl:  thirtyDays,
			setup: func(e *env, userID, token string) string {
				e.repo.UsersByID[userID].Status = "SUSPENDED"
				return token
			},
			expectedErr: domain.ErrInvalidToken,
		},
		{
			name: "should propagate the error and not report an invalid token when the database fails",
			ttl:  thirtyDays,
			setup: func(e *env, _, token string) string {
				e.repo.ErrRotate = errDatabase
				return token
			},
			expectedErr: errDatabase,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(tc.ttl)
			userID, token := e.loggedIn(t)
			presented := tc.setup(e, userID, token)

			res, err := e.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: presented})

			assert.ErrorIs(t, err, tc.expectedErr)
			if tc.expectedErr != domain.ErrInvalidToken {
				assert.NotErrorIs(t, err, domain.ErrInvalidToken)
			}
			assert.Empty(t, res.Tokens.AccessToken)
			assert.Empty(t, res.Tokens.RefreshToken)
		})
	}
}

func TestHandler_Refresh(t *testing.T) {
	testCases := []struct {
		name              string
		token             string
		expectedStatus    int
		expectedRotations int
	}{
		{
			name:              "should return 401 without querying the database when the token exceeds 512 characters",
			token:             strings.Repeat("a", 513),
			expectedStatus:    http.StatusUnauthorized,
			expectedRotations: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			h := api.New(shared.Services{Refresh: e.refresh}, nil)

			w := post(h, "/api/v1/auth/refresh", `{"refresh_token":"`+tc.token+`"}`)

			assert.Equal(t, tc.expectedStatus, w.Code, w.Body.String())
			assert.Equal(t, tc.expectedRotations, e.repo.RotateCalls)
		})
	}
}

func TestLogout(t *testing.T) {
	testCases := []struct {
		name                   string
		useOwnToken            bool
		expectedActiveSessions int
		expectedRefreshErr     error
	}{
		{
			name:                   "should revoke the session and block refreshing when logging out with its token",
			useOwnToken:            true,
			expectedRefreshErr:     domain.ErrInvalidToken,
			expectedActiveSessions: 0,
		},
		{
			name:                   "should not fail nor affect other sessions when the token is unknown",
			expectedActiveSessions: 1,
			expectedRefreshErr:     nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			userID, token := e.loggedIn(t)
			presented := "no-existe"
			if tc.useOwnToken {
				presented = token
			}

			_, err := e.logout.Execute(ctx, authlogout.Requester{RefreshToken: presented})
			active := e.repo.ActiveSessions(userID)
			_, refreshErr := e.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: token})

			require.NoError(t, err)
			assert.Equal(t, tc.expectedActiveSessions, active)
			assert.ErrorIs(t, refreshErr, tc.expectedRefreshErr)
		})
	}
}

func TestLogoutAll(t *testing.T) {
	testCases := []struct {
		name                  string
		expectedOwnSessions   int
		expectedOtherSessions int
	}{
		{
			name:                  "should revoke every session of the user only when logging out of all devices",
			expectedOwnSessions:   0,
			expectedOtherSessions: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			userID, _ := e.loggedIn(t)
			_, err := e.login.Execute(ctx, authlogin.Requester{Email: okEmail, Password: okPassword})
			require.NoError(t, err)
			other := e.repo.SeedUser("otro@example.test", okPassword, "ACTIVE")
			_, err = e.login.Execute(ctx, authlogin.Requester{Email: "otro@example.test", Password: okPassword})
			require.NoError(t, err)
			require.Equal(t, 2, e.repo.ActiveSessions(userID))

			_, err = appsessions.New(e.repo).LogoutAll(ctx, appsessions.LogoutAllRequester{UserID: userID})

			require.NoError(t, err)
			assert.Equal(t, tc.expectedOwnSessions, e.repo.ActiveSessions(userID))
			assert.Equal(t, tc.expectedOtherSessions, e.repo.ActiveSessions(other.ID))
		})
	}
}
