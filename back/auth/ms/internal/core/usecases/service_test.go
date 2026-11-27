package application

import (
	"context"
	"errors"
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
			repo := &testRepository{}
			s := newTestApplication(repo, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

			user, err := s.Register(context.Background(), tc.email, tc.password, "User")

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedEmail, user.Email)
			assert.Equal(t, tc.expectedPersistEmail, repo.createdEmail)
			assert.Equal(t, tc.expectedPersistHash, repo.createdHash)
		})
	}
}

func TestCheckPermissionValidation(t *testing.T) {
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
			service := authorizationusecase.New(&testRepository{})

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
			pw := &testPasswords{}
			repo := &testRepository{user: tc.user, hash: "hash"}
			s := newTestApplication(repo, pw, testTokens{}, testIDs(), contracts.Config{AccessTTL: time.Minute, RefreshTTL: time.Hour})

			user, pair, err := s.Login(context.Background(), tc.email, tc.password, "phone", "ua", "127.0.0.1")

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedBurned, pw.burned)
			assert.Equal(t, tc.expectedSessionFlow, repo.loginUpdated)
			assert.Equal(t, tc.expectedSessionFlow, repo.sessionCreated)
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
			repo := &testRepository{}
			s := newTestApplication(repo, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{RefreshTTL: time.Hour})

			pair, err := s.Refresh(context.Background(), tc.presented)

			require.NoError(t, err)
			assert.NotEmpty(t, pair.RefreshToken)
			assert.NotEqual(t, tc.presented, repo.refreshHash)
			assert.Len(t, repo.rotatedHash, tc.expectedHash)
			assert.NotEqual(t, pair.RefreshToken, repo.rotatedHash)
		})
	}
}

