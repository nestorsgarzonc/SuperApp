package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/config"
	"superapp/api-gateway/internal/loginguard"
	"superapp/api-gateway/internal/testutil"
)

// fakeAuth answers 200 only for the password "correcta" and counts logins.
func fakeAuth(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct{ Password string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password == "correcta" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func login(email, password string) string {
	b, _ := json.Marshal(map[string]string{"email": email, "password": password})
	return string(b)
}

// T1 · bloqueo por cuenta (OWASP ASVS V2.2.1).
func TestLoginGuard_LocksAccountAfterMaxFailures_T1(t *testing.T) {
	testCases := []struct {
		name            string
		failures        int
		then            string
		expectedStatus  int
		expectedCalls   int
		otherAccountGet int
	}{
		{name: "should still evaluate the password before reaching the limit", failures: 2, then: "mala", expectedStatus: 401, expectedCalls: 3, otherAccountGet: 401},
		{name: "should answer 429 without asking auth once the limit is reached", failures: 3, then: "mala", expectedStatus: 429, expectedCalls: 3, otherAccountGet: 401},
		{name: "should block even the right password while the account is locked", failures: 3, then: "correcta", expectedStatus: 429, expectedCalls: 3, otherAccountGet: 401},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			auth, calls := fakeAuth(t)
			p := newPipe(t, func(c *config.Config) {
				c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
				c.LoginMaxFailures = 3
				c.LoginLockout = 15 * time.Minute
				c.MaxBodyBytes = 1 << 10
			})
			for i := 0; i < tc.failures; i++ {
				p.do("POST", "/api/v1/auth/login", nil, login("Pedro@Demo.test ", "mala"))
			}

			resp := p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", tc.then))

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedCalls, *calls)
			if tc.expectedStatus == 429 {
				assert.NotEmpty(t, resp.Header.Get("Retry-After"))
			}
			other := p.do("POST", "/api/v1/auth/login", nil, login("sofia@demo.test", "mala"))
			assert.Equal(t, tc.otherAccountGet, other.StatusCode, "another account is not affected")
		})
	}
}

func TestLoginGuard_SuccessClearsFailures_T1(t *testing.T) {
	auth, _ := fakeAuth(t)
	p := newPipe(t, func(c *config.Config) {
		c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
		c.LoginMaxFailures = 3
		c.LoginLockout = 15 * time.Minute
		c.MaxBodyBytes = 1 << 10
	})
	p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "mala"))
	p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "mala"))
	require.Equal(t, 200, p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "correcta")).StatusCode)

	p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "mala"))
	p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "mala"))
	assert.Equal(t, 401, p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "mala")).StatusCode)
}

func TestLoginGuard_MemoryWindowExpires_T1(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	s := loginguard.NewMemory()
	setNow(s, func() time.Time { return now })
	key := loginguard.Key("Pedro@demo.test")
	require.Equal(t, key, loginguard.Key(" pedro@DEMO.test"))
	for i := 0; i < 2; i++ {
		_, _, err := s.Reserve(t.Context(), key, 15*time.Minute)
		require.NoError(t, err)
	}
	n, ttl, _ := s.Reserve(t.Context(), key, 15*time.Minute)
	assert.Equal(t, 3, n)
	assert.Equal(t, 15*time.Minute, ttl)
	require.NoError(t, s.Release(t.Context(), key))

	now = now.Add(15 * time.Minute)
	n, _, _ = s.Reserve(t.Context(), key, 15*time.Minute)
	assert.Equal(t, 1, n, "a new window starts after the old one expires")
}

// T1 · X-Forwarded-For solo cuenta si lo envía un proxy de confianza.
func TestProxyTrust_T1(t *testing.T) {
	testCases := []struct {
		name     string
		entries  []string
		remote   string
		resolved []string
		expected bool
	}{
		{name: "should trust any peer when no proxy is configured (legacy)", remote: "203.0.113.9:5000", expected: true},
		{name: "should trust a peer inside a configured CIDR", entries: []string{"172.18.0.0/16"}, remote: "172.18.0.7:5000", expected: true},
		{name: "should not trust a peer outside the configured proxies", entries: []string{"172.18.0.7"}, remote: "192.168.65.1:5000", expected: false},
		{name: "should trust a peer whose address the proxy host name resolves to", entries: []string{"front"}, remote: "172.18.0.9:5000", resolved: []string{"172.18.0.9"}, expected: true},
		{name: "should not trust a peer when the host name resolves elsewhere", entries: []string{"front"}, remote: "172.18.0.10:5000", resolved: []string{"172.18.0.9"}, expected: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newProxyTrust(tc.entries)
			p.lookup = func(string) ([]net.IP, error) {
				var ips []net.IP
				for _, s := range tc.resolved {
					ips = append(ips, net.ParseIP(s))
				}
				return ips, nil
			}
			assert.Equal(t, tc.expected, p.trusted(tc.remote))
		})
	}
}

