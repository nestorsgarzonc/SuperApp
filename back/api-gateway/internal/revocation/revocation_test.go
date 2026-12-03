package revocation

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRevoked_RV01(t *testing.T) {
	testCases := []struct {
		name            string
		sid             string
		expectedRevoked bool
	}{
		{
			name:            "should return true when auth revoked the session",
			sid:             "gone",
			expectedRevoked: true,
		},
		{
			name:            "should return false when the session was never revoked",
			sid:             "live",
			expectedRevoked: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r, mr := newChecker(t)
			require.NoError(t, mr.Set(KeyPrefix+"gone", "1"))

			got, err := r.Revoked(context.Background(), tc.sid)

			require.NoError(t, err)
			assert.Equal(t, tc.expectedRevoked, got)
		})
	}
}

func TestRevoked_RV02(t *testing.T) {
	testCases := []struct {
		name        string
		storedKey   string
		sid         string
		expectedKey string
	}{
		{
			name:        "should not count the session as revoked when the key has no prefix",
			storedKey:   "gone",
			sid:         "gone",
			expectedKey: "auth:revoked:sid:",
		},
		{
			name:        "should not count the session as revoked when the key has an incomplete prefix",
			storedKey:   "auth:revoked:gone",
			sid:         "gone",
			expectedKey: "auth:revoked:sid:",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r, mr := newChecker(t)
			require.NoError(t, mr.Set(tc.storedKey, "1"))

			got, err := r.Revoked(context.Background(), tc.sid)

			require.NoError(t, err)
			assert.False(t, got)
			assert.Equal(t, tc.expectedKey, KeyPrefix, "prefix must match the auth service")
		})
	}
}

func TestRevoked_RV03(t *testing.T) {
	testCases := []struct {
		name string
		ttl  time.Duration

		expectedBefore bool
		expectedAfter  bool
	}{
		{
			name:           "should return true before the ttl and false after it when the revocation expires",
			ttl:            15 * time.Minute,
			expectedBefore: true,
			expectedAfter:  false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r, mr := newChecker(t)
			require.NoError(t, mr.Set(KeyPrefix+"s1", "1"))
			mr.SetTTL(KeyPrefix+"s1", tc.ttl)

			before, _ := r.Revoked(context.Background(), "s1")
			mr.FastForward(tc.ttl)
			after, _ := r.Revoked(context.Background(), "s1")

			assert.Equal(t, tc.expectedBefore, before)
			assert.Equal(t, tc.expectedAfter, after)
		})
	}
}

func TestRevoked_RV04(t *testing.T) {
	testCases := []struct {
		name string

		expectedRevoked bool
		expectedErr     bool
	}{
		{
			name:            "should return the error and false when redis is down",
			expectedRevoked: false,
			expectedErr:     true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r, mr := newChecker(t)
			mr.Close()

			got, err := r.Revoked(context.Background(), "s1")

			assert.Equal(t, tc.expectedErr, err != nil)
			assert.Equal(t, tc.expectedRevoked, got)
		})
	}
}

func newChecker(t *testing.T) (*Redis, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewRedis(client), mr
}