func TestCreateRoleValidation(t *testing.T) {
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
			s := newTestApplication(&testRepository{}, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

			_, err := s.CreateRole(context.Background(), tc.requester)

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestCreatePermissionValidation(t *testing.T) {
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
			s := newTestApplication(&testRepository{}, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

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
		{name: "should pass a one-way hash of the refresh token to the repository when logging out", token: "opaque-refresh-token"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &revocationRepository{}
			s := newTestApplication(repo, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

			err := s.Logout(context.Background(), tc.token)

			require.NoError(t, err)
			assert.NotEmpty(t, repo.refreshHash)
			assert.NotEqual(t, tc.token, repo.refreshHash)
		})
	}
}

func TestLogoutAll(t *testing.T) {
	testCases := []struct {
		name           string
		userID         string
		expectedUserID string
	}{
		{name: "should revoke every session of the caller when logging out of all devices", userID: "user-123", expectedUserID: "user-123"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &revocationRepository{}
			s := newTestApplication(repo, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

			_, err := s.LogoutAll(context.Background(), sessions.LogoutAllRequester{UserID: tc.userID})

			require.NoError(t, err)
			assert.True(t, repo.allCalled)
			assert.Equal(t, tc.expectedUserID, repo.userID)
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
			repo := &managementRepository{user: &domain.User{ID: "user-1"}}
			s := newTestApplication(repo, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

			_, err := s.UpdateUser(context.Background(), users.UpdateRequester{ID: "user-1", Email: &email, FullName: &name, Status: tc.status})

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedUpdatedID, repo.updatedUserID)
			assert.Equal(t, tc.expectedStatusID, repo.statusUserID)
			assert.Equal(t, tc.expectedStatusValue, repo.status)
		})
	}
}

func TestRolePermissionManagementAndAuthorizationDelegation(t *testing.T) {
	tenant := "tenant-1"
	updatedName, updatedCode := "Resident Updated", "homes.write"
	testCases := []struct {
		name string
		run  func(t *testing.T, s *testApplication, repo *managementRepository)
	}{
		{
			name: "should return the generated role and persist its tenant when creating a role",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				role, err := s.CreateRole(context.Background(), roleusecase.CreateRequester{Code: "TENANT_ADMIN", Name: "Tenant Admin", Scope: "TENANT", TenantID: &tenant})

				require.NoError(t, err)
				assert.NotEmpty(t, role.ID)
				assert.True(t, role.Enabled)
				assert.Equal(t, role.ID, repo.role.ID)
				require.NotNil(t, repo.role.TenantID)
				assert.Equal(t, tenant, *repo.role.TenantID)
			},
		},
		{
			name: "should delegate to the repository when updating a role",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.UpdateRole(context.Background(), roleusecase.UpdateRequester{RoleID: "role-1", Name: &updatedName, TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1", repo.updatedRoleID)
			},
		},
		{
			name: "should delegate to the repository when deleting a role",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.DeleteRole(context.Background(), roleusecase.DeleteRequester{RoleID: "role-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1", repo.deletedRoleID)
			},
		},
		{
			name: "should return the generated permission id when creating a permission",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				permission, err := s.CreatePermission(context.Background(), permissionusecase.CreateRequester{Code: "homes.read", Description: "Read homes"})

				require.NoError(t, err)
				assert.NotEmpty(t, permission.ID)
				assert.Equal(t, permission.ID, repo.permission.ID)
			},
		},
		{
			name: "should delegate to the repository when updating a permission",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.UpdatePermission(context.Background(), permissionusecase.UpdateRequester{PermissionID: "permission-1", Code: &updatedCode})

				require.NoError(t, err)
				assert.Equal(t, "permission-1", repo.updatedPermissionID)
			},
		},
		{
			name: "should delegate to the repository when deleting a permission",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.DeletePermission(context.Background(), permissionusecase.DeleteRequester{PermissionID: "permission-1"})

				require.NoError(t, err)
				assert.Equal(t, "permission-1", repo.deletedPermissionID)
			},
		},
		{
			name: "should delegate to the repository when granting a permission to a role",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.GrantPermission(context.Background(), authorizationusecase.RolePermissionParams{RoleID: "role-1", PermissionID: "permission-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1:permission-1", repo.grantedRole)
			},
		},
		{
			name: "should delegate to the repository when revoking a permission from a role",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.RevokePermission(context.Background(), authorizationusecase.RolePermissionParams{RoleID: "role-1", PermissionID: "permission-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "role-1:permission-1", repo.revokedRole)
			},
		},
		{
			name: "should keep the actor and tenant context when assigning a role",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.AssignRole(context.Background(), authorizationusecase.AssignRoleParams{UserID: "user-1", RoleID: "role-1", TenantID: &tenant, ActorID: "actor-1"})

				require.NoError(t, err)
				assert.Equal(t, "user-1", repo.assignedUser)
				assert.Equal(t, "role-1", repo.assignedRole)
				assert.Equal(t, "actor-1", repo.assignedActor)
				require.NotNil(t, repo.assignedTenant)
				assert.Equal(t, tenant, *repo.assignedTenant)
			},
		},
		{
			name: "should delegate to the repository when removing a role from a user",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				_, err := s.RevokeRole(context.Background(), authorizationusecase.RevokeRoleParams{UserID: "user-1", RoleID: "role-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Equal(t, "user-1", repo.revokedUser)
				assert.Equal(t, "role-1", repo.revokedAssignedRole)
			},
		},
		{
			name: "should return every role when the user has multiple effective roles",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				roles, err := s.EffectiveRoles(context.Background(), authorizationusecase.EffectiveRolesRequester{UserID: "user-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Len(t, roles.Roles, 2)
			},
		},
		{
			name: "should return every permission when the user has multiple roles",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				permissions, err := s.EffectivePermissions(context.Background(), authorizationusecase.EffectivePermissionsRequester{UserID: "user-1", TenantID: &tenant})

				require.NoError(t, err)
				assert.Len(t, permissions.Permissions, 2)
			},
		},
		{
			name: "should allow the permission when the repository grants it",
			run: func(t *testing.T, s *testApplication, repo *managementRepository) {
				result, err := s.CheckPermission(context.Background(), authorizationusecase.CheckPermissionRequester{UserID: "user-1", PermissionCode: "homes.read", TenantID: &tenant})

				require.NoError(t, err)
				assert.True(t, result.Allowed)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &managementRepository{
				role:                 domain.Role{ID: "role-1"},
				permission:           domain.Permission{ID: "permission-1"},
				effectiveRoles:       []domain.Role{{ID: "role-1", Code: "RESIDENT"}, {ID: "role-2", Code: "OWNER"}},
				effectivePermissions: []string{"homes.read", "payments.read"},
				allowed:              true,
			}
			s := newTestApplication(repo, &testPasswords{}, testTokens{}, testIDs(), contracts.Config{})

			tc.run(t, s, repo)
		})
	}
}

