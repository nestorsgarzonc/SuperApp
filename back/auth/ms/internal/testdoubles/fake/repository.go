// Package fake contiene implementaciones funcionales simplificadas (FAKEs).
package fake

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"superapp/auth/internal/core/domain"
	"superapp/auth/internal/core/ports/repository"
)

// TokenRecord es un refresh token guardado (por hash).
type TokenRecord struct {
	SessionID string
	Expires   time.Time
	Consumed  bool
	Revoked   bool
}

type session struct {
	userID  string
	expires time.Time
	revoked bool
}

// Repository es un FAKE en memoria que imita las reglas del repositorio
// PostgreSQL: correo único, rotación de un solo uso del refresh token y
// revocación de la sesión completa cuando se reutiliza un token.
type Repository struct {
	repository.AuthorizationRepository // métodos no usados: nil

	mu          sync.Mutex
	byEmail     map[string]*domain.User
	UsersByID   map[string]*domain.User
	hashes      map[string]string // email -> hash de contraseña
	Tokens      map[string]*TokenRecord
	sessions    map[string]*session
	permissions map[string]bool

	// inyección de fallos
	ErrUserByEmail   error
	ErrCreateSession error
	ErrRotate        error

	// capturas
	CreatedEmail       string
	CreatedHash        string
	CreateUserCalls    int
	SetLastLoginCalls  int
	CreateSessionCalls int
	RotateCalls        int
	PermissionCalls    int
	LastPermission     repository.PermissionAllowedParams
}

// NewRepository crea un repositorio vacío.
func NewRepository() *Repository {
	return &Repository{
		byEmail:     map[string]*domain.User{},
		UsersByID:   map[string]*domain.User{},
		hashes:      map[string]string{},
		Tokens:      map[string]*TokenRecord{},
		sessions:    map[string]*session{},
		permissions: map[string]bool{},
	}
}

var userSeq atomic.Int64

// SeedUser agrega un usuario con la contraseña y el estado dados.
func (r *Repository) SeedUser(email, password, status string) *domain.User {
	u := &domain.User{ID: fmt.Sprintf("user-%d", userSeq.Add(1)), Email: email, FullName: "Usuario Prueba", Status: status}
	r.byEmail[email] = u
	r.UsersByID[u.ID] = u
	r.hashes[email] = "hash:" + password
	return u
}

func (r *Repository) CreateUser(_ context.Context, p repository.CreateUserParams) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.CreateUserCalls++
	if _, ok := r.byEmail[p.Email]; ok {
		return nil, domain.ErrEmailTaken
	}
	r.CreatedEmail, r.CreatedHash = p.Email, p.PasswordHash
	u := &domain.User{ID: p.ID, Email: p.Email, FullName: p.FullName, Status: "ACTIVE"}
	r.byEmail[p.Email] = u
	r.UsersByID[p.ID] = u
	r.hashes[p.Email] = p.PasswordHash
	return u, nil
}

func (r *Repository) UserByEmail(_ context.Context, email string) (*domain.User, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrUserByEmail != nil {
		return nil, "", r.ErrUserByEmail
	}
	u, ok := r.byEmail[email]
	if !ok {
		return nil, "", nil
	}
	return u, r.hashes[email], nil
}

func (r *Repository) UserByID(_ context.Context, id string) (*domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.UsersByID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return u, nil
}

func (r *Repository) UpdateUser(context.Context, repository.UpdateUserParams) error { return nil }

func (r *Repository) SetLastLogin(context.Context, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.SetLastLoginCalls++
	return nil
}

func (r *Repository) CreateSession(_ context.Context, p repository.CreateSessionParams) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.CreateSessionCalls++
	if r.ErrCreateSession != nil {
		return r.ErrCreateSession
	}
	r.sessions[p.SessionID] = &session{userID: p.UserID, expires: p.ExpiresAt}
	r.Tokens[p.RefreshHash] = &TokenRecord{SessionID: p.SessionID, Expires: p.ExpiresAt}
	return nil
}

func (r *Repository) revokeSessionLocked(sid string) {
	if s, ok := r.sessions[sid]; ok {
		s.revoked = true
	}
	for _, t := range r.Tokens {
		if t.SessionID == sid {
			t.Revoked = true
		}
	}
}

func (r *Repository) RotateRefresh(_ context.Context, p repository.RotateRefreshParams) (repository.RotateRefreshResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.RotateCalls++
	if r.ErrRotate != nil {
		return repository.RotateRefreshResult{}, r.ErrRotate
	}
	old, ok := r.Tokens[p.OldHash]
	if !ok {
		return repository.RotateRefreshResult{}, domain.ErrInvalidToken
	}
	sess := r.sessions[old.SessionID]
	user := r.UsersByID[sess.userID]
	if old.Consumed || old.Revoked || sess.revoked || !old.Expires.After(p.Now) || user.Status != "ACTIVE" {
		if old.Consumed || old.Revoked {
			// reutilización: se asume robo y se revoca toda la sesión
			r.revokeSessionLocked(old.SessionID)
		}
		return repository.RotateRefreshResult{}, domain.ErrInvalidToken
	}
	old.Consumed = true
	r.Tokens[p.NewHash] = &TokenRecord{SessionID: old.SessionID, Expires: p.ExpiresAt}
	sess.expires = p.ExpiresAt
	return repository.RotateRefreshResult{SessionID: old.SessionID, UserID: sess.userID}, nil
}

func (r *Repository) RevokeRefresh(_ context.Context, hash string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.Tokens[hash]; ok {
		r.revokeSessionLocked(t.SessionID)
	}
	return nil // un token desconocido no es error (igual que el UPDATE sin filas)
}

func (r *Repository) RevokeAllSessions(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for sid, s := range r.sessions {
		if s.userID == userID {
			r.revokeSessionLocked(sid)
		}
	}
	return nil
}

func (r *Repository) RevokeSession(context.Context, repository.RevokeSessionParams) error { return nil }

func (r *Repository) Sessions(context.Context, string) ([]domain.Session, error) { return nil, nil }

func permissionKey(user, code string, tenant *string) string {
	t := ""
	if tenant != nil {
		t = *tenant
	}
	return user + "|" + code + "|" + t
}

// Grant concede un permiso al usuario (opcionalmente en un conjunto).
func (r *Repository) Grant(user, code string, tenant *string) {
	r.permissions[permissionKey(user, code, tenant)] = true
}

func (r *Repository) PermissionAllowed(_ context.Context, p repository.PermissionAllowedParams) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.PermissionCalls++
	r.LastPermission = p
	return r.permissions[permissionKey(p.UserID, p.PermissionCode, p.TenantID)], nil
}

// ActiveSessions cuenta las sesiones no revocadas del usuario.
func (r *Repository) ActiveSessions(userID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.sessions {
		if s.userID == userID && !s.revoked {
			n++
		}
	}
	return n
}

// Passwords es un FAKE de hash/verificación que además cuenta las llamadas a Burn.
type Passwords struct{ Burned int }

func (p *Passwords) Hash(password string) (string, error) { return "hash:" + password, nil }

func (p *Passwords) Verify(encoded, password string) error {
	if encoded == "hash:"+password {
		return nil
	}
	return errors.New("password mismatch")
}

func (p *Passwords) Burn(string) { p.Burned++ }
