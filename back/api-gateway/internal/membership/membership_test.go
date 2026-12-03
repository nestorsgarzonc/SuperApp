package membership

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/testdoubles/stub"
)

const (
	user       = "10000000-0000-0000-0000-000000000001"
	complexA   = "00000000-0000-0000-0000-00000000000a"
	secret     = "internal-secret"
	okResident = `{"success":true,"data":{"role":"RESIDENT"}}`
)

func TestRole_MB01(t *testing.T) {
	testCases := []struct {
		name         string
		expectedRole string
		expectedPath string
	}{
		{
			name:         "should return the role and call the internal endpoint with the secret when the service answers 200",
			expectedRole: "RESIDENT",
			expectedPath: "/internal/users/" + user + "/complexes/" + complexA + "/role",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			r, _ := newResolver(t, f, time.Minute)

			role, member, err := r.Role(context.Background(), user, complexA)

			require.NoError(t, err)
			assert.True(t, member)
			assert.Equal(t, tc.expectedRole, role)
			req := f.LastRequest()
			assert.Equal(t, http.MethodGet, req.Method)
			assert.Equal(t, tc.expectedPath, req.URL.Path)
			assert.Equal(t, secret, req.Header.Get("X-Internal-Secret"))
		})
	}
}

func TestRole_MB02(t *testing.T) {
	testCases := []struct {
		name         string
		role         string
		expectedRole string
	}{
		{
			name:         "should return ADMIN when the role is lowercase with spaces",
			role:         " admin ",
			expectedRole: "ADMIN",
		},
		{
			name:         "should return GUARD when the role is capitalized",
			role:         "Guard",
			expectedRole: "GUARD",
		},
		{
			name:         "should return RESIDENT when the role is already normalized",
			role:         "RESIDENT",
			expectedRole: "RESIDENT",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, fmt.Sprintf(`{"data":{"role":%q}}`, tc.role))
			r, _ := newResolver(t, f, time.Minute)

			role, _, err := r.Role(context.Background(), user, complexA)

			require.NoError(t, err)
			assert.Equal(t, tc.expectedRole, role)
		})
	}
}

func TestRole_MB03(t *testing.T) {
	testCases := []struct {
		name   string
		status int
		body   string

		expectedRole   string
		expectedMember bool
		expectedErr    error
	}{
		{
			name:           "should fail closed when the role is empty",
			status:         200,
			body:           `{"data":{"role":""}}`,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the role is only spaces",
			status:         200,
			body:           `{"data":{"role":"   "}}`,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the body has no data",
			status:         200,
			body:           `{}`,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the json is invalid",
			status:         200,
			body:           `{"data":`,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the service answers 401 for a wrong secret",
			status:         401,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the service answers 403",
			status:         403,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the service answers 500",
			status:         500,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
		{
			name:           "should fail closed when the service answers 503",
			status:         503,
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    ErrUnavailable,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, tc.status, tc.body)
			r, _ := newResolver(t, f, time.Minute)

			role, member, err := r.Role(context.Background(), user, complexA)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedMember, member)
			assert.Equal(t, tc.expectedRole, role)
		})
	}
}

func TestRole_MB04(t *testing.T) {
	testCases := []struct {
		name string

		expectedRole   string
		expectedMember bool
		expectedErr    error
	}{
		{
			name:           "should return member false without error when the service answers 404",
			expectedRole:   "",
			expectedMember: false,
			expectedErr:    nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 404, `{"success":false}`)
			r, _ := newResolver(t, f, time.Minute)

			role, member, err := r.Role(context.Background(), user, complexA)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedMember, member)
			assert.Equal(t, tc.expectedRole, role)
		})
	}
}

