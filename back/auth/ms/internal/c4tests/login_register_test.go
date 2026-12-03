package c4tests

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/auth/internal/core/domain"
	authlogin "superapp/auth/internal/core/usecases/auth/login"
	authregister "superapp/auth/internal/core/usecases/auth/register"
)

func TestLogin_Success(t *testing.T) {
	testCases := []struct {
		name  string
		email string

		expectedEmail          string
		expectedExpiresIn      int
		expectedSessions       int
		expectedLastLoginCalls int
	}{
		{
			name:                   "should create a session and return tokens when the credentials are valid",
			email:                  okEmail,
			expectedEmail:          okEmail,
			expectedExpiresIn:      900,
			expectedSessions:       1,
			expectedLastLoginCalls: 1,
		},
		{
			name:                   "should log in when the email has capitals and spaces",
			email:                  "  ANA@Example.Test  ",
			expectedEmail:          okEmail,
			expectedExpiresIn:      900,
			expectedSessions:       1,
			expectedLastLoginCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			user := e.repo.SeedUser(okEmail, okPassword, "ACTIVE")

			res, err := e.login.Execute(ctx, authlogin.Requester{Email: tc.email, Password: okPassword, Device: "pruebas"})

			require.NoError(t, err)
			assert.Equal(t, user.ID, res.User.ID)
			assert.Equal(t, tc.expectedEmail, res.User.Email)
			assert.NotEmpty(t, res.Tokens.AccessToken)
			assert.NotEmpty(t, res.Tokens.RefreshToken)
			assert.EqualValues(t, tc.expectedExpiresIn, res.Tokens.ExpiresIn)
			assert.Equal(t, tc.expectedSessions, e.repo.CreateSessionCalls)
			assert.Equal(t, tc.expectedLastLoginCalls, e.repo.SetLastLoginCalls)
		})
	}
}

func TestLogin_Failure(t *testing.T) {
	errDatabase := errors.New("base de datos caida")
	errSession := errors.New("no se pudo guardar la sesion")
	testCases := []struct {
		name                 string
		email                string
		password             string
		status               string
		findErr              error
		sessionErr           error
		expectedErr          error
		expectedBurned       int
		expectedSessionCalls int
	}{
		{
			name:                 "should return ErrInvalidCredentials and burn a hash when the email does not exist",
			email:                "nadie@example.test",
			password:             okPassword,
			status:               "ACTIVE",
			expectedErr:          domain.ErrInvalidCredentials,
			expectedBurned:       1,
			expectedSessionCalls: 0,
		},
		{
			name:                 "should return ErrInvalidCredentials without a session when the password is wrong",
			email:                okEmail,
			password:             "otra-contrasena",
			status:               "ACTIVE",
			expectedErr:          domain.ErrInvalidCredentials,
			expectedBurned:       0,
			expectedSessionCalls: 0,
		},
		{
			name:                 "should return ErrInvalidCredentials without a session when the account is suspended",
			email:                okEmail,
			password:             okPassword,
			status:               "SUSPENDED",
			expectedErr:          domain.ErrInvalidCredentials,
			expectedBurned:       0,
			expectedSessionCalls: 0,
		},
		{
			name:                 "should propagate the error without tokens when the database fails",
			email:                okEmail,
			password:             okPassword,
			status:               "ACTIVE",
			findErr:              errDatabase,
			expectedErr:          errDatabase,
			expectedBurned:       0,
			expectedSessionCalls: 0,
		},
		{
			name:                 "should return no token when saving the session fails",
			email:                okEmail,
			password:             okPassword,
			status:               "ACTIVE",
			sessionErr:           errSession,
			expectedErr:          errSession,
			expectedSessionCalls: 1,
			expectedBurned:       0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			e.repo.SeedUser(okEmail, okPassword, tc.status)
			e.repo.ErrUserByEmail, e.repo.ErrCreateSession = tc.findErr, tc.sessionErr

			res, err := e.login.Execute(ctx, authlogin.Requester{Email: tc.email, Password: tc.password, Device: "pruebas"})

			assert.ErrorIs(t, err, tc.expectedErr)
			if tc.expectedErr == domain.ErrInvalidCredentials {
				assert.EqualError(t, err, domain.ErrInvalidCredentials.Error(), "failures must be indistinguishable")
			} else {
				assert.NotErrorIs(t, err, domain.ErrInvalidCredentials)
			}
			assert.Empty(t, res.Tokens.AccessToken)
			assert.Empty(t, res.Tokens.RefreshToken)
			assert.Equal(t, tc.expectedBurned, e.pw.Burned)
			assert.Equal(t, tc.expectedSessionCalls, e.repo.CreateSessionCalls)
		})
	}
}