type testRepository struct {
	repository.UserRepository
	repository.SessionRepository
	repository.RoleRepository
	repository.PermissionRepository
	repository.AuthorizationRepository
	user           *domain.User
	hash           string
	createdEmail   string
	createdHash    string
	refreshHash    string
	rotatedHash    string
	loginUpdated   bool
	sessionCreated bool
	burned         int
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

func newTestApplication(repo testRepositories, passwords *testPasswords, tokens testTokens, ids security.IDGenerator, cfg contracts.Config) *testApplication {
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

func (r *testRepository) CreateUser(_ context.Context, params repository.CreateUserParams) (*domain.User, error) {
	r.createdEmail = params.Email
	r.createdHash = params.PasswordHash
	return &domain.User{ID: params.ID, Email: params.Email, FullName: params.FullName, Status: "ACTIVE"}, nil
}
func (r *testRepository) UserByEmail(_ context.Context, email string) (*domain.User, string, error) {
	if email == "missing@example.test" {
		return nil, "", nil
	}
	return r.user, r.hash, nil
}
func (r *testRepository) SetLastLogin(context.Context, string) error {
	r.loginUpdated = true
	return nil
}
func (r *testRepository) CreateSession(_ context.Context, params repository.CreateSessionParams) error {
	r.sessionCreated = true
	r.refreshHash = params.RefreshHash
	return nil
}
func (r *testRepository) RotateRefresh(_ context.Context, params repository.RotateRefreshParams) (repository.RotateRefreshResult, error) {
	r.refreshHash = params.OldHash
	r.rotatedHash = params.NewHash
	return repository.RotateRefreshResult{SessionID: "session", UserID: "user"}, nil
}
func (r *testRepository) CreateRole(context.Context, domain.Role) error { return nil }

type testPasswords struct {
	hash   string
	burned int
}

func (p *testPasswords) Hash(string) (string, error) { return "bcrypt-hash", nil }
func (p *testPasswords) Verify(_, password string) error {
	if password == "correct-password" {
		return nil
	}
	return errors.New("bad password")
}
func (p *testPasswords) Burn(string) { p.burned++ }

type testTokens struct{}

func (testTokens) Issue(string, string) (string, time.Time, error) {
	return "signed-access-token", time.Now().Add(time.Minute), nil
}
func (testTokens) Verify(string) (*security.TokenClaims, error) { return nil, nil }
func (testTokens) JWKS() map[string]any                         { return nil }

func testIDs() security.IDGenerator { return func() string { return "generated-id" } }

type revocationRepository struct {
	testRepository
	refreshHash, userID string
	allCalled           bool
}

func (r *revocationRepository) RevokeRefresh(_ context.Context, hash string) error {
	r.refreshHash = hash
	return nil
}
func (r *revocationRepository) RevokeAllSessions(_ context.Context, userID string) error {
	r.userID = userID
	r.allCalled = true
	return nil
}

type managementRepository struct {
	testRepository
	user                 *domain.User
	updatedUserID        string
	statusUserID, status string
	role                 domain.Role
	updatedRoleID        string
	deletedRoleID        string
	permission           domain.Permission
	updatedPermissionID  string
	deletedPermissionID  string
	grantedRole          string
	revokedRole          string
	assignedUser         string
	assignedRole         string
	assignedActor        string
	assignedTenant       *string
	revokedUser          string
	revokedAssignedRole  string
	allowed              bool
	effectiveRoles       []domain.Role
	effectivePermissions []string
}

func (r *managementRepository) CreateUser(_ context.Context, params repository.CreateUserParams) (*domain.User, error) {
	r.user = &domain.User{ID: params.ID, Email: params.Email, FullName: params.FullName, Status: "ACTIVE"}
	return r.user, nil
}
func (r *managementRepository) UserByID(context.Context, string) (*domain.User, error) {
	return r.user, nil
}
func (r *managementRepository) RoleByID(context.Context, string, *string) (*domain.Role, error) {
	return &r.role, nil
}
func (r *managementRepository) PermissionByID(context.Context, string) (*domain.Permission, error) {
	return &r.permission, nil
}
func (r *managementRepository) UpdateUser(_ context.Context, params repository.UpdateUserParams) error {
	r.updatedUserID = params.ID
	if params.Status != nil {
		r.statusUserID, r.status = params.ID, *params.Status
	}
	return nil
}
func (r *managementRepository) CreateRole(_ context.Context, role domain.Role) error {
	r.role = role
	return nil
}
func (r *managementRepository) UpdateRole(_ context.Context, role domain.Role, _ *string) error {
	r.updatedRoleID = role.ID
	return nil
}
func (r *managementRepository) DeleteRole(_ context.Context, id string, _ *string) error {
	r.deletedRoleID = id
	return nil
}
func (r *managementRepository) CreatePermission(_ context.Context, permission domain.Permission) error {
	r.permission = permission
	return nil
}
func (r *managementRepository) UpdatePermission(_ context.Context, permission domain.Permission) error {
	r.updatedPermissionID = permission.ID
	return nil
}
func (r *managementRepository) DeletePermission(_ context.Context, id string) error {
	r.deletedPermissionID = id
	return nil
}
func (r *managementRepository) GrantPermission(_ context.Context, params repository.RolePermissionParams) error {
	r.grantedRole = params.RoleID + ":" + params.PermissionID
	return nil
}
func (r *managementRepository) RevokePermission(_ context.Context, params repository.RolePermissionParams) error {
	r.grantedRole = ""
	r.revokedRole = params.RoleID + ":" + params.PermissionID
	return nil
}
func (r *managementRepository) AssignRole(_ context.Context, params repository.AssignRoleParams) error {
	r.assignedUser, r.assignedRole = params.UserID, params.RoleID
	r.assignedActor, r.assignedTenant = params.ActorID, params.TenantID
	return nil
}
func (r *managementRepository) RevokeRole(_ context.Context, params repository.RevokeRoleParams) error {
	r.revokedUser, r.revokedAssignedRole = params.UserID, params.RoleID
	return nil
}
func (r *managementRepository) EffectiveRoles(context.Context, string, *string) ([]domain.Role, error) {
	return r.effectiveRoles, nil
}
func (r *managementRepository) EffectivePermissions(context.Context, string, *string) ([]string, error) {
	return r.effectivePermissions, nil
}
func (r *managementRepository) PermissionAllowed(context.Context, repository.PermissionAllowedParams) (bool, error) {
	return r.allowed, nil
}