func TestServeHTTP_SpoofedForwardedForFromUntrustedPeer_T1(t *testing.T) {
	p := newPipe(t, func(c *config.Config) {
		c.TrustForwardedFor = true
		c.TrustedProxies = []string{"10.255.255.1"} // the test client is 127.0.0.1
	})

	p.do("POST", "/api/v1/auth/login", map[string]string{"X-Forwarded-For": "9.9.9.9"}, "{}")

	assert.Equal(t, []string{"ip:127.0.0.1"}, p.limiter.Keys, "the spoofed header is ignored")
}

// T2 · rutas declaradas en GATEWAY_ROUTES_FILE.
func TestBuildRoutes_ExtraRoutesFromConfig_T2(t *testing.T) {
	cfg := routesConfig(false)
	cfg.ExtraRoutes = []config.ExtraRoute{
		{Name: "paqueteria", Prefix: "/api/v1/parcels", Upstream: config.Upstream{URL: testutil.MustParseURL("http://paq:8084"), Secret: "s"}, Strip: true},
		{Name: "reservas", Prefix: "/api/v1/bookings", Upstream: config.Upstream{URL: testutil.MustParseURL("http://res:8085")}},
	}
	routes := BuildRoutes(cfg)

	parcels, ok := match(routes, "/api/v1/parcels/123")
	require.True(t, ok)
	assert.Equal(t, "paqueteria", parcels.Name)
	assert.Equal(t, "/123", parcels.upstreamPath("/api/v1/parcels/123"))
	assert.Nil(t, parcels.Public, "declared routes always require a token")

	bookings, ok := match(routes, "/api/v1/bookings")
	require.True(t, ok)
	assert.Equal(t, "/api/v1/bookings", bookings.upstreamPath("/api/v1/bookings"))
}

// T1 · el gateway y auth deben ver el mismo correo: sin diferencias de parser.
func TestLoginGuard_RejectsAmbiguousBodies_T1(t *testing.T) {
	testCases := []struct {
		name string
		body string
	}{
		{name: "should refuse a duplicate email key", body: `{"email":"otro@demo.test","email":"pedro@demo.test","password":"x"}`},
		{name: "should refuse a duplicate key that differs only in case", body: `{"email":"otro@demo.test","Email":"pedro@demo.test","password":"x"}`},
		{name: "should refuse a body without email", body: `{"password":"x"}`},
		{name: "should refuse data after the object", body: `{"email":"pedro@demo.test","password":"x"} {"email":"otro"}`},
		{name: "should refuse unknown fields", body: `{"email":"pedro@demo.test","password":"x","usuario":"otro"}`},
		{name: "should refuse a body that is not an object", body: `["pedro@demo.test"]`},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			auth, calls := fakeAuth(t)
			p := newPipe(t, func(c *config.Config) {
				c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
				c.LoginMaxFailures = 3
				c.LoginLockout = 15 * time.Minute
				c.MaxBodyBytes = 1 << 10
			})

			resp := p.do("POST", "/api/v1/auth/login", nil, tc.body)

			assert.Equal(t, 422, resp.StatusCode)
			assert.Equal(t, 0, *calls, "auth never sees a body the gateway could not interpret")
		})
	}
}

func TestLoginGuard_ForwardsCanonicalBody_T1(t *testing.T) {
	var got string
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(auth.Close)
	p := newPipe(t, func(c *config.Config) {
		c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
		c.LoginMaxFailures = 3
		c.LoginLockout = 15 * time.Minute
		c.MaxBodyBytes = 1 << 10
	})

	p.do("POST", "/api/v1/auth/login", nil, ` { "password": "x", "email" : "pedro@demo.test", "device_name": "web" } `)

	assert.JSONEq(t, `{"email":"pedro@demo.test","password":"x","device_name":"web"}`, got)
}

// T3 · reintentar solo lo que nunca llegó al servicio.
type flakyTransport struct {
	failures int
	calls    int
	err      error
}

func (f *flakyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	if f.calls <= f.failures {
		return nil, f.err
	}
	return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
}

func TestConnectRetry_T3(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	readErr := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
	testCases := []struct {
		name          string
		failures      int
		err           error
		body          string
		window        time.Duration
		expectedOK    bool
		expectedCalls int
	}{
		{name: "should retry a request that could not connect until the service is back", failures: 3, err: dialErr, window: time.Second, expectedOK: true, expectedCalls: 4},
		{name: "should give up when the window is over", failures: 100, err: dialErr, window: 300 * time.Millisecond, expectedOK: false, expectedCalls: 3},
		{name: "should not retry once the request reached the service", failures: 1, err: readErr, window: time.Second, expectedOK: false, expectedCalls: 1},
		{name: "should not retry a request with a body", failures: 1, err: dialErr, body: `{"a":1}`, window: time.Second, expectedOK: false, expectedCalls: 1},
		{name: "should not retry when disabled", failures: 1, err: dialErr, window: 0, expectedOK: false, expectedCalls: 1},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			base := &flakyTransport{failures: tc.failures, err: tc.err}
			rt := newConnectRetry(base, tc.window)
			// waits of 50, 100, 200 ms: a 300 ms window allows three attempts
			var body io.Reader = http.NoBody
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := httptest.NewRequest("GET", "http://ca/api/v1/me/memberships", body)
			if tc.body == "" {
				req.Body = http.NoBody
			}

			resp, err := rt.RoundTrip(req)

			assert.Equal(t, tc.expectedOK, err == nil)
			if resp != nil {
				resp.Body.Close()
			}
			assert.Equal(t, tc.expectedCalls, base.calls)
		})
	}
}