func TestRole_MB05(t *testing.T) {
	testCases := []struct {
		name string

		expectedErr error
	}{
		{
			name:        "should return ErrUnavailable when the service is unreachable",
			expectedErr: ErrUnavailable,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			r, _ := newResolver(t, f, time.Minute)
			f.Close()

			_, _, err := r.Role(context.Background(), user, complexA)

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

func TestRole_MB06(t *testing.T) {
	testCases := []struct {
		name          string
		elapsed       time.Duration
		expectedRole  string
		expectedCalls int64
	}{
		{
			name:          "should serve the cached role when the ttl has not expired by one nanosecond",
			elapsed:       time.Minute - time.Nanosecond,
			expectedRole:  "RESIDENT",
			expectedCalls: 1,
		},
		{
			name:          "should query again and see the new role when the ttl expires",
			elapsed:       time.Minute,
			expectedRole:  "ADMIN",
			expectedCalls: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			r, clock := newResolver(t, f, time.Minute)
			_, _, _ = r.Role(context.Background(), user, complexA)
			f.Answer(200, `{"data":{"role":"ADMIN"}}`)
			clock.Add(tc.elapsed)

			role, _, _ := r.Role(context.Background(), user, complexA)

			assert.Equal(t, tc.expectedRole, role)
			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestRole_MB07(t *testing.T) {
	testCases := []struct {
		name        string
		ttl         time.Duration
		negativeTTL time.Duration

		expectedMemberBefore bool
		expectedCallsBefore  int64
		expectedMemberAfter  bool
		expectedCallsAfter   int64
	}{
		{
			name:                 "should remember a non member for 10s when the ttl is 60s",
			ttl:                  time.Minute,
			negativeTTL:          10 * time.Second,
			expectedMemberBefore: false,
			expectedCallsBefore:  1,
			expectedMemberAfter:  true,
			expectedCallsAfter:   2,
		},
		{
			name:                 "should remember a non member for at least 1s when the ttl is 3s",
			ttl:                  3 * time.Second,
			negativeTTL:          time.Second,
			expectedMemberBefore: false,
			expectedCallsBefore:  1,
			expectedMemberAfter:  true,
			expectedCallsAfter:   2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 404, ``)
			r, clock := newResolver(t, f, tc.ttl)
			_, _, _ = r.Role(context.Background(), user, complexA)
			f.Answer(200, okResident)

			clock.Add(tc.negativeTTL - time.Nanosecond)
			_, memberBefore, _ := r.Role(context.Background(), user, complexA)
			callsBefore := f.Calls.Load()
			clock.Add(time.Nanosecond)
			_, memberAfter, _ := r.Role(context.Background(), user, complexA)

			assert.Equal(t, tc.expectedMemberBefore, memberBefore)
			assert.Equal(t, tc.expectedCallsBefore, callsBefore)
			assert.Equal(t, tc.expectedMemberAfter, memberAfter)
			assert.Equal(t, tc.expectedCallsAfter, f.Calls.Load())
		})
	}
}

func TestRole_MB08(t *testing.T) {
	testCases := []struct {
		name          string
		expectedRole  string
		expectedCalls int64
	}{
		{
			name:          "should query again and return the role when the first answer was an error",
			expectedRole:  "RESIDENT",
			expectedCalls: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 500, ``)
			r, _ := newResolver(t, f, time.Minute)
			_, _, firstErr := r.Role(context.Background(), user, complexA)
			f.Answer(200, okResident)

			role, _, err := r.Role(context.Background(), user, complexA)

			assert.Error(t, firstErr)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedRole, role)
			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestRole_MB09(t *testing.T) {
	testCases := []struct {
		name          string
		expectedCalls int64
	}{
		{
			name:          "should query each user and complex pair separately when they differ",
			expectedCalls: 3,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			r, _ := newResolver(t, f, time.Minute)
			ctx := context.Background()

			_, _, _ = r.Role(ctx, user, complexA)
			_, _, _ = r.Role(ctx, user, "00000000-0000-0000-0000-00000000000b")
			_, _, _ = r.Role(ctx, "10000000-0000-0000-0000-000000000002", complexA)
			_, _, _ = r.Role(ctx, user, complexA)

			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestRole_MB10(t *testing.T) {
	testCases := []struct {
		name          string
		callers       int
		expectedRole  string
		expectedCalls int64
	}{
		{
			name:          "should share a single call when 20 goroutines ask for the same pair at once",
			callers:       20,
			expectedRole:  "RESIDENT",
			expectedCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			f.Gate = make(chan struct{})
			r, _ := newResolver(t, f, time.Minute)
			var wg sync.WaitGroup
			roles := make(chan string, tc.callers)
			for i := 0; i < tc.callers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					role, _, _ := r.Role(context.Background(), user, complexA)
					roles <- role
				}()
			}
			waitFor(t, func() bool { return f.Calls.Load() == 1 })
			time.Sleep(20 * time.Millisecond) // deja que el resto se encole en la misma llamada

			close(f.Gate)
			wg.Wait()
			close(roles)

			for role := range roles {
				assert.Equal(t, tc.expectedRole, role)
			}
			assert.Equal(t, tc.expectedCalls, f.Calls.Load())
		})
	}
}

func TestRole_MB11(t *testing.T) {
	testCases := []struct {
		name          string
		expectedRole  string
		expectedCalls int64
	}{
		{
			name:          "should not drag the other callers when one caller cancels its context",
			expectedRole:  "RESIDENT",
			expectedCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			f.Gate = make(chan struct{})
			r, _ := newResolver(t, f, time.Minute)
			ctx1, cancel := context.WithCancel(context.Background())
			first := make(chan error, 1)
			go func() { _, _, err := r.Role(ctx1, user, complexA); first <- err }()
			waitFor(t, func() bool { return f.Calls.Load() == 1 })
			second := make(chan string, 1)
			go func() { role, _, _ := r.Role(context.Background(), user, complexA); second <- role }()
			time.Sleep(20 * time.Millisecond)

			cancel()
			firstErr := <-first
			close(f.Gate)
			secondRole := <-second
			cachedRole, _, _ := r.Role(context.Background(), user, complexA)

			assert.ErrorIs(t, firstErr, context.Canceled)
			assert.Equal(t, tc.expectedRole, secondRole)
			assert.Equal(t, tc.expectedRole, cachedRole)
			assert.Equal(t, tc.expectedCalls, f.Calls.Load(), "the answer must stay cached")
		})
	}
}

func TestRole_MB12(t *testing.T) {
	testCases := []struct {
		name    string
		expired bool

		expectedEntries   int
		expectedStoredKey string
	}{
		{
			name:              "should keep only the new entry when the full cache holds expired entries",
			expired:           true,
			expectedEntries:   1,
			expectedStoredKey: user + "|" + complexA,
		},
		{
			name:              "should restart with only the new entry when the full cache holds live entries",
			expired:           false,
			expectedEntries:   1,
			expectedStoredKey: user + "|" + complexA,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := stub.NewRoleServer(t, 200, okResident)
			r, clock := newResolver(t, f, time.Minute)
			expires := clock.Now().Add(time.Hour)
			if tc.expired {
				expires = clock.Now()
			}
			for i := 0; i < maxEntries; i++ {
				r.entries[fmt.Sprintf("u%d|c", i)] = entry{member: true, role: "X", expires: expires}
			}

			_, _, _ = r.Role(context.Background(), user, complexA)

			assert.Len(t, r.entries, tc.expectedEntries)
			assert.Contains(t, r.entries, tc.expectedStoredKey)
		})
	}
}

func TestNewResolver_MB13(t *testing.T) {
	testCases := []struct {
		name                string
		ttl                 time.Duration
		expectedNegativeTTL time.Duration
	}{
		{
			name:                "should use a default http client and a 10s negative ttl when the client is nil and the ttl is 60s",
			ttl:                 time.Minute,
			expectedNegativeTTL: 10 * time.Second,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := url.Parse("http://ca:8080")

			r := NewResolver(base, secret, tc.ttl, nil)

			require.NotNil(t, r.client)
			assert.Equal(t, lookupTimeout, r.client.Timeout)
			assert.Equal(t, tc.expectedNegativeTTL, r.negTTL)
		})
	}
}

func TestRole_MB14(t *testing.T) {
	testCases := []struct {
		name string
		host string

		expectedRole    string
		expectedMember  bool
		expectedErr     bool
		expectedEntries int
	}{
		{
			name:            "should return an error without caching anything when the base url host is invalid",
			host:            "bad host",
			expectedRole:    "",
			expectedMember:  false,
			expectedErr:     true,
			expectedEntries: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewResolver(&url.URL{Scheme: "http", Host: tc.host}, secret, time.Minute, nil)

			role, member, err := r.Role(context.Background(), user, complexA)

			assert.Equal(t, tc.expectedErr, err != nil)
			assert.Equal(t, tc.expectedMember, member)
			assert.Equal(t, tc.expectedRole, role)
			assert.Len(t, r.entries, tc.expectedEntries)
		})
	}
}

func newResolver(t *testing.T, f *stub.RoleServer, ttl time.Duration) (*Resolver, *stub.Clock) {
	t.Helper()
	base, _ := url.Parse(f.URL)
	r := NewResolver(base, secret, ttl, nil)
	clock := stub.NewClock(time.Unix(1_800_000_000, 0))
	r.now = clock.Now
	return r, clock
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			require.FailNow(t, "condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}
