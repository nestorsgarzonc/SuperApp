// Package spy contiene dobles que registran cómo se les usó (SPYs).
package spy

import (
	"context"
	"errors"

	"superapp/auth/internal/core/domain"
	"superapp/auth/internal/core/ports/repository"
)

type Repository struct {
	repository.UserRepository
	repository.SessionRepository
	repository.RoleRepository
	repository.PermissionRepository
	repository.AuthorizationRepository
	User           *domain.User
	Hash           string
	CreatedEmail   string
	CreatedHash    string
	RefreshHash    string
	RotatedHash    string
	LoginUpdated   bool
	SessionCreated bool
	Burned         int
}

func (r *Repository) CreateUser(_ context.Context, params repository.CreateUserParams) (*domain.User, error) {
	r.CreatedEmail = params.Email
	r.CreatedHash = params.PasswordHash
	return &domain.User{ID: params.ID, Email: params.Email, FullName: params.FullName, Status: "ACTIVE"}, nil
}
func (r *Repository) UserByEmail(_ context.Context, email string) (*domain.User, string, error) {
	if email == "missing@example.test" {
		return nil, "", nil
	}
	return r.User, r.Hash, nil
}
func (r *Repository) SetLastLogin(context.Context, string) error {
	r.LoginUpdated = true
	return nil
}
func (r *Repository) CreateSession(_ context.Context, params repository.CreateSessionParams) error {
	r.SessionCreated = true
	r.RefreshHash = params.RefreshHash
	return nil
}
func (r *Repository) RotateRefresh(_ context.Context, params repository.RotateRefreshParams) (repository.RotateRefreshResult, error) {
	r.RefreshHash = params.OldHash
	r.RotatedHash = params.NewHash
	return repository.RotateRefreshResult{SessionID: "session", UserID: "user"}, nil
}
func (r *Repository) CreateRole(context.Context, domain.Role) error { return nil }

type RevocationRepository struct {
	Repository
	RefreshHash, UserID string
	AllCalled           bool
}

func (r *RevocationRepository) RevokeRefresh(_ context.Context, hash string) error {
	r.RefreshHash = hash
	return nil
}
func (r *RevocationRepository) RevokeAllSessions(_ context.Context, userID string) error {
	r.UserID = userID
	r.AllCalled = true
	return nil
}

type ManagementRepository struct {
	Repository
	User                 *domain.User
	UpdatedUserID        string
	StatusUserID, Status string
	Role                 domain.Role
	UpdatedRoleID        string
	DeletedRoleID        string
	Permission           domain.Permission
	UpdatedPermissionID  string
	DeletedPermissionID  string
	GrantedRole          string
	RevokedRole          string
	AssignedUser         string
	AssignedRole         string
	AssignedActor        string
	AssignedTenant       *string
	RevokedUser          string
	RevokedAssignedRole  string
	Allowed              bool
	RolesOut             []domain.Role
	PermissionsOut       []string
}

func (r *ManagementRepository) CreateUser(_ context.Context, params repository.CreateUserParams) (*domain.User, error) {
	r.User = &domain.User{ID: params.ID, Email: params.Email, FullName: params.FullName, Status: "ACTIVE"}
	return r.User, nil
}
func (r *ManagementRepository) UserByID(context.Context, string) (*domain.User, error) {
	return r.User, nil
}
func (r *ManagementRepository) RoleByID(context.Context, string, *string) (*domain.Role, error) {
	return &r.Role, nil
}
func (r *ManagementRepository) PermissionByID(context.Context, string) (*domain.Permission, error) {
	return &r.Permission, nil
}
func (r *ManagementRepository) UpdateUser(_ context.Context, params repository.UpdateUserParams) error {
	r.UpdatedUserID = params.ID
	if params.Status != nil {
		r.StatusUserID, r.Status = params.ID, *params.Status
	}
	return nil
}
func (r *ManagementRepository) CreateRole(_ context.Context, role domain.Role) error {
	r.Role = role
	return nil
}
func (r *ManagementRepository) UpdateRole(_ context.Context, role domain.Role, _ *string) error {
	r.UpdatedRoleID = role.ID
	return nil
}
func (r *ManagementRepository) DeleteRole(_ context.Context, id string, _ *string) error {
	r.DeletedRoleID = id
	return nil
}
func (r *ManagementRepository) CreatePermission(_ context.Context, permission domain.Permission) error {
	r.Permission = permission
	return nil
}
func (r *ManagementRepository) UpdatePermission(_ context.Context, permission domain.Permission) error {
	r.UpdatedPermissionID = permission.ID
	return nil
}
func (r *ManagementRepository) DeletePermission(_ context.Context, id string) error {
	r.DeletedPermissionID = id
	return nil
}
func (r *ManagementRepository) GrantPermission(_ context.Context, params repository.RolePermissionParams) error {
	r.GrantedRole = params.RoleID + ":" + params.PermissionID
	return nil
}
func (r *ManagementRepository) RevokePermission(_ context.Context, params repository.RolePermissionParams) error {
	r.GrantedRole = ""
	r.RevokedRole = params.RoleID + ":" + params.PermissionID
	return nil
}
func (r *ManagementRepository) AssignRole(_ context.Context, params repository.AssignRoleParams) error {
	r.AssignedUser, r.AssignedRole = params.UserID, params.RoleID
	r.AssignedActor, r.AssignedTenant = params.ActorID, params.TenantID
	return nil
}
func (r *ManagementRepository) RevokeRole(_ context.Context, params repository.RevokeRoleParams) error {
	r.RevokedUser, r.RevokedAssignedRole = params.UserID, params.RoleID
	return nil
}
func (r *ManagementRepository) EffectiveRoles(context.Context, string, *string) ([]domain.Role, error) {
	return r.RolesOut, nil
}
func (r *ManagementRepository) EffectivePermissions(context.Context, string, *string) ([]string, error) {
	return r.PermissionsOut, nil
}
func (r *ManagementRepository) PermissionAllowed(context.Context, repository.PermissionAllowedParams) (bool, error) {
	return r.Allowed, nil
}

type Passwords struct {
	Burned int
}

func (p *Passwords) Hash(string) (string, error) { return "bcrypt-hash", nil }
func (p *Passwords) Verify(_, password string) error {
	if password == "correct-password" {
		return nil
	}
	return errors.New("bad password")
}
func (p *Passwords) Burn(string) { p.Burned++ }
