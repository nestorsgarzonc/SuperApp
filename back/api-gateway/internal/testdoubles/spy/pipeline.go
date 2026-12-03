package spy

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"superapp/api-gateway/internal/authn"
)

// Verifier acepta solo ValidToken, devuelve Identity y registra cada token verificado.
type Verifier struct {
	mu         sync.Mutex
	ValidToken string
	Identity   authn.Identity
	Tokens     []string
}

func (s *Verifier) Verify(_ context.Context, raw string) (authn.Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Tokens = append(s.Tokens, raw)
	if raw != s.ValidToken {
		return authn.Identity{}, authn.ErrInvalidToken
	}
	return s.Identity, nil
}

// Roles responde un rol fijo y registra cada consulta como "user|complex".
type Roles struct {
	mu       sync.Mutex
	Lookups  []string
	RoleName string
	Member   bool
	Err      error
}

func (s *Roles) Role(_ context.Context, userID, complexID string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Lookups = append(s.Lookups, userID+"|"+complexID)
	return s.RoleName, s.Member, s.Err
}

// Revocations responde IsRevoked / Err y registra los sid consultados.
type Revocations struct {
	mu        sync.Mutex
	Sessions  []string
	IsRevoked bool
	Err       error
}

func (s *Revocations) Revoked(_ context.Context, sid string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Sessions = append(s.Sessions, sid)
	return s.IsRevoked, s.Err
}

// Limiter permite o niega cada golpe y registra clave y límite.
type Limiter struct {
	mu     sync.Mutex
	Keys   []string
	Limits []int
	Deny   bool
	Retry  time.Duration
	Err    error
}

func (s *Limiter) Allow(_ context.Context, key string, limit int, _ time.Duration) (bool, time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Keys = append(s.Keys, key)
	s.Limits = append(s.Limits, limit)
	if s.Err != nil {
		return true, 0, s.Err
	}
	return !s.Deny, s.Retry, nil
}

// Log es un slog.Handler que guarda cada registro.
type Log struct {
	mu      sync.Mutex
	records []map[string]any
}

func (l *Log) Enabled(context.Context, slog.Level) bool { return true }
func (l *Log) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *Log) WithGroup(string) slog.Handler            { return l }

func (l *Log) Handle(_ context.Context, r slog.Record) error {
	m := map[string]any{"msg": r.Message, "level": r.Level.String()}
	r.Attrs(func(a slog.Attr) bool { m[a.Key] = a.Value.Any(); return true })
	l.mu.Lock()
	l.records = append(l.records, m)
	l.mu.Unlock()
	return nil
}

// Find devuelve los registros con el mensaje dado.
func (l *Log) Find(msg string) []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, r := range l.records {
		if r["msg"] == msg {
			out = append(out, r)
		}
	}
	return out
}
