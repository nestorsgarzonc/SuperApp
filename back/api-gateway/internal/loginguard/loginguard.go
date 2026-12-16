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

// Store keeps, per account key, the attempts of the current lockout window.
//
// An attempt is reserved atomically BEFORE the password is checked, so
// concurrent requests cannot all pass the check and exceed the limit (a
// check-then-count design lets a burst of N parallel guesses through).
type Store interface {
	// Reserve counts one attempt and returns the new count and how long until
	// the window ends; the window starts at the first attempt.
	Reserve(ctx context.Context, key string, window time.Duration) (int, time.Duration, error)
	// Release gives back a reserved attempt whose password was not evaluated
	// (blocked, or auth failed for another reason).
	Release(ctx context.Context, key string) error
	// Reset forgets the attempts of key (after a successful login).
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

func (s *Redis) Reserve(ctx context.Context, key string, window time.Duration) (int, time.Duration, error) {
	pipe := s.client.TxPipeline()
	incr := pipe.Incr(ctx, "loginfail:"+key)
	pipe.ExpireNX(ctx, "loginfail:"+key, window)
	ttl := pipe.PTTL(ctx, "loginfail:"+key)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, 0, err
	}
	return int(incr.Val()), max(ttl.Val(), 0), nil
}

// release decrements only a counter that still exists and is positive, so an
// expired window is never brought back with a negative value.
var release = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "0")
if n > 0 then return redis.call("DECR", KEYS[1]) end
return 0`)

func (s *Redis) Release(ctx context.Context, key string) error {
	return release.Run(ctx, s.client, []string{"loginfail:" + key}).Err()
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

func (s *Memory) Reserve(_ context.Context, key string, window time.Duration) (int, time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	e, ok := s.entries[key]
	if !ok || !now.Before(e.expires) {
		e = entry{expires: now.Add(window)}
	}
	e.n++
	s.entries[key] = e
	return e.n, e.expires.Sub(now), nil
}

func (s *Memory) Release(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[key]; ok && e.n > 0 && s.now().Before(e.expires) {
		e.n--
		s.entries[key] = e
	}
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
