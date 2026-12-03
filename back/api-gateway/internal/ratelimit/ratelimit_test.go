package ratelimit

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/testdoubles/stub"
)

// windowStart is the beginning of a one-minute window.
var windowStart = time.Unix(1_800_000_000, 0).Truncate(time.Minute)

func TestAllow_RL01(t *testing.T) {
	testCases := []struct {
		name            string
		limit           int
		requests        int
		expectedAllowed int
	}{
		{
			name:            "should allow the first three requests and deny the fourth when the limit is 3",
			limit:           3,
			requests:        4,
			expectedAllowed: 3,
		},
	}

	for _, tc := range testCases {
		forEachBackend(t, tc.name, func(t *testing.T, l Limiter, _ *stub.Clock) {
			allowed := 0
			for i := 1; i <= tc.requests; i++ {
				ok, retry := hit(t, l, "user:a", tc.limit)
				if ok {
					allowed++
					assert.Zero(t, retry, "request %d must have no retryAfter", i)
				}
			}

			assert.Equal(t, tc.expectedAllowed, allowed)
		})
	}
}

func TestAllow_RL02(t *testing.T) {
	testCases := []struct {
		name            string
		expectedAnswers []bool
	}{
		{
			name:            "should allow the first request and deny the second when the limit is 1",
			expectedAnswers: []bool{true, false},
		},
	}

	for _, tc := range testCases {
		forEachBackend(t, tc.name, func(t *testing.T, l Limiter, _ *stub.Clock) {
			for i, expected := range tc.expectedAnswers {
				ok, _ := hit(t, l, "ip:1.2.3.4", 1)

				assert.Equal(t, expected, ok, "request %d", i+1)
			}
		})
	}
}

func TestAllow_RL03(t *testing.T) {
	testCases := []struct {
		name          string
		exhaustedKey  string
		otherKey      string
		expectedOther bool
	}{
		{
			name:          "should not affect another key when one key is exhausted",
			exhaustedKey:  "user:a",
			otherKey:      "user:b",
			expectedOther: true,
		},
	}

	for _, tc := range testCases {
		forEachBackend(t, tc.name, func(t *testing.T, l Limiter, _ *stub.Clock) {
			hit(t, l, tc.exhaustedKey, 1)
			exhausted, _ := hit(t, l, tc.exhaustedKey, 1)

			other, _ := hit(t, l, tc.otherKey, 1)

			assert.False(t, exhausted)
			assert.Equal(t, tc.expectedOther, other)
		})
	}
}

func TestAllow_RL04(t *testing.T) {
	testCases := []struct {
		name            string
		at              time.Duration
		expectedAllowed bool
	}{
		{
			name:            "should still deny when the clock is at the last nanosecond of the window",
			at:              time.Minute - time.Nanosecond,
			expectedAllowed: false,
		},
		{
			name:            "should allow again when the clock is at the first instant of the next window",
			at:              time.Minute,
			expectedAllowed: true,
		},
	}

	for _, tc := range testCases {
		forEachBackend(t, tc.name, func(t *testing.T, l Limiter, clock *stub.Clock) {
			hit(t, l, "k", 1)
			clock.Set(windowStart.Add(tc.at))

			ok, _ := hit(t, l, "k", 1)

			assert.Equal(t, tc.expectedAllowed, ok)
		})
	}
}

func TestAllow_RL05(t *testing.T) {
	testCases := []struct {
		name          string
		at            time.Duration
		expectedRetry time.Duration
	}{
		{
			name:          "should return 60s when the request is at the start of the window",
			at:            0,
			expectedRetry: time.Minute,
		},
		{
			name:          "should return 40s when the request is in the middle of the window",
			at:            20 * time.Second,
			expectedRetry: 40 * time.Second,
		},
		{
			name:          "should return 1ns when the request is at the end of the window",
			at:            time.Minute - time.Nanosecond,
			expectedRetry: time.Nanosecond,
		},
	}

	for _, tc := range testCases {
		forEachBackend(t, tc.name, func(t *testing.T, l Limiter, clock *stub.Clock) {
			clock.Set(windowStart.Add(tc.at))

			ok, retry := hit(t, l, "k", 0)

			assert.False(t, ok)
			assert.Equal(t, tc.expectedRetry, retry)
		})
	}
}

func TestWindowOf_RL06(t *testing.T) {
	testCases := []struct {
		name           string
		before         time.Time
		after          time.Time
		expectedBefore time.Duration
		expectedAfter  time.Duration
	}{
		{
			name:           "should place the last nanosecond in the previous window and open a new one at the boundary",
			before:         windowStart.Add(-time.Nanosecond),
			after:          windowStart,
			expectedBefore: time.Nanosecond,
			expectedAfter:  time.Minute,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s1, r1 := windowOf(tc.before, time.Minute)
			s2, r2 := windowOf(tc.after, time.Minute)

			assert.Equal(t, s1+1, s2)
			assert.Equal(t, tc.expectedBefore, r1)
			assert.Equal(t, tc.expectedAfter, r2)
		})
	}
}