func TestRegister_Valid(t *testing.T) {
	testCases := []struct {
		name          string
		email         string
		password      string
		fullName      string
		expectedEmail string
	}{
		{
			name:          "should store only the hash when the data is valid",
			email:         "nuevo@example.test",
			password:      "Una-Clave-Larga-1",
			fullName:      "Nuevo Usuario",
			expectedEmail: "nuevo@example.test",
		},
		{
			name:          "should normalize the email when it has capitals and spaces",
			email:         "  Ana@Example.TEST ",
			password:      "Una-Clave-Larga-1",
			fullName:      "Ana",
			expectedEmail: "ana@example.test",
		},
		{
			name:          "should accept the name when it has 200 characters",
			email:         "ana@example.test",
			password:      "Una-Clave-Larga-1",
			fullName:      strings.Repeat("a", 200),
			expectedEmail: "ana@example.test",
		},
		{
			name:          "should accept the password when it has 12 bytes",
			email:         "ana@example.test",
			password:      strings.Repeat("a", 12),
			fullName:      "Ana",
			expectedEmail: "ana@example.test",
		},
		{
			name:          "should accept the password when it has 72 bytes",
			email:         "ana@example.test",
			password:      strings.Repeat("a", 72),
			fullName:      "Ana",
			expectedEmail: "ana@example.test",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)

			res, err := e.register.Execute(ctx, authregister.Requester{Email: tc.email, Password: tc.password, Name: tc.fullName})

			require.NoError(t, err)
			assert.Equal(t, tc.expectedEmail, res.User.Email)
			assert.Equal(t, "ACTIVE", res.User.Status)
			assert.Equal(t, tc.expectedEmail, e.repo.CreatedEmail)
			assert.NotEmpty(t, e.repo.CreatedHash)
			assert.NotEqual(t, tc.password, e.repo.CreatedHash)
		})
	}
}

func TestRegister_Invalid(t *testing.T) {
	testCases := []struct {
		name     string
		email    string
		password string
		fullName string

		expectedErr         error
		expectedCreateCalls int
	}{
		{
			name:                "should return ErrInvalidArgument when the email has no at sign",
			email:               "sin-arroba",
			password:            "Una-Clave-Larga-1",
			fullName:            "Ana",
			expectedErr:         domain.ErrInvalidArgument,
			expectedCreateCalls: 0,
		},
		{
			name:                "should return ErrInvalidArgument when the email carries a name",
			email:               "Ana <ana@example.test>",
			password:            "Una-Clave-Larga-1",
			fullName:            "Ana",
			expectedErr:         domain.ErrInvalidArgument,
			expectedCreateCalls: 0,
		},
		{
			name:                "should return ErrInvalidArgument when the name is only spaces",
			email:               "ana@example.test",
			password:            "Una-Clave-Larga-1",
			fullName:            "   ",
			expectedErr:         domain.ErrInvalidArgument,
			expectedCreateCalls: 0,
		},
		{
			name:                "should return ErrInvalidArgument when the name has 201 characters",
			email:               "ana@example.test",
			password:            "Una-Clave-Larga-1",
			fullName:            strings.Repeat("a", 201),
			expectedErr:         domain.ErrInvalidArgument,
			expectedCreateCalls: 0,
		},
		{
			name:                "should return ErrInvalidArgument when the password has 11 bytes",
			email:               "ana@example.test",
			password:            strings.Repeat("a", 11),
			fullName:            "Ana",
			expectedErr:         domain.ErrInvalidArgument,
			expectedCreateCalls: 0,
		},
		{
			name:                "should return ErrInvalidArgument when the password has 73 bytes",
			email:               "ana@example.test",
			password:            strings.Repeat("a", 73),
			fullName:            "Ana",
			expectedErr:         domain.ErrInvalidArgument,
			expectedCreateCalls: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)

			_, err := e.register.Execute(ctx, authregister.Requester{Email: tc.email, Password: tc.password, Name: tc.fullName})

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedCreateCalls, e.repo.CreateUserCalls)
		})
	}
}

func TestRegister_Duplicate(t *testing.T) {
	testCases := []struct {
		name        string
		secondEmail string
		expectedErr error
	}{
		{
			name:        "should return ErrEmailTaken when the email is already registered with other capitals",
			secondEmail: "ANA@example.test",
			expectedErr: domain.ErrEmailTaken,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(thirtyDays)
			_, err := e.register.Execute(ctx, authregister.Requester{Email: "ana@example.test", Password: "Una-Clave-Larga-1", Name: "Ana"})
			require.NoError(t, err)

			_, err = e.register.Execute(ctx, authregister.Requester{Email: tc.secondEmail, Password: "Otra-Clave-Larga-2", Name: "Ana Dos"})

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}
