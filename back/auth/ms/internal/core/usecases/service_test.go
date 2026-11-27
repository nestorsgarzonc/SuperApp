package application

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/auth/internal/core/domain"
	"superapp/auth/internal/core/ports/repository"
	"superapp/auth/internal/core/ports/security"
	authusecase "superapp/auth/internal/core/usecases/auth"
	authlogin "superapp/auth/internal/core/usecases/auth/login"
	authlogout "superapp/auth/internal/core/usecases/auth/logout"
	authrefresh "superapp/auth/internal/core/usecases/auth/refresh"
	authregister "superapp/auth/internal/core/usecases/auth/register"
	authorizationusecase "superapp/auth/internal/core/usecases/authorization"
	"superapp/auth/internal/core/usecases/contracts"
	permissionusecase "superapp/auth/internal/core/usecases/permissions"
	roleusecase "superapp/auth/internal/core/usecases/roles"
	sessions "superapp/auth/internal/core/usecases/sessions"
	users "superapp/auth/internal/core/usecases/users"
	"superapp/auth/internal/testdoubles/spy"
	"superapp/auth/internal/testdoubles/stub"
)

func TestRegister(t *testing.T) {
	testCases := []struct {
		name                 string
		email                string
		password             string
		expectedErr          error
		expectedEmail        string
		expectedPersistEmail string
		expectedPersistHash  string
	}{
		{
			name:                 "should normalize the email and store only the hash when registration is valid",
			email:                "  User@Example.Test ",
			password:             "a-strong-password",
			expectedEmail:        "user@example.test",
			expectedPersistEmail: "user@example.test",
			expectedPersistHash:  "bcrypt-hash",
		},
		{
			name:        "should return ErrInvalidArgument when password is too weak",
			email:       "x@y.test",
			password:    "short",
			expectedErr: domain.ErrInvalidArgument,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &spy.Repository{}
			s := newTestApplication(repo, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			user, err := s.Register(context.Background(), tc.email, tc.password, "User")

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedEmail, user.Email)
			assert.Equal(t, tc.expectedPersistEmail, repo.CreatedEmail)
			assert.Equal(t, tc.expectedPersistHash, repo.CreatedHash)
		})
	}
}

func TestCheckPermission(t *testing.T) {
	testCases := []struct {
		name           string
		permissionCode string
		expectedErr    error
	}{
		{
			name:           "should return ErrInvalidArgument when permission code is invalid",
			permissionCode: "invalid permission code",
			expectedErr:    domain.ErrInvalidArgument,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			service := authorizationusecase.New(&spy.Repository{})

			_, err := service.CheckPermission(context.Background(), authorizationusecase.CheckPermissionRequester{
				UserID: "user-id", PermissionCode: tc.permissionCode,
			})

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestLogin(t *testing.T) {
	activeUser := &domain.User{ID: "u1", Email: "user@example.test", Status: "ACTIVE"}
	inactiveUser := &domain.User{ID: "u1", Email: "inactive@example.test", Status: "DISABLED"}
	testCases := []struct {
		name                  string
		user                  *domain.User
		email                 string
		password              string
		expectedErr           error
		expectedBurned        int
		expectedSessionFlow   bool
		expectedUserID        string
		expectedAccessToken   string
		expectRefreshNotEmpty bool
	}{
		{
			name:           "should return ErrInvalidCredentials and burn a dummy hash when the account does not exist",
			user:           activeUser,
			email:          "missing@example.test",
			password:       "wrong",
			expectedErr:    domain.ErrInvalidCredentials,
			expectedBurned: 1,
		},
		{
			name:        "should return ErrInvalidCredentials when the account is inactive",
			user:        inactiveUser,
			email:       "inactive@example.test",
			password:    "correct-password",
			expectedErr: domain.ErrInvalidCredentials,
		},
		{
			name:                  "should create a session and return tokens when credentials are valid",
			user:                  activeUser,
			email:                 " USER@example.test ",
			password:              "correct-password",
			expectedSessionFlow:   true,
			expectedUserID:        "u1",
			expectedAccessToken:   "signed-access-token",
			expectRefreshNotEmpty: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			pw := &spy.Passwords{}
			repo := &spy.Repository{User: tc.user, Hash: "hash"}
			s := newTestApplication(repo, pw, stub.Tokens{}, testIDs(), contracts.Config{AccessTTL: time.Minute, RefreshTTL: time.Hour})

			user, pair, err := s.Login(context.Background(), tc.email, tc.password, "phone", "ua", "127.0.0.1")

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedBurned, pw.Burned)
			assert.Equal(t, tc.expectedSessionFlow, repo.LoginUpdated)
			assert.Equal(t, tc.expectedSessionFlow, repo.SessionCreated)
			assert.Equal(t, tc.expectedUserID, user.ID)
			assert.Equal(t, tc.expectedAccessToken, pair.AccessToken)
			assert.Equal(t, tc.expectRefreshNotEmpty, pair.RefreshToken != "")
		})
	}
}

func TestRefresh(t *testing.T) {
	testCases := []struct {
		name         string
		presented    string
		expectedHash int
	}{
		{
			name:         "should rotate the token and persist only a 64-char hash when refreshing",
			presented:    "presented-refresh-token",
			expectedHash: 64,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &spy.Repository{}
			s := newTestApplication(repo, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{RefreshTTL: time.Hour})

			pair, err := s.Refresh(context.Background(), tc.presented)

			require.NoError(t, err)
			assert.NotEmpty(t, pair.RefreshToken)
			assert.NotEqual(t, tc.presented, repo.RefreshHash)
			assert.Len(t, repo.RotatedHash, tc.expectedHash)
			assert.NotEqual(t, pair.RefreshToken, repo.RotatedHash)
		})
	}
}