func TestRedisAllow_RL07(t *testing.T) {
	testCases := []struct {
		name                string
		limit               int
		elapsed             time.Duration
		expectedCounter     string
		expectedTTL         time.Duration
		expectedTTLAfterHit time.Duration
	}{
		{
			name:                "should store the counter with a ttl of window plus 1s and not extend it when a second hit arrives",
			limit:               5,
			elapsed:             10 * time.Second,
			expectedCounter:     "1",
			expectedTTL:         time.Minute + time.Second,
			expectedTTLAfterHit: 51 * time.Second,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			clock := stub.NewClock(windowStart)
			l, mr := newRedis(t, clock)
			hit(t, l, "user:a", tc.limit)
			start, _ := windowOf(windowStart, time.Minute)
			key := fmt.Sprintf("ratelimit:user:a:%d", start)

			counter, err := mr.Get(key)
			ttl := mr.TTL(key)
			mr.FastForward(tc.elapsed)
			hit(t, l, "user:a", tc.limit)

			require.NoError(t, err)
			assert.Equal(t, tc.expectedCounter, counter)
			assert.Equal(t, tc.expectedTTL, ttl)
			assert.Equal(t, tc.expectedTTLAfterHit, mr.TTL(key))
		})
	}
}

func TestRedisAllow_RL08(t *testing.T) {
	testCases := []struct {
		name string

		expectedAllowed bool
		expectedRetry   time.Duration
		expectedErr     bool
	}{
		{
			name:            "should allow the request and return the error when redis is down",
			expectedAllowed: true,
			expectedRetry:   0,
			expectedErr:     true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			l, mr := newRedis(t, stub.NewClock(windowStart))
			mr.Close()

			ok, retry, err := l.Allow(context.Background(), "k", 1, time.Minute)

			assert.Equal(t, tc.expectedAllowed, ok)
			assert.Equal(t, tc.expectedRetry, retry)
			assert.Equal(t, tc.expectedErr, err != nil)
		})
	}
}

func TestMemoryAllow_RL09(t *testing.T) {
	current, _ := windowOf(windowStart, time.Minute)
	testCases := []struct {
		name             string
		oldCounters      int
		withLiveCounter  bool
		expectedCounters int
	}{
		{
			name:             "should drop the counters of other windows when there are more than 100000 keys",
			oldCounters:      100_001,
			withLiveCounter:  true,
			expectedCounters: 2,
		},
		{
			name:             "should keep every counter when there are exactly 100000 keys",
			oldCounters:      100_000,
			expectedCounters: 100_001,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMemory(stub.NewClock(windowStart))
			for i := 0; i < tc.oldCounters; i++ {
				m.counters[fmt.Sprintf("old%d", i)] = counter{window: current - 1, hits: 1}
			}
			if tc.withLiveCounter {
				m.counters["live"] = counter{window: current, hits: 1}
			}

			hit(t, m, "new", 10)

			assert.Len(t, m.counters, tc.expectedCounters)
		})
	}
}

func TestMemoryAllow_RL10(t *testing.T) {
	testCases := []struct {
		name            string
		goroutines      int
		limit           int
		expectedAllowed int
	}{
		{
			name:            "should allow exactly 50 requests when 200 goroutines share a key with limit 50",
			goroutines:      200,
			limit:           50,
			expectedAllowed: 50,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMemory(stub.NewClock(windowStart))
			var wg sync.WaitGroup
			var mu sync.Mutex
			allowed := 0

			for i := 0; i < tc.goroutines; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if ok, _, _ := m.Allow(context.Background(), "k", tc.limit, time.Minute); ok {
						mu.Lock()
						allowed++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()

			assert.Equal(t, tc.expectedAllowed, allowed)
		})
	}
}

func newMemory(clock *stub.Clock) *Memory {
	m := NewMemory()
	m.now = clock.Now
	return m
}

func newRedis(t *testing.T, clock *stub.Clock) (*Redis, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	l := NewRedis(client)
	l.now = clock.Now
	return l, mr
}

// forEachBackend runs the same check against the in-memory and the Redis limiter.
func forEachBackend(t *testing.T, name string, fn func(t *testing.T, l Limiter, clock *stub.Clock)) {
	t.Helper()
	t.Run(name+" (memory)", func(t *testing.T) {
		clock := stub.NewClock(windowStart)
		fn(t, newMemory(clock), clock)
	})
	t.Run(name+" (redis)", func(t *testing.T) {
		clock := stub.NewClock(windowStart)
		l, _ := newRedis(t, clock)
		fn(t, l, clock)
	})
}

func hit(t *testing.T, l Limiter, key string, limit int) (bool, time.Duration) {
	t.Helper()
	ok, retry, err := l.Allow(context.Background(), key, limit, time.Minute)
	require.NoError(t, err)
	return ok, retry
}
