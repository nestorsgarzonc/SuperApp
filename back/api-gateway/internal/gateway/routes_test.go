package gateway

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/config"
	"superapp/api-gateway/internal/testutil"
)

func TestSafePath_RT01(t *testing.T) {
	testCases := []struct {
		name     string
		path     string
		rawPath  string
		expected bool
	}{
		{
			name:     "should accept the path when a regular path",
			path:     "/api/v1/access/qr-codes",
			rawPath:  "",
			expected: true,
		},
		{
			name:     "should accept the path when the path is the root",
			path:     "/",
			rawPath:  "",
			expected: true,
		},
		{
			name:     "should accept the path when a segment contains a dot",
			path:     "/api/v1/files/a.b",
			rawPath:  "",
			expected: true,
		},
		{
			name:     "should accept the path when a segment has three dots",
			path:     "/api/v1/.../x",
			rawPath:  "",
			expected: true,
		},
		{
			name:     "should accept the path when a space is encoded",
			path:     "/api/v1/a b",
			rawPath:  "/api/v1/a%20b",
			expected: true,
		},
		{
			name:     "should reject the path when the path has no leading slash",
			path:     "api/v1/access",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when the path is empty",
			path:     "",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when a segment is ..",
			path:     "/api/v1/notifications/../internal",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when a segment is .",
			path:     "/api/v1/./access",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when the path ends with ..",
			path:     "/api/v1/access/..",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when the path has a double slash",
			path:     "/api/v1//access",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when the path has a backslash",
			path:     "/api/v1/access\\..\\internal",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when the path has a NUL byte",
			path:     "/api/v1/access\x00",
			rawPath:  "",
			expected: false,
		},
		{
			name:     "should reject the path when a slash is encoded as %2f",
			path:     "/api/v1/a/b",
			rawPath:  "/api/v1/a%2fb",
			expected: false,
		},
		{
			name:     "should reject the path when a slash is encoded as %2F",
			path:     "/api/v1/a/b",
			rawPath:  "/api/v1/a%2Fb",
			expected: false,
		},
		{
			name:     "should reject the path when a backslash is encoded as %5c",
			path:     "/api/v1/a\\b",
			rawPath:  "/api/v1/a%5cb",
			expected: false,
		},
		{
			name:     "should reject the path when dots are encoded as %2e%2e",
			path:     "/api/v1/../x",
			rawPath:  "/api/v1/%2e%2e/x",
			expected: false,
		},
		{
			name:     "should reject the path when a dot is encoded as %2E",
			path:     "/api/v1/.x",
			rawPath:  "/api/v1/%2Ex",
			expected: false,
		},
		{
			name:     "should reject the path when a NUL is encoded as %00",
			path:     "/api/v1/a",
			rawPath:  "/api/v1/a%00",
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, safePath(tc.path, tc.rawPath))
		})
	}
}

func TestInternalPath_RT02(t *testing.T) {
	testCases := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "should be internal when the first segment is internal",
			path:     "/internal/users",
			expected: true,
		},
		{
			name:     "should be internal when the last segment is internal",
			path:     "/api/v1/internal",
			expected: true,
		},
		{
			name:     "should be internal when a segment is INTERNAL in uppercase",
			path:     "/notifications/INTERNAL/x",
			expected: true,
		},
		{
			name:     "should be internal when the segment is Internal capitalized",
			path:     "/Internal",
			expected: true,
		},
		{
			name:     "should not be internal when the segment only starts with internal",
			path:     "/api/v1/internals",
			expected: false,
		},
		{
			name:     "should not be internal when the segment only contains internal",
			path:     "/api/v1/access/internal-notes",
			expected: false,
		},
		{
			name:     "should not be internal when there is no internal segment",
			path:     "/api/v1/access",
			expected: false,
		},
		{
			name:     "should not be internal when the path is the root",
			path:     "/",
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, internalPath(tc.path))
		})
	}
}

