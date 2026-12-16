// Package config loads the gateway configuration from the environment and
// refuses to start on combinations that would be unsafe (fail closed).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// ExtraRoute is an authenticated route to a service declared in the routes
// file. Requests get the same treatment as the built-in routes: token,
// membership of X-Complex-ID, per-user rate limit and a per-service secret.
type ExtraRoute struct {
	Name     string
	Prefix   string
	Upstream Upstream
	// Strip removes Prefix before forwarding (the service serves at its root).
	Strip bool
}

// routesFile is the JSON shape of GATEWAY_ROUTES_FILE.
type routesFile struct {
	Services []struct {
		Name      string `json:"name"`
		Prefix    string `json:"prefix"`
		URL       string `json:"url"`
		SecretEnv string `json:"secret_env"`
		Strip     bool   `json:"strip"`
	} `json:"services"`
}

// Upstream is a microservice behind the gateway.
type Upstream struct {
	URL *url.URL
	// Secret is sent as X-Gateway-Secret together with a verified identity.
	// One secret per service limits the blast radius of a leak.
	Secret string
}

type Config struct {
	Env  string
	Port string

	Auth             Upstream
	ControlDeAccesos Upstream
	Notificaciones   Upstream

	// JWKS of the auth service and the claims its RS256 tokens must carry.
	AuthJWKSURL  string
	AuthIssuer   string
	AuthAudience string
	// AuthTenantSecret signs X-Tenant-ID for the auth service
	// (GATEWAY_TENANT_HMAC_SECRET there). Empty = tenant context not sent.
	AuthTenantSecret string

	// InternalSecret authenticates the gateway against /internal/* of
	// control-de-accesos (membership role lookup).
	InternalSecret string

	RedisURL string

	CORSAllowedOrigins []string

	// Development-only switches. Load rejects them outside ENV=development.
	DevHS256Secret  string // accept HS256 tokens from control-de-accesos /dev/token
	ExposeDevRoutes bool   // route /api/v1/dev/* (control-de-accesos dev tooling)

	// TrustForwardedFor takes the client IP from X-Forwarded-For (rightmost
	// entry). Enable only when every request reaches the gateway through a
	// proxy you control (nginx, ALB); otherwise clients pick their own IP.
	TrustForwardedFor bool
	// TrustedProxies limits TrustForwardedFor to requests whose peer is one of
	// these proxies (IP, CIDR or host name, resolved again every 30 s). Empty =
	// any peer is trusted, which is only safe if the gateway is unreachable
	// except through the proxy.
	TrustedProxies []string

	// Per-account login throttling: after LoginMaxFailures failed logins for
	// the same e-mail within LoginLockout, the gateway answers 429 for that
	// account until the window ends (OWASP ASVS V2.2.1). 0 disables it.
	LoginMaxFailures int
	LoginLockout     time.Duration

	// ExtraRoutes are services declared in GATEWAY_ROUTES_FILE: integrating a
	// new microservice is a configuration change, not a gateway release.
	ExtraRoutes []ExtraRoute

	PublicRatePerMin int
	UserRatePerMin   int
	MaxBodyBytes     int64
	UpstreamTimeout  time.Duration
	// UpstreamConnectRetry: for how long a request that could not connect to
	// its upstream is retried (UPSTREAM_CONNECT_RETRY_MS; 0 = no retry).
	UpstreamConnectRetry time.Duration
	RoleCacheTTL         time.Duration
}

func (c Config) IsDevelopment() bool { return c.Env == "development" }