// T1 · ráfaga concurrente: el límite se respeta aunque las peticiones lleguen a la vez.
func TestLoginGuard_ConcurrentBurstRespectsLimit_T1(t *testing.T) {
	var mu sync.Mutex
	evaluated := 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		evaluated++
		mu.Unlock()
		time.Sleep(20 * time.Millisecond) // every request is in flight at once
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(auth.Close)
	p := newPipe(t, func(c *config.Config) {
		c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
		c.LoginMaxFailures = 3
		c.LoginLockout = 15 * time.Minute
		c.MaxBodyBytes = 1 << 10
	})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest("POST", p.srv.URL+"/api/v1/auth/login", strings.NewReader(login("pedro@demo.test", "mala")))
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, 3, evaluated, "only LoginMaxFailures passwords reach auth")
}

func TestLoginGuard_UpstreamErrorDoesNotCount_T1(t *testing.T) {
	calls := 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(auth.Close)
	p := newPipe(t, func(c *config.Config) {
		c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
		c.LoginMaxFailures = 2
		c.LoginLockout = 15 * time.Minute
		c.MaxBodyBytes = 1 << 10
	})
	for i := 0; i < 5; i++ {
		assert.Equal(t, 503, p.do("POST", "/api/v1/auth/login", nil, login("pedro@demo.test", "x")).StatusCode)
	}
	assert.Equal(t, 5, calls, "auth outages are not counted as failed passwords")
}

func TestProxyTrust_DNSFailureKeepsKnownProxy_T1(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	answers := [][]string{{"172.18.0.9"}, nil}
	call := 0
	p := newProxyTrust([]string{"front"})
	p.now = func() time.Time { return now }
	p.lookup = func(string) ([]net.IP, error) {
		a := answers[min(call, len(answers)-1)]
		call++
		if a == nil {
			return nil, errors.New("dns timeout")
		}
		return []net.IP{net.ParseIP(a[0])}, nil
	}
	require.True(t, p.trusted("172.18.0.9:1"))

	now = now.Add(31 * time.Second) // cache expired and the next lookup fails

	assert.True(t, p.trusted("172.18.0.9:1"), "a DNS failure keeps the last known proxy")
}

func TestProxyTrust_ProxyRestartedWithNewAddress_T1(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	addr := "172.18.0.9"
	p := newProxyTrust([]string{"front"})
	p.now = func() time.Time { return now }
	p.lookup = func(string) ([]net.IP, error) { return []net.IP{net.ParseIP(addr)}, nil }
	require.True(t, p.trusted("172.18.0.9:1"))

	addr = "172.18.0.12" // nginx recreated
	now = now.Add(2 * time.Second)

	assert.True(t, p.trusted("172.18.0.12:1"), "trusted again within seconds, not after the 30 s cache")
	assert.False(t, p.trusted("172.18.0.9:1"))
}

// T1 · cancelar la petición no borra los fallos: sin respuesta 2xx visible,
// el intento queda contado (antes, el estado por defecto 200 llamaba Reset).
func TestLoginGuard_CancelledLoginDoesNotClearFailures_T1(t *testing.T) {
	var mu sync.Mutex
	evaluated := 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		evaluated++
		mu.Unlock()
		if r.Header.Get("X-Test") == "slow" {
			// auth answers 200 after the client already gave up
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(auth.Close)
	p := newPipe(t, func(c *config.Config) {
		c.Auth = config.Upstream{URL: testutil.MustParseURL(auth.URL)}
		c.LoginMaxFailures = 3
		c.LoginLockout = 15 * time.Minute
		c.MaxBodyBytes = 1 << 10
	})
	send := func(hang bool) int {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", p.srv.URL+"/api/v1/auth/login", strings.NewReader(login("pedro@demo.test", "mala")))
		if hang {
			req.Header.Set("X-Test", "slow")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := 0; i < 5; i++ {
		send(i%2 == 1) // wrong password, then a cancelled one, alternating
	}
	time.Sleep(400 * time.Millisecond)

	assert.Equal(t, 429, send(false), "3 failures counted: the slow 200s never reached the client")
	mu.Lock()
	defer mu.Unlock()
	assert.LessOrEqual(t, evaluated, 3, "cancelled requests never reset the counter")
}