func TestMatch_RT03(t *testing.T) {
	testCases := []struct {
		name            string
		path            string
		expectedService string
		expectedSigns   bool
	}{
		{
			name:            "should route to auth and sign the tenant when the path is /api/v1/auth/login",
			path:            "/api/v1/auth/login",
			expectedService: "auth",
			expectedSigns:   true,
		},
		{
			name:            "should route to auth and sign the tenant when the path is /api/v1/auth",
			path:            "/api/v1/auth",
			expectedService: "auth",
			expectedSigns:   true,
		},
		{
			name:            "should route to auth and sign the tenant when the path is /api/v1/users/me",
			path:            "/api/v1/users/me",
			expectedService: "auth",
			expectedSigns:   true,
		},
		{
			name:            "should route to auth and sign the tenant when the path is /api/v1/roles",
			path:            "/api/v1/roles",
			expectedService: "auth",
			expectedSigns:   true,
		},
		{
			name:            "should route to auth and sign the tenant when the path is /api/v1/permissions/x",
			path:            "/api/v1/permissions/x",
			expectedService: "auth",
			expectedSigns:   true,
		},
		{
			name:            "should route to auth and sign the tenant when the path is /api/v1/sessions",
			path:            "/api/v1/sessions",
			expectedService: "auth",
			expectedSigns:   true,
		},
		{
			name:            "should route to notificaciones without signing the tenant when the path is /api/v1/notifications/users/me",
			path:            "/api/v1/notifications/users/me",
			expectedService: "notificaciones",
			expectedSigns:   false,
		},
		{
			name:            "should route to notificaciones without signing the tenant when the path is /api/v1/notifications",
			path:            "/api/v1/notifications",
			expectedService: "notificaciones",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/access/validate",
			path:            "/api/v1/access/validate",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/access",
			path:            "/api/v1/access",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/access-grants/1",
			path:            "/api/v1/access-grants/1",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/access-logs",
			path:            "/api/v1/access-logs",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/resident-movements",
			path:            "/api/v1/resident-movements",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/units/x/access-grants",
			path:            "/api/v1/units/x/access-grants",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should route to control-de-accesos without signing the tenant when the path is /api/v1/me/memberships",
			path:            "/api/v1/me/memberships",
			expectedService: "control-de-accesos",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /api/v1/accessories",
			path:            "/api/v1/accessories",
			expectedService: "",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /api/v1/authx",
			path:            "/api/v1/authx",
			expectedService: "",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /api/v1/memberships",
			path:            "/api/v1/memberships",
			expectedService: "",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /api/v1/dev/users",
			path:            "/api/v1/dev/users",
			expectedService: "",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /api/v1",
			path:            "/api/v1",
			expectedService: "",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /",
			path:            "/",
			expectedService: "",
			expectedSigns:   false,
		},
		{
			name:            "should not route when the path is /API/V1/AUTH/LOGIN",
			path:            "/API/V1/AUTH/LOGIN",
			expectedService: "",
			expectedSigns:   false,
		},
	}

	routes := BuildRoutes(routesConfig(false))
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			route, ok := match(routes, tc.path)

			if tc.expectedService == "" {
				assert.False(t, ok, "routed to %s", route.Name)
				return
			}
			require.True(t, ok)
			assert.Equal(t, tc.expectedService, route.Name)
			assert.Equal(t, tc.expectedSigns, route.SignTenant)
		})
	}
}

func TestUpstreamPath_RT04(t *testing.T) {
	routes := BuildRoutes(routesConfig(false))
	notif, _ := match(routes, "/api/v1/notifications")
	ca, _ := match(routes, "/api/v1/access")
	testCases := []struct {
		name     string
		route    Route
		path     string
		expected string
	}{
		{
			name:     "should return the root when the path is exactly the notifications prefix",
			route:    notif,
			path:     "/api/v1/notifications",
			expected: "/",
		},
		{
			name:     "should return the root when the path is the prefix with a trailing slash",
			route:    notif,
			path:     "/api/v1/notifications/",
			expected: "/",
		},
		{
			name:     "should strip the prefix when the path is a subroute",
			route:    notif,
			path:     "/api/v1/notifications/users/me/notifications",
			expected: "/users/me/notifications",
		},
		{
			name:     "should keep the path when the route has no Strip",
			route:    ca,
			path:     "/api/v1/access/validate",
			expected: "/api/v1/access/validate",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, tc.route.upstreamPath(tc.path))
		})
	}
}