func Load() (Config, error) {
	c := Config{
		// Without an explicit ENV=development the gateway behaves as production.
		Env:                  getenv("ENV", "production"),
		Port:                 getenv("PORT", "8080"),
		AuthJWKSURL:          os.Getenv("AUTH_JWKS_URL"),
		AuthIssuer:           os.Getenv("AUTH_JWT_ISSUER"),
		AuthAudience:         getenv("AUTH_JWT_AUDIENCE", "superapp-api"),
		AuthTenantSecret:     os.Getenv("AUTH_TENANT_HMAC_SECRET"),
		InternalSecret:       os.Getenv("INTERNAL_SECRET"),
		RedisURL:             os.Getenv("REDIS_URL"),
		CORSAllowedOrigins:   splitList(os.Getenv("CORS_ALLOWED_ORIGINS")),
		DevHS256Secret:       os.Getenv("DEV_HS256_SECRET"),
		ExposeDevRoutes:      getbool("EXPOSE_DEV_ROUTES"),
		TrustForwardedFor:    getbool("TRUST_FORWARDED_FOR"),
		TrustedProxies:       splitList(os.Getenv("TRUSTED_PROXIES")),
		LoginMaxFailures:     getint("LOGIN_MAX_FAILURES", 10),
		LoginLockout:         time.Duration(getint("LOGIN_LOCKOUT_MINUTES", 15)) * time.Minute,
		PublicRatePerMin:     getint("RATE_LIMIT_PUBLIC_PER_MIN", 10),
		UserRatePerMin:       getint("RATE_LIMIT_USER_PER_MIN", 300),
		MaxBodyBytes:         int64(getint("MAX_BODY_BYTES", 1<<20)),
		UpstreamTimeout:      time.Duration(getint("UPSTREAM_TIMEOUT_SECONDS", 30)) * time.Second,
		UpstreamConnectRetry: time.Duration(getint("UPSTREAM_CONNECT_RETRY_MS", 0)) * time.Millisecond,
		RoleCacheTTL:         time.Duration(getint("ROLE_CACHE_TTL_SECONDS", 60)) * time.Second,
	}

	var errs []error
	var err error
	if c.Auth, err = upstream("AUTH_URL", ""); err != nil {
		errs = append(errs, err)
	}
	if c.ControlDeAccesos, err = upstream("CONTROL_ACCESOS_URL", "CONTROL_ACCESOS_SECRET"); err != nil {
		errs = append(errs, err)
	}
	if c.Notificaciones, err = upstream("NOTIFICACIONES_URL", "NOTIFICACIONES_SECRET"); err != nil {
		errs = append(errs, err)
	}
	if path := os.Getenv("GATEWAY_ROUTES_FILE"); path != "" {
		if c.ExtraRoutes, err = loadRoutes(path); err != nil {
			errs = append(errs, err)
		}
	}
	if c.LoginMaxFailures < 0 || c.LoginLockout <= 0 {
		errs = append(errs, errors.New("LOGIN_MAX_FAILURES must be >= 0 and LOGIN_LOCKOUT_MINUTES positive"))
	}
	if c.AuthJWKSURL == "" && c.Auth.URL != nil {
		c.AuthJWKSURL = c.Auth.URL.JoinPath("/.well-known/jwks.json").String()
	}
	if c.AuthIssuer == "" {
		errs = append(errs, errors.New("AUTH_JWT_ISSUER is required (must equal JWT_ISSUER of the auth service)"))
	}
	if c.InternalSecret == "" {
		errs = append(errs, errors.New("INTERNAL_SECRET is required (role lookup in control-de-accesos)"))
	}
	if c.AuthTenantSecret != "" && len(c.AuthTenantSecret) < 32 {
		errs = append(errs, errors.New("AUTH_TENANT_HMAC_SECRET must be at least 32 bytes"))
	}
	if !c.IsDevelopment() {
		if c.DevHS256Secret != "" {
			errs = append(errs, fmt.Errorf("DEV_HS256_SECRET is only allowed with ENV=development (ENV=%s)", c.Env))
		}
		if c.ExposeDevRoutes {
			errs = append(errs, fmt.Errorf("EXPOSE_DEV_ROUTES is only allowed with ENV=development (ENV=%s)", c.Env))
		}
		for _, o := range c.CORSAllowedOrigins {
			if o == "*" {
				errs = append(errs, errors.New("CORS_ALLOWED_ORIGINS=* is only allowed with ENV=development"))
			}
		}
	}
	if c.PublicRatePerMin < 1 || c.UserRatePerMin < 1 || c.MaxBodyBytes < 1 || c.UpstreamTimeout <= 0 || c.UpstreamConnectRetry < 0 || c.RoleCacheTTL <= 0 {
		errs = append(errs, errors.New("rate limits, MAX_BODY_BYTES, UPSTREAM_TIMEOUT_SECONDS and ROLE_CACHE_TTL_SECONDS must be positive"))
	}
	return c, errors.Join(errs...)
}

