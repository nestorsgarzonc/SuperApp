// Package loginguard counts failed logins per account so the gateway can lock
// an account after too many failures (táctica "reaccionar a ataques: bloquear",
// OWASP ASVS V2.2.1). With Redis the count is shared by every gateway replica.
package loginguard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Store keeps, per account key, the failures of the current lockout window.
type Store interface {
	// Failures returns the failures counted for key and how long until they expire.
	Failures(ctx context.Context, key string) (int, time.Duration, error)
	// Fail counts one failure; the window starts at the first failure.
	Fail(ctx context.Context, key string, window time.Duration) error
	// Reset forgets the failures of key (after a successful login).
	Reset(ctx context.Context, key string) error
}

// Key identifies an account without keeping the e-mail in clear text.
func Key(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:16])
}

// Redis keeps counters under loginfail:<key>.
type Redis struct{ client *redis.Client }

func NewRedis(client *redis.Client) *Redis { return &Redis{client: client} }

func (s *Redis) Failures(ctx context.Context, key string) (int, time.Duration, error) {
	pipe := s.client.Pipeline()
	get := pipe.Get(ctx, "loginfail:"+key)
	ttl := pipe.PTTL(ctx, "loginfail:"+key)
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return 0, 0, err
	}
	n, err := get.Int()
	if err == redis.Nil {
		return 0, 0, nil
	}
	return n, max(ttl.Val(), 0), err
}

func (s *Redis) Fail(ctx context.Context, key string, window time.Duration) error {
	pipe := s.client.TxPipeline()
	pipe.Incr(ctx, "loginfail:"+key)
	pipe.ExpireNX(ctx, "loginfail:"+key, window)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *Redis) Reset(ctx context.Context, key string) error {
	return s.client.Del(ctx, "loginfail:"+key).Err()
}

// Memory is a per-process store (single instance, local development, tests).
type Memory struct {
	mu      sync.Mutex
	entries map[string]entry
	now     func() time.Time
}

type entry struct {
	n       int
	expires time.Time
}

func NewMemory() *Memory { return &Memory{entries: map[string]entry{}, now: time.Now} }

func (s *Memory) Failures(_ context.Context, key string) (int, time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok || !s.now().Before(e.expires) {
		return 0, 0, nil
	}
	return e.n, e.expires.Sub(s.now()), nil
}

func (s *Memory) Fail(_ context.Context, key string, window time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	e, ok := s.entries[key]
	if !ok || !now.Before(e.expires) {
		e = entry{expires: now.Add(window)}
	}
	e.n++
	s.entries[key] = e
	return nil
}

func (s *Memory) Reset(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, key)
	return nil
}

// SetNowForTest replaces the clock of a Memory store (tests only).
func SetNowForTest(s *Memory, now func() time.Time) { s.now = now }