func TestRoutePublic_RT05(t *testing.T) {
	testCases := []struct {
		name     string
		method   string
		path     string
		expected bool
	}{
		{
			name:     "should be public when the request is POST /api/v1/auth/login",
			method:   "POST",
			path:     "/api/v1/auth/login",
			expected: true,
		},
		{
			name:     "should be public when the request is POST /api/v1/auth/login/",
			method:   "POST",
			path:     "/api/v1/auth/login/",
			expected: true,
		},
		{
			name:     "should be public when the request is POST /api/v1/auth/refresh",
			method:   "POST",
			path:     "/api/v1/auth/refresh",
			expected: true,
		},
		{
			name:     "should be public when the request is POST /api/v1/auth/logout",
			method:   "POST",
			path:     "/api/v1/auth/logout",
			expected: true,
		},
		{
			name:     "should be public when the request is POST /api/v1/auth/register",
			method:   "POST",
			path:     "/api/v1/auth/register",
			expected: true,
		},
		{
			name:     "should be public when the request is POST /api/v1/auth/forgot-password",
			method:   "POST",
			path:     "/api/v1/auth/forgot-password",
			expected: true,
		},
		{
			name:     "should be public when the request is POST /api/v1/auth/reset-password",
			method:   "POST",
			path:     "/api/v1/auth/reset-password",
			expected: true,
		},
		{
			name:     "should be protected when the request is GET /api/v1/auth/login",
			method:   "GET",
			path:     "/api/v1/auth/login",
			expected: false,
		},
		{
			name:     "should be protected when the request is PUT /api/v1/auth/login",
			method:   "PUT",
			path:     "/api/v1/auth/login",
			expected: false,
		},
		{
			name:     "should be protected when the request is OPTIONS /api/v1/auth/login",
			method:   "OPTIONS",
			path:     "/api/v1/auth/login",
			expected: false,
		},
		{
			name:     "should be protected when the request is POST /api/v1/auth/logout-all",
			method:   "POST",
			path:     "/api/v1/auth/logout-all",
			expected: false,
		},
		{
			name:     "should be protected when the request is POST /api/v1/auth/me",
			method:   "POST",
			path:     "/api/v1/auth/me",
			expected: false,
		},
		{
			name:     "should be protected when the request is POST /api/v1/auth",
			method:   "POST",
			path:     "/api/v1/auth",
			expected: false,
		},
		{
			name:     "should be protected when the request is POST /api/v1/auth/login/extra",
			method:   "POST",
			path:     "/api/v1/auth/login/extra",
			expected: false,
		},
	}

	auth, _ := match(BuildRoutes(routesConfig(false)), "/api/v1/auth")
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, auth.Public(tc.method, tc.path))
		})
	}
}

func TestRoutePublic_RT05_NoPublicRoutes(t *testing.T) {
	testCases := []struct {
		name string
		path string

		expectedHasPublicRoutes bool
	}{
		{
			name:                    "should have no public routes when the path is /api/v1/users",
			path:                    "/api/v1/users",
			expectedHasPublicRoutes: false,
		},
		{
			name:                    "should have no public routes when the path is /api/v1/roles",
			path:                    "/api/v1/roles",
			expectedHasPublicRoutes: false,
		},
		{
			name:                    "should have no public routes when the path is /api/v1/sessions",
			path:                    "/api/v1/sessions",
			expectedHasPublicRoutes: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			route, _ := match(BuildRoutes(routesConfig(false)), tc.path)

			assert.Equal(t, tc.expectedHasPublicRoutes, route.Public != nil)
		})
	}
}