func upstream(urlKey, secretKey string) (Upstream, error) {
	raw := os.Getenv(urlKey)
	if raw == "" {
		return Upstream{}, fmt.Errorf("%s is required", urlKey)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Upstream{}, fmt.Errorf("%s must be an absolute http(s) URL", urlKey)
	}
	up := Upstream{URL: u}
	if secretKey != "" {
		up.Secret = os.Getenv(secretKey)
		if up.Secret == "" {
			return Upstream{}, fmt.Errorf("%s is required", secretKey)
		}
	}
	return up, nil
}

// reservedPrefixes are served by the built-in routes; a routes file cannot
// take them over.
var reservedPrefixes = []string{
	"/api/v1/auth", "/api/v1/users", "/api/v1/roles", "/api/v1/permissions", "/api/v1/sessions",
	"/api/v1/notifications", "/api/v1/access", "/api/v1/access-grants", "/api/v1/access-logs",
	"/api/v1/resident-movements", "/api/v1/units", "/api/v1/me", "/api/v1/dev",
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// loadRoutes reads GATEWAY_ROUTES_FILE. Any invalid entry stops the gateway
// (fail closed): a typo must not expose or hide a service silently.
func loadRoutes(path string) ([]ExtraRoute, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("GATEWAY_ROUTES_FILE: %w", err)
	}
	var f routesFile
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("GATEWAY_ROUTES_FILE %s: %w", path, err)
	}
	var out []ExtraRoute
	var errs []error
	seen := map[string]bool{}
	for i, s := range f.Services {
		where := fmt.Sprintf("GATEWAY_ROUTES_FILE services[%d] (%s)", i, s.Name)
		prefix := strings.TrimRight(s.Prefix, "/")
		switch {
		case s.Name == "" || seen[s.Name]:
			errs = append(errs, fmt.Errorf("%s: name is required and must be unique", where))
			continue
		case !strings.HasPrefix(prefix, "/api/v1/") || strings.Contains(prefix, "..") || strings.Contains(prefix, "//"):
			errs = append(errs, fmt.Errorf("%s: prefix must be a clean path under /api/v1/", where))
			continue
		}
		seen[s.Name] = true
		for _, r := range reservedPrefixes {
			if overlaps(prefix, r) {
				errs = append(errs, fmt.Errorf("%s: prefix %s overlaps the built-in route %s", where, prefix, r))
			}
		}
		for _, o := range out {
			if overlaps(prefix, o.Prefix) {
				errs = append(errs, fmt.Errorf("%s: prefix %s overlaps %s", where, prefix, o.Name))
			}
		}
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s: url must be an absolute http(s) URL", where))
			continue
		}
		secret := ""
		if s.SecretEnv == "" {
			// The gateway forwards X-User-ID and X-Complex-Role: a service must
			// be able to check they came from the gateway.
			errs = append(errs, fmt.Errorf("%s: secret_env is required", where))
			continue
		} else {
			if secret = os.Getenv(s.SecretEnv); secret == "" {
				errs = append(errs, fmt.Errorf("%s: %s is required", where, s.SecretEnv))
				continue
			}
		}
		out = append(out, ExtraRoute{Name: s.Name, Prefix: prefix, Upstream: Upstream{URL: u, Secret: secret}, Strip: s.Strip})
	}
	return out, errors.Join(errs...)
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getint(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
		return -1 // invalid value: surfaced by the positivity check
	}
	return fallback
}

func getbool(key string) bool {
	b, _ := strconv.ParseBool(os.Getenv(key))
	return b
}

func splitList(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, strings.TrimRight(p, "/"))
		}
	}
	return out
}