func TestCreateRole(t *testing.T) {
	testCases := []struct {
		name        string
		requester   roleusecase.CreateRequester
		expectedErr error
	}{
		{
			name:        "should return ErrInvalidArgument when a TENANT role has no tenant id",
			requester:   roleusecase.CreateRequester{Code: "TENANT_MANAGER", Name: "Manager", Scope: "TENANT"},
			expectedErr: domain.ErrInvalidArgument,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestApplication(&spy.Repository{}, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			_, err := s.CreateRole(context.Background(), tc.requester)

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestCreatePermission(t *testing.T) {
	testCases := []struct {
		name        string
		code        string
		expectedErr error
	}{
		{
			name:        "should return ErrInvalidArgument when the permission code is not namespaced",
			code:        "ADMIN",
			expectedErr: domain.ErrInvalidArgument,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestApplication(&spy.Repository{}, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			_, err := s.CreatePermission(context.Background(), permissionusecase.CreateRequester{Code: tc.code})

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestLogout(t *testing.T) {
	testCases := []struct {
		name  string
		token string
	}{
		{
			name:  "should pass a one-way hash of the refresh token to the repository when logging out",
			token: "opaque-refresh-token",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &spy.RevocationRepository{}
			s := newTestApplication(repo, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			err := s.Logout(context.Background(), tc.token)

			require.NoError(t, err)
			assert.NotEmpty(t, repo.RefreshHash)
			assert.NotEqual(t, tc.token, repo.RefreshHash)
		})
	}
}

func TestLogoutAll(t *testing.T) {
	testCases := []struct {
		name           string
		userID         string
		expectedUserID string
	}{
		{
			name:           "should revoke every session of the caller when logging out of all devices",
			userID:         "user-123",
			expectedUserID: "user-123",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &spy.RevocationRepository{}
			s := newTestApplication(repo, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			_, err := s.LogoutAll(context.Background(), sessions.LogoutAllRequester{UserID: tc.userID})

			require.NoError(t, err)
			assert.True(t, repo.AllCalled)
			assert.Equal(t, tc.expectedUserID, repo.UserID)
		})
	}
}

func TestUpdateUser(t *testing.T) {
	email, name := " NEW@EXAMPLE.TEST ", " New Name "
	validStatus, invalidStatus := "LOCKED", "SUPERUSER"
	testCases := []struct {
		name                string
		status              *string
		expectedErr         error
		expectedUpdatedID   string
		expectedStatusID    string
		expectedStatusValue string
	}{
		{
			name:                "should persist the update and status when the status is valid",
			status:              &validStatus,
			expectedUpdatedID:   "user-1",
			expectedStatusID:    "user-1",
			expectedStatusValue: "LOCKED",
		},
		{
			name:        "should return ErrInvalidArgument and not reach the repository when the status is invalid",
			status:      &invalidStatus,
			expectedErr: domain.ErrInvalidArgument,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &spy.ManagementRepository{User: &domain.User{ID: "user-1"}}
			s := newTestApplication(repo, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			_, err := s.UpdateUser(context.Background(), users.UpdateRequester{ID: "user-1", Email: &email, FullName: &name, Status: tc.status})

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedUpdatedID, repo.UpdatedUserID)
			assert.Equal(t, tc.expectedStatusID, repo.StatusUserID)
			assert.Equal(t, tc.expectedStatusValue, repo.Status)
		})
	}
}

func TestManagement(t *testing.T) {
	tenant := "tenant-1"
	updatedName, updatedCode := "Resident Updated", "homes.write"
	testCases := []struct {
		name string
		run  func(t *testing.T, s *testApplication, repo *spy.ManagementRepository)
	}{
		{
			name: "should return the generated role and persist its tenant when creating a role",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				role, err := s.CreateRole(context.Background(), roleusecase.CreateRequester{Code: "TENANT_ADMIN", Name: "Tenant Admin", Scope: "TENANT", TenantID: &tenant})

				require.NoError(t, err)
				assert.NotEmpty(t, role.ID)
				assert.True(t, role.Enabled)
				assert.Equal(t, role.ID, repo.Role.ID)
				require.NotNil(t, repo.Role.TenantID)
				assert.Equal(t, tenant, *repo.Role.TenantID)
			},
		},
		{
			name: "should delegate to the repository when updating a role",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.UpdateRole(context.Background(), roleusecase.UpdateRequester{RoleID: "role-1", Name: &updatedName, TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1", repo.UpdatedRoleID)
			},
		},
		{
			name: "should delegate to the repository when deleting a role",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.DeleteRole(context.Background(), roleusecase.DeleteRequester{RoleID: "role-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1", repo.DeletedRoleID)
			},
		},
		{
			name: "should return the generated permission id when creating a permission",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				permission, err := s.CreatePermission(context.Background(), permissionusecase.CreateRequester{Code: "homes.read", Description: "Read homes"})

				require.NoError(t, err)
				assert.NotEmpty(t, permission.ID)
				assert.Equal(t, permission.ID, repo.Permission.ID)
			},
		},
		{
			name: "should delegate to the repository when updating a permission",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.UpdatePermission(context.Background(), permissionusecase.UpdateRequester{PermissionID: "permission-1", Code: &updatedCode})

				require.NoError(t, err)
				assert.Equal(t, "permission-1", repo.UpdatedPermissionID)
			},
		},
		{
			name: "should delegate to the repository when deleting a permission",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.DeletePermission(context.Background(), permissionusecase.DeleteRequester{PermissionID: "permission-1"})

				require.NoError(t, err)
				assert.Equal(t, "permission-1", repo.DeletedPermissionID)
			},
		},
		{
			name: "should delegate to the repository when granting a permission to a role",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.GrantPermission(context.Background(), authorizationusecase.RolePermissionParams{RoleID: "role-1", PermissionID: "permission-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1:permission-1", repo.GrantedRole)
			},
		},
		{
			name: "should delegate to the repository when revoking a permission from a role",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.RevokePermission(context.Background(), authorizationusecase.RolePermissionParams{RoleID: "role-1", PermissionID: "permission-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1:permission-1", repo.RevokedRole)
			},
		},
		{
			name: "should keep the actor and tenant context when assigning a role",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.AssignRole(context.Background(), authorizationusecase.AssignRoleParams{UserID: "user-1", RoleID: "role-1", TenantID: &tenant, ActorID: "actor-1"})

				require.NoError(t, err)
				assert.Equal(t, "user-1", repo.AssignedUser)
				assert.Equal(t, "role-1", repo.AssignedRole)
				assert.Equal(t, "actor-1", repo.AssignedActor)
				require.NotNil(t, repo.AssignedTenant)
				assert.Equal(t, tenant, *repo.AssignedTenant)
			},
		},
		{
			name: "should delegate to the repository when removing a role from a user",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				_, err := s.RevokeRole(context.Background(), authorizationusecase.RevokeRoleParams{UserID: "user-1", RoleID: "role-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "user-1", repo.RevokedUser)
				assert.Equal(t, "role-1", repo.RevokedAssignedRole)
			},
		},
		{
			name: "should return every role when the user has multiple effective roles",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				roles, err := s.EffectiveRoles(context.Background(), authorizationusecase.EffectiveRolesRequester{UserID: "user-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Len(t, roles.Roles, 2)
			},
		},
		{
			name: "should return every permission when the user has multiple roles",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				permissions, err := s.EffectivePermissions(context.Background(), authorizationusecase.EffectivePermissionsRequester{UserID: "user-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Len(t, permissions.Permissions, 2)
			},
		},
		{
			name: "should allow the permission when the repository grants it",
			run: func(t *testing.T, s *testApplication, repo *spy.ManagementRepository) {
				result, err := s.CheckPermission(context.Background(), authorizationusecase.CheckPermissionRequester{UserID: "user-1", PermissionCode: "homes.read", TenantID: &tenant})

				require.NoError(t, err)
				assert.True(t, result.Allowed)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &spy.ManagementRepository{
				Role:           domain.Role{ID: "role-1"},
				Permission:     domain.Permission{ID: "permission-1"},
				RolesOut:       []domain.Role{{ID: "role-1", Code: "RESIDENT"}, {ID: "role-2", Code: "OWNER"}},
				PermissionsOut: []string{"homes.read", "payments.read"},
				Allowed:        true,
			}
			s := newTestApplication(repo, &spy.Passwords{}, stub.Tokens{}, testIDs(), contracts.Config{})

			tc.run(t, s, repo)
		})
	}
}

type testRepositories interface {
	repository.UserRepository
	repository.SessionRepository
	repository.RoleRepository
	repository.PermissionRepository
	repository.AuthorizationRepository
}

type testApplication struct {
	userManagement
	sessionManagement
	roleManagement
	permissionManagement
	authorizationManagement
	login    *authlogin.UseCase
	register *authregister.UseCase
	refresh  *authrefresh.UseCase
	logout   *authlogout.UseCase
}

type userManagement interface {
	GetUser(context.Context, users.GetRequester) (users.Presenter, error)
	UpdateUser(context.Context, users.UpdateRequester) (users.UpdatePresenter, error)
}
type sessionManagement interface {
	LogoutAll(context.Context, sessions.LogoutAllRequester) (sessions.LogoutAllPresenter, error)
	ListSessions(context.Context, sessions.ListRequester) (sessions.ListPresenter, error)
	RevokeSession(context.Context, sessions.RevokeParams) (sessions.RevokePresenter, error)
}
type roleManagement interface {
	CreateRole(context.Context, roleusecase.CreateRequester) (roleusecase.Presenter, error)
	UpdateRole(context.Context, roleusecase.UpdateRequester) (roleusecase.Presenter, error)
	DeleteRole(context.Context, roleusecase.DeleteRequester) (roleusecase.DeletePresenter, error)
	GetRole(context.Context, roleusecase.GetRequester) (roleusecase.Presenter, error)
	ListRoles(context.Context, roleusecase.ListRequester) (roleusecase.ListPresenter, error)
}
type permissionManagement interface {
	CreatePermission(context.Context, permissionusecase.CreateRequester) (permissionusecase.Presenter, error)
	UpdatePermission(context.Context, permissionusecase.UpdateRequester) (permissionusecase.Presenter, error)
	DeletePermission(context.Context, permissionusecase.DeleteRequester) (permissionusecase.DeletePresenter, error)
	GetPermission(context.Context, permissionusecase.GetRequester) (permissionusecase.Presenter, error)
	ListPermissions(context.Context, permissionusecase.ListRequester) (permissionusecase.ListPresenter, error)
}
type authorizationManagement interface {
	CheckPermission(context.Context, authorizationusecase.CheckPermissionRequester) (authorizationusecase.CheckPermissionPresenter, error)
	EffectivePermissions(context.Context, authorizationusecase.EffectivePermissionsRequester) (authorizationusecase.EffectivePermissionsPresenter, error)
	EffectiveRoles(context.Context, authorizationusecase.EffectiveRolesRequester) (authorizationusecase.EffectiveRolesPresenter, error)
	GrantPermission(context.Context, authorizationusecase.RolePermissionParams) (authorizationusecase.Presenter, error)
	RevokePermission(context.Context, authorizationusecase.RolePermissionParams) (authorizationusecase.Presenter, error)
	AssignRole(context.Context, authorizationusecase.AssignRoleParams) (authorizationusecase.Presenter, error)
	RevokeRole(context.Context, authorizationusecase.RevokeRoleParams) (authorizationusecase.Presenter, error)
}

func newTestApplication(repo testRepositories, passwords *spy.Passwords, tokens stub.Tokens, ids security.IDGenerator, cfg contracts.Config) *testApplication {
	return &testApplication{
		userManagement: users.New(repo), sessionManagement: sessions.New(repo),
		roleManagement: roleusecase.New(repo, ids), permissionManagement: permissionusecase.New(repo, ids),
		authorizationManagement: authorizationusecase.New(repo),
		login:                   authlogin.New(repo, repo, passwords, tokens, ids, cfg),
		register:                authregister.New(repo, passwords, ids),
		refresh:                 authrefresh.New(repo, tokens, ids, cfg),
		logout:                  authlogout.New(repo),
	}
}

func (s *testApplication) Register(ctx context.Context, email, password, name string) (authusecase.UserPresenter, error) {
	result, err := s.register.Execute(ctx, authregister.Requester{Email: email, Password: password, Name: name})
	return result.User, err
}

func (s *testApplication) Login(ctx context.Context, email, password, device, userAgent, ip string) (authusecase.UserPresenter, *contracts.TokenPair, error) {
	result, err := s.login.Execute(ctx, authlogin.Requester{Email: email, Password: password, Device: device, UserAgent: userAgent, IP: ip})
	return result.User, &result.Tokens, err
}

func (s *testApplication) Refresh(ctx context.Context, raw string) (*contracts.TokenPair, error) {
	result, err := s.refresh.Execute(ctx, authrefresh.Requester{RefreshToken: raw})
	return &result.Tokens, err
}

func (s *testApplication) Logout(ctx context.Context, raw string) error {
	_, err := s.logout.Execute(ctx, authlogout.Requester{RefreshToken: raw})
	return err
}

func testIDs() security.IDGenerator { return func() string { return "generated-id" } }