func TestBuildRoutes_DevRoutes_RT06(t *testing.T) {
	testCases := []struct {
		name            string
		exposeDevRoutes bool
		expectedRouted  bool
	}{
		{
			name:            "should not route /api/v1/dev when EXPOSE_DEV_ROUTES is off",
			exposeDevRoutes: false,
			expectedRouted:  false,
		},
		{
			name:            "should route /api/v1/dev to control-de-accesos when EXPOSE_DEV_ROUTES is on",
			exposeDevRoutes: true,
			expectedRouted:  true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			route, ok := match(BuildRoutes(routesConfig(tc.exposeDevRoutes)), "/api/v1/dev/users")

			assert.Equal(t, tc.expectedRouted, ok)
			if tc.expectedRouted {
				assert.Equal(t, "control-de-accesos", route.Name)
			}
		})
	}
}

func TestRoutePublic_DevRoutes_RT06(t *testing.T) {
	testCases := []struct {
		name     string
		method   string
		path     string
		expected bool
	}{
		{
			name:     "should be public when the request is GET /api/v1/dev/users",
			method:   "GET",
			path:     "/api/v1/dev/users",
			expected: true,
		},
		{
			name:     "should be public when the request is GET /api/v1/dev/token",
			method:   "GET",
			path:     "/api/v1/dev/token",
			expected: true,
		},
		{
			name:     "should be public when the request is GET /api/v1/dev/token/",
			method:   "GET",
			path:     "/api/v1/dev/token/",
			expected: true,
		},
		{
			name:     "should be protected when the request is POST /api/v1/dev/token",
			method:   "POST",
			path:     "/api/v1/dev/token",
			expected: false,
		},
		{
			name:     "should be protected when the request is GET /api/v1/dev/reset",
			method:   "GET",
			path:     "/api/v1/dev/reset",
			expected: false,
		},
		{
			name:     "should be protected when the request is GET /api/v1/dev",
			method:   "GET",
			path:     "/api/v1/dev",
			expected: false,
		},
	}

	dev, ok := match(BuildRoutes(routesConfig(true)), "/api/v1/dev/users")
	require.True(t, ok)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, dev.Public(tc.method, tc.path))
		})
	}
}

func TestClientIPAndForwardedProto_RT07(t *testing.T) {
	testCases := []struct {
		name           string
		remoteAddr     string
		forwardedFor   string
		forwardedProto string
		trustForwarded bool
		tls            bool
		expectedIP     string
		expectedProto  string
	}{
		{
			name:           "should ignore X-Forwarded-For when it is not trusted",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "1.1.1.1",
			forwardedProto: "https",
			trustForwarded: false,
			tls:            false,
			expectedIP:     "10.0.0.5",
			expectedProto:  "http",
		},
		{
			name:           "should use the last X-Forwarded-For entry when it is trusted",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "6.6.6.6, 1.1.1.1",
			forwardedProto: "https",
			trustForwarded: true,
			tls:            false,
			expectedIP:     "1.1.1.1",
			expectedProto:  "https",
		},
		{
			name:           "should trim spaces from the last X-Forwarded-For entry",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "6.6.6.6,   2.2.2.2  ",
			forwardedProto: "",
			trustForwarded: true,
			tls:            false,
			expectedIP:     "2.2.2.2",
			expectedProto:  "http",
		},
		{
			name:           "should fall back to the connection IP when the last entry is not an IP",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "1.1.1.1, evil",
			forwardedProto: "",
			trustForwarded: true,
			tls:            false,
			expectedIP:     "10.0.0.5",
			expectedProto:  "http",
		},
		{
			name:           "should use the connection IP when there is no X-Forwarded-For",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "",
			forwardedProto: "",
			trustForwarded: true,
			tls:            false,
			expectedIP:     "10.0.0.5",
			expectedProto:  "http",
		},
		{
			name:           "should return the IPv6 address when the connection is IPv6",
			remoteAddr:     "[2001:db8::1]:4000",
			forwardedFor:   "",
			forwardedProto: "",
			trustForwarded: false,
			tls:            false,
			expectedIP:     "2001:db8::1",
			expectedProto:  "http",
		},
		{
			name:           "should return the IPv6 address when X-Forwarded-For is IPv6",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "2001:db8::2",
			forwardedProto: "",
			trustForwarded: true,
			tls:            false,
			expectedIP:     "2001:db8::2",
			expectedProto:  "http",
		},
		{
			name:           "should return the address when RemoteAddr has no port",
			remoteAddr:     "10.0.0.5",
			forwardedFor:   "",
			forwardedProto: "",
			trustForwarded: false,
			tls:            false,
			expectedIP:     "10.0.0.5",
			expectedProto:  "http",
		},
		{
			name:           "should ignore the protocol when X-Forwarded-Proto is not http or https",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "",
			forwardedProto: "gopher",
			trustForwarded: true,
			tls:            false,
			expectedIP:     "10.0.0.5",
			expectedProto:  "http",
		},
		{
			name:           "should report https when the connection is TLS and forwarding is not trusted",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "",
			forwardedProto: "http",
			trustForwarded: false,
			tls:            true,
			expectedIP:     "10.0.0.5",
			expectedProto:  "https",
		},
		{
			name:           "should prefer X-Forwarded-Proto over TLS when forwarding is trusted",
			remoteAddr:     "10.0.0.5:4000",
			forwardedFor:   "",
			forwardedProto: "http",
			trustForwarded: true,
			tls:            true,
			expectedIP:     "10.0.0.5",
			expectedProto:  "http",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remoteAddr
			if tc.forwardedFor != "" {
				r.Header.Set("X-Forwarded-For", tc.forwardedFor)
			}
			if tc.forwardedProto != "" {
				r.Header.Set("X-Forwarded-Proto", tc.forwardedProto)
			}
			if tc.tls {
				r.TLS = &tls.ConnectionState{}
			}

			assert.Equal(t, tc.expectedIP, clientIP(r, tc.trustForwarded))
			assert.Equal(t, tc.expectedProto, forwardedProto(r, tc.trustForwarded))
		})
	}
}

func TestSignTenant_RT08(t *testing.T) {
	// printf 'u\nt\n1700000000' | openssl dgst -sha256 -hmac 0123456789abcdef0123456789abcdef
	const knownSignature = "235c3d47d0f16f21f4f924ef01328397a1691e37eec49c5897fbd1ff795e94e2"
	base := SignTenant(tenantKey, "u", "t", "1700000000")
	testCases := []struct {
		name      string
		signature string
		different bool

		expectedEqualsReference bool
	}{
		{
			name:                    "should match the known HMAC-SHA256 vector when the inputs are the reference ones",
			signature:               base,
			different:               false,
			expectedEqualsReference: true,
		},
		{
			name:                    "should change the signature when the user changes",
			signature:               SignTenant(tenantKey, "v", "t", "1700000000"),
			different:               true,
			expectedEqualsReference: false,
		},
		{
			name:                    "should change the signature when the complex changes",
			signature:               SignTenant(tenantKey, "u", "s", "1700000000"),
			different:               true,
			expectedEqualsReference: false,
		},
		{
			name:                    "should change the signature when the timestamp changes",
			signature:               SignTenant(tenantKey, "u", "t", "1700000001"),
			different:               true,
			expectedEqualsReference: false,
		},
		{
			name:                    "should change the signature when the secret changes",
			signature:               SignTenant(tenantKey+"x", "u", "t", "1700000000"),
			different:               true,
			expectedEqualsReference: false,
		},
		{
			name:                    "should change the signature when the separator is injected in the user",
			signature:               SignTenant(tenantKey, "u\nt", "", "1700000000"),
			different:               true,
			expectedEqualsReference: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Len(t, tc.signature, 64)
			assert.Equal(t, tc.expectedEqualsReference, tc.signature == knownSignature)
		})
	}
}

func routesConfig(dev bool) config.Config {
	return config.Config{
		Auth:             config.Upstream{URL: testutil.MustParseURL("http://auth:8081")},
		ControlDeAccesos: config.Upstream{URL: testutil.MustParseURL("http://ca:8080"), Secret: caSecret},
		Notificaciones:   config.Upstream{URL: testutil.MustParseURL("http://notif:8083"), Secret: notifSecret},
		ExposeDevRoutes:  dev,
	}
}
