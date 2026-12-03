package gateway

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/authn"
	"superapp/api-gateway/internal/config"
	"superapp/api-gateway/internal/membership"
	"superapp/api-gateway/internal/ratelimit"
	"superapp/api-gateway/internal/testdoubles/fake"
	"superapp/api-gateway/internal/testdoubles/spy"
	"superapp/api-gateway/internal/testutil"
)

// requestHeaders builds the headers of a case once the test environment exists.
type requestHeaders func(e *env) map[string]string

func TestGateway_IdentityHeaders(t *testing.T) {
	testCases := []struct {
		name            string
		expectedHeaders map[string]string
		expectedPath    string
	}{
		{
			name:            "should replace X-User-ID with the token subject when client spoofs it",
			expectedHeaders: map[string]string{"X-User-ID": resident},
			expectedPath:    "",
		},
		{
			name:            "should replace X-Gateway-Secret with the service secret when client forges it",
			expectedHeaders: map[string]string{"X-Gateway-Secret": caSecret},
			expectedPath:    "",
		},
		{
			name:            "should drop X-Internal-Secret when client sends it",
			expectedHeaders: map[string]string{"X-Internal-Secret": ""},
			expectedPath:    "",
		},
		{
			name:            "should keep the original path when forwarding to control-de-accesos",
			expectedPath:    "/api/v1/access/qr-codes",
			expectedHeaders: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			headers := with(bearer(e.token(resident, time.Now().Add(time.Hour))),
				"X-User-ID", otherUser, "X-Gateway-Secret", "forged", "X-Internal-Secret", "forged")

			resp := e.do("GET", "/api/v1/access/qr-codes", headers, "")

			require.Equal(t, http.StatusOK, resp.StatusCode)
			got, _ := e.ca.Got()
			for header, expected := range tc.expectedHeaders {
				assert.Equal(t, expected, got.Header.Get(header), header)
			}
			if tc.expectedPath != "" {
				assert.Equal(t, tc.expectedPath, got.URL.Path)
			}
		})
	}
}

func TestGateway_ComplexRole(t *testing.T) {
	testCases := []struct {
		name             string
		extraHeaders     []string
		expectedRole     string
		expectedComplex  string
		expectedUpstream int
	}{
		{
			name:             "should use the membership role when client spoofs X-Complex-Role",
			extraHeaders:     []string{"X-Complex-ID", complexOne, "X-Complex-Role", "ADMIN"},
			expectedRole:     "RESIDENT",
			expectedComplex:  complexOne,
			expectedUpstream: 1,
		},
		{
			name:             "should use the membership role when client sends only X-Complex-ID",
			extraHeaders:     []string{"X-Complex-ID", complexOne},
			expectedRole:     "RESIDENT",
			expectedComplex:  complexOne,
			expectedUpstream: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			headers := with(bearer(e.token(resident, time.Now().Add(time.Hour))), tc.extraHeaders...)

			e.do("GET", "/api/v1/access/qr-codes", headers, "")

			got, hits := e.ca.Got()
			require.Equal(t, tc.expectedUpstream, hits)
			assert.Equal(t, tc.expectedRole, got.Header.Get("X-Complex-Role"))
			assert.Equal(t, tc.expectedComplex, got.Header.Get("X-Complex-ID"))
		})
	}
}

func TestGateway_ComplexValidation(t *testing.T) {
	testCases := []struct {
		name           string
		complexID      string
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "should return 403 PERM_003 when user does not belong to the complex",
			complexID:      complexTwo,
			expectedStatus: http.StatusForbidden,
			expectedCode:   "PERM_003",
		},
		{
			name:           "should return 422 VAL_004 when complex id is malformed",
			complexID:      "nope",
			expectedStatus: http.StatusUnprocessableEntity,
			expectedCode:   "VAL_004",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			headers := with(bearer(e.token(resident, time.Now().Add(time.Hour))), "X-Complex-ID", tc.complexID)

			resp := e.do("GET", "/api/v1/access/qr-codes", headers, "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedCode, errorCode(t, resp))
			_, hits := e.ca.Got()
			assert.Zero(t, hits, "service must not be called")
		})
	}
}

func TestGateway_Tokens(t *testing.T) {
	testCases := []struct {
		name    string
		headers requestHeaders

		expectedStatus       int
		expectedCode         string
		expectedUpstreamHits int
	}{
		{
			name:                 "should return 401 when authorization header is missing",
			headers:              func(*env) map[string]string { return map[string]string{} },
			expectedStatus:       http.StatusUnauthorized,
			expectedCode:         "AUTH_001",
			expectedUpstreamHits: 0,
		},
		{
			name: "should return 401 when token is expired",
			headers: func(e *env) map[string]string {
				return bearer(e.token(resident, time.Now().Add(-time.Minute)))
			},
			expectedStatus:       http.StatusUnauthorized,
			expectedCode:         "AUTH_001",
			expectedUpstreamHits: 0,
		},
		{
			name: "should return 401 when token is signed with an unknown key",
			headers: func(*env) map[string]string {
				other, _ := rsa.GenerateKey(rand.Reader, 2048)
				return bearer(signedWith(other, issuer))
			},
			expectedStatus:       http.StatusUnauthorized,
			expectedCode:         "AUTH_001",
			expectedUpstreamHits: 0,
		},
		{
			name: "should return 401 when token issuer is wrong",
			headers: func(e *env) map[string]string {
				return bearer(signedWith(e.key, "evil"))
			},
			expectedStatus:       http.StatusUnauthorized,
			expectedCode:         "AUTH_001",
			expectedUpstreamHits: 0,
		},
		{
			name: "should return 401 when token uses alg none",
			headers: func(*env) map[string]string {
				return bearer("eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"`+resident+`"}`)) + ".")
			},
			expectedStatus:       http.StatusUnauthorized,
			expectedCode:         "AUTH_001",
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 401 when authorization scheme is not bearer",
			headers:              func(*env) map[string]string { return map[string]string{"Authorization": "Basic abc"} },
			expectedStatus:       http.StatusUnauthorized,
			expectedCode:         "AUTH_001",
			expectedUpstreamHits: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)

			resp := e.do("GET", "/api/v1/notifications/users/me/notifications", tc.headers(e), "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedCode, errorCode(t, resp))
			_, hits := e.notif.Got()
			assert.Equal(t, tc.expectedUpstreamHits, hits)
		})
	}
}

func TestGateway_Routing(t *testing.T) {
	testCases := []struct {
		name string
		path string

		expectedStatus       int
		expectedUpstreamHits int
	}{
		{
			name:                 "should return 404 when requesting /api/v1/internal",
			path:                 "/api/v1/internal/users",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when requesting the internal membership endpoint",
			path:                 "/internal/users/" + resident + "/complexes/" + complexOne + "/role",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when internal is behind the notifications prefix",
			path:                 "/api/v1/notifications/internal/notifications",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when internal is percent-encoded",
			path:                 "/api/v1/notifications/%69nternal/notifications",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when dot-segments are percent-encoded",
			path:                 "/api/v1/notifications/x/%2e%2e/internal/notifications",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when slashes are percent-encoded",
			path:                 "/api/v1/notifications/x%2f..%2finternal/notifications",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when the route is unknown",
			path:                 "/api/v1/unknown",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when the prefix only partially matches a route",
			path:                 "/api/v1/accessories",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
		{
			name:                 "should return 404 when requesting the JWKS through the gateway",
			path:                 "/.well-known/jwks.json",
			expectedStatus:       http.StatusNotFound,
			expectedUpstreamHits: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)

			resp := e.do("POST", tc.path, bearer(e.token(resident, time.Now().Add(time.Hour))), "{}")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			_, authHits := e.auth.Got()
			_, caHits := e.ca.Got()
			_, notifHits := e.notif.Got()
			assert.Equal(t, tc.expectedUpstreamHits, authHits+caHits+notifHits)
		})
	}
}

func TestGateway_MembershipOutage(t *testing.T) {
	testCases := []struct {
		name           string
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "should return 503 SYS_005 when control-de-accesos is down",
			expectedStatus: http.StatusServiceUnavailable,
			expectedCode:   "SYS_005",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			e.caDown.Store(true)
			headers := with(bearer(e.token(resident, time.Now().Add(time.Hour))), "X-Complex-ID", complexOne)

			resp := e.do("GET", "/api/v1/notifications/users/me/notifications", headers, "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedCode, errorCode(t, resp))
			_, hits := e.notif.Got()
			assert.Zero(t, hits, "request must never be forwarded without a role")
		})
	}
}

func TestGateway_UserRateLimit(t *testing.T) {
	testCases := []struct {
		name            string
		limit           int
		expectedAllowed int
	}{
		{
			name:            "should return 429 with Retry-After when the per-user limit is 3 and a 4th request arrives",
			limit:           3,
			expectedAllowed: 3,
		},
		{
			name:            "should return 429 with Retry-After when the per-user limit is 1 and a 2nd request arrives",
			limit:           1,
			expectedAllowed: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t, func(c *config.Config) { c.UserRatePerMin = tc.limit })
			headers := bearer(e.token(resident, time.Now().Add(time.Hour)))

			for i := 0; i < tc.expectedAllowed; i++ {
				resp := e.do("GET", "/api/v1/units/x/access-grants", headers, "")
				require.Equal(t, http.StatusOK, resp.StatusCode, "request %d", i)
			}
			resp := e.do("GET", "/api/v1/units/x/access-grants", headers, "")

			assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
			assert.NotEmpty(t, resp.Header.Get("Retry-After"))
			assert.Equal(t, "SYS_004", errorCode(t, resp))
		})
	}
}

func TestGateway_PublicRoutes(t *testing.T) {
	testCases := []struct {
		name             string
		limit            int
		previousRequests int
		path             string
		headers          map[string]string
		expectedStatus   int
		expectedHeaders  map[string]string // cabeceras que recibe auth
	}{
		{
			name:           "should forward login without identity headers when client sends them",
			limit:          1000,
			path:           "/api/v1/auth/login",
			headers:        map[string]string{"X-User-ID": otherUser, "X-Complex-ID": complexOne},
			expectedStatus: http.StatusOK,
			expectedHeaders: map[string]string{
				"X-User-ID":        "",
				"X-Gateway-Secret": "",
				"X-Complex-ID":     "",
			},
		},
		{
			name:             "should return 429 when the per-IP public limit is exceeded",
			limit:            2,
			previousRequests: 2,
			path:             "/api/v1/auth/login",
			expectedStatus:   http.StatusTooManyRequests,
			expectedHeaders:  nil,
		},
		{
			name:            "should return 401 when logout-all is requested without a token",
			limit:           1000,
			path:            "/api/v1/auth/logout-all",
			expectedStatus:  http.StatusUnauthorized,
			expectedHeaders: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t, func(c *config.Config) { c.PublicRatePerMin = tc.limit })
			for i := 0; i < tc.previousRequests; i++ {
				e.do("POST", "/api/v1/auth/refresh", nil, "{}")
			}

			resp := e.do("POST", tc.path, tc.headers, `{"email":"a@b.c"}`)

			require.Equal(t, tc.expectedStatus, resp.StatusCode)
			if tc.expectedHeaders == nil {
				return
			}
			got, _ := e.auth.Got()
			assert.Equal(t, tc.path, got.URL.Path)
			for header, expected := range tc.expectedHeaders {
				assert.Equal(t, expected, got.Header.Get(header), header)
			}
		})
	}
}

func TestGateway_TenantSigning(t *testing.T) {
	testCases := []struct {
		name string

		expectedTenant        string
		expectedGatewaySecret string
	}{
		{
			name:                  "should sign the validated complex as tenant context when client sends a different X-Tenant-ID",
			expectedTenant:        complexOne,
			expectedGatewaySecret: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			token := e.token(resident, time.Now().Add(time.Hour))
			headers := with(bearer(token), "X-Complex-ID", complexOne, "X-Tenant-ID", complexTwo)

			e.do("GET", "/api/v1/users/me", headers, "")

			got, _ := e.auth.Got()
			timestamp := got.Header.Get(HeaderTenantTimestamp)
			assert.Equal(t, tc.expectedTenant, got.Header.Get(HeaderTenantID))
			assert.Equal(t, SignTenant(tenantKey, resident, complexOne, timestamp), got.Header.Get(HeaderTenantSignature))
			assert.Equal(t, "Bearer "+token, got.Header.Get("Authorization"), "auth needs the bearer token to identify the caller")
			assert.Equal(t, tc.expectedGatewaySecret, got.Header.Get("X-Gateway-Secret"))
		})
	}
}

func TestGateway_NotificacionesProxy(t *testing.T) {
	testCases := []struct {
		name           string
		expectedPath   string
		expectedQuery  string
		expectedSecret string
	}{
		{
			name:           "should strip the notifications prefix and keep query and secret when forwarding",
			expectedPath:   "/notifications/abc/read",
			expectedQuery:  "x=1",
			expectedSecret: notifSecret,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			headers := with(bearer(e.token(resident, time.Now().Add(time.Hour))), "X-Complex-ID", complexOne)

			resp := e.do("PATCH", "/api/v1/notifications/notifications/abc/read?x=1", headers, "")

			require.Equal(t, http.StatusOK, resp.StatusCode)
			got, _ := e.notif.Got()
			assert.Equal(t, tc.expectedPath, got.URL.Path)
			assert.Equal(t, tc.expectedQuery, got.URL.RawQuery)
			assert.Equal(t, tc.expectedSecret, got.Header.Get("X-Gateway-Secret"))
		})
	}
}

func TestGateway_BodyLimit(t *testing.T) {
	testCases := []struct {
		name           string
		body           string
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "should return 413 SYS_003 when body exceeds the limit",
			body:           strings.Repeat("x", 2<<10),
			expectedStatus: http.StatusRequestEntityTooLarge,
			expectedCode:   "SYS_003",
		},
		{
			name:           "should forward the request when body is within the limit",
			body:           "{}",
			expectedStatus: http.StatusOK,
			expectedCode:   "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)

			resp := e.do("POST", "/api/v1/access-grants", bearer(e.token(resident, time.Now().Add(time.Hour))), tc.body)

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			if tc.expectedCode != "" {
				assert.Equal(t, tc.expectedCode, errorCode(t, resp))
			}
		})
	}
}

func TestGateway_DevTokens(t *testing.T) {
	disableDev := func(c *config.Config) { c.DevHS256Secret, c.ExposeDevRoutes = "", false }
	testCases := []struct {
		name           string
		mutate         func(*config.Config)
		path           string
		useDevToken    bool
		expectedStatus int
		expectedRole   string
	}{
		{
			name:           "should accept the HS256 dev token when dev mode is enabled",
			path:           "/api/v1/access/qr-codes",
			useDevToken:    true,
			expectedStatus: http.StatusOK,
			expectedRole:   "RESIDENT",
		},
		{
			name:           "should serve dev routes when they are exposed",
			path:           "/api/v1/dev/users",
			expectedStatus: http.StatusOK,
			expectedRole:   "",
		},
		{
			name:           "should return 401 when an HS256 token is used without DEV_HS256_SECRET",
			mutate:         disableDev,
			path:           "/api/v1/access/qr-codes",
			useDevToken:    true,
			expectedStatus: http.StatusUnauthorized,
			expectedRole:   "",
		},
		{
			name:           "should return 404 when dev routes are not exposed",
			mutate:         disableDev,
			path:           "/api/v1/dev/users",
			expectedStatus: http.StatusNotFound,
			expectedRole:   "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var opts []func(*config.Config)
			if tc.mutate != nil {
				opts = append(opts, tc.mutate)
			}
			e := setup(t, opts...)
			var headers map[string]string
			if tc.useDevToken {
				dev := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"user_id": resident, "role": "ADMIN", "complex_id": complexTwo, "exp": time.Now().Add(time.Hour).Unix()})
				raw, err := dev.SignedString([]byte(devSecret))
				require.NoError(t, err)
				headers = with(bearer(raw), "X-Complex-ID", complexOne)
			}

			resp := e.do("GET", tc.path, headers, "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			if tc.expectedRole != "" {
				got, _ := e.ca.Got()
				assert.Equal(t, tc.expectedRole, got.Header.Get("X-Complex-Role"), "role claim of the dev token must not be trusted")
			}
		})
	}
}

func TestGateway_CORS(t *testing.T) {
	testCases := []struct {
		name                 string
		method               string
		origin               string
		authenticated        bool
		expectedStatus       int
		expectedAllowOrigins []string
		expectedAllowHeader  string
	}{
		{
			name:                 "should answer the preflight with the origin when origin is allowed",
			method:               "OPTIONS",
			origin:               "http://localhost:3000",
			expectedStatus:       http.StatusNoContent,
			expectedAllowOrigins: []string{"http://localhost:3000"},
			expectedAllowHeader:  "X-Complex-ID",
		},
		{
			name:                 "should not set CORS headers when origin is not allowed",
			method:               "OPTIONS",
			origin:               "https://evil.example",
			expectedStatus:       http.StatusNoContent,
			expectedAllowOrigins: nil,
			expectedAllowHeader:  "",
		},
		{
			name:                 "should set a single allow-origin header when upstream also sends one",
			method:               "GET",
			origin:               "http://localhost:3000",
			authenticated:        true,
			expectedStatus:       http.StatusOK,
			expectedAllowOrigins: []string{"http://localhost:3000"},
			expectedAllowHeader:  "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			headers := map[string]string{"Origin": tc.origin}
			if tc.method == "OPTIONS" {
				headers["Access-Control-Request-Method"] = "POST"
			}
			if tc.authenticated {
				headers = with(bearer(e.token(resident, time.Now().Add(time.Hour))), "Origin", tc.origin)
			}

			resp := e.do(tc.method, "/api/v1/access/qr-codes", headers, "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedAllowOrigins, resp.Header.Values("Access-Control-Allow-Origin"))
			assert.Contains(t, resp.Header.Get("Access-Control-Allow-Headers"), tc.expectedAllowHeader)
		})
	}
}

func TestGateway_UpstreamDown(t *testing.T) {
	testCases := []struct {
		name           string
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "should return 503 SYS_005 when the notifications service is down",
			expectedStatus: http.StatusServiceUnavailable,
			expectedCode:   "SYS_005",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			e.notif.Close()

			resp := e.do("GET", "/api/v1/notifications/me/devices", bearer(e.token(resident, time.Now().Add(time.Hour))), "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedCode, errorCode(t, resp))
		})
	}
}

func TestGateway_RequestID(t *testing.T) {
	testCases := []struct {
		name             string
		path             string
		authenticated    bool
		requestID        string
		expectedRequest  string
		expectedUpstream bool
	}{
		{
			name:             "should propagate the client request id when it is valid",
			path:             "/api/v1/me/memberships",
			authenticated:    true,
			requestID:        "abc-123",
			expectedRequest:  "abc-123",
			expectedUpstream: true,
		},
		{
			name:             "should generate a new request id when the client one is invalid",
			path:             "/healthz",
			requestID:        "bad id with spaces",
			expectedRequest:  "",
			expectedUpstream: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			headers := map[string]string{}
			if tc.authenticated {
				headers = bearer(e.token(resident, time.Now().Add(time.Hour)))
				headers["X-Correlation-ID"] = "spoof"
			}
			headers["X-Request-ID"] = tc.requestID

			resp := e.do("GET", tc.path, headers, "")

			if tc.expectedRequest != "" {
				assert.Equal(t, tc.expectedRequest, resp.Header.Get("X-Request-ID"))
			} else {
				assert.NotEmpty(t, resp.Header.Get("X-Request-ID"))
				assert.NotEqual(t, tc.requestID, resp.Header.Get("X-Request-ID"))
			}
			if tc.expectedUpstream {
				got, _ := e.ca.Got()
				assert.Equal(t, tc.expectedRequest, got.Header.Get("X-Request-ID"))
				assert.Equal(t, tc.expectedRequest, got.Header.Get("X-Correlation-ID"))
			}
		})
	}
}

func TestGateway_SessionRevocation(t *testing.T) {
	testCases := []struct {
		name           string
		sid            string
		revoked        []string
		revocationErr  error
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "should return 200 when the session is live",
			sid:            "live",
			expectedStatus: http.StatusOK,
			expectedCode:   "",
		},
		{
			name:           "should return 401 AUTH_001 when the session was revoked",
			sid:            "gone",
			revoked:        []string{"gone"},
			expectedStatus: http.StatusUnauthorized,
			expectedCode:   "AUTH_001",
		},
		{
			name:           "should return 401 when the token has no sid",
			sid:            "",
			expectedStatus: http.StatusUnauthorized,
			expectedCode:   "",
		},
		{
			name:           "should fail open when the revocation store is down",
			sid:            "live",
			revocationErr:  errors.New("redis down"),
			expectedStatus: http.StatusOK,
			expectedCode:   "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			for _, sid := range tc.revoked {
				e.revoke.Sessions[sid] = true
			}
			e.revoke.Err = tc.revocationErr
			token := e.tokenWithSID(resident, tc.sid, time.Now().Add(time.Hour))

			resp := e.do("GET", "/api/v1/me/memberships", bearer(token), "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			if tc.expectedCode != "" {
				assert.Equal(t, tc.expectedCode, errorCode(t, resp))
			}
		})
	}
}

const (
	issuer      = "http://auth:8081"
	audience    = "superapp-api"
	kid         = "test-key"
	resident    = "10000000-0000-0000-0000-000000000001"
	otherUser   = "10000000-0000-0000-0000-000000000002"
	complexOne  = "00000000-0000-0000-0000-000000000001"
	complexTwo  = "00000000-0000-0000-0000-000000000002"
	devSecret   = "dev-hs256-secret-for-tests"
	tenantKey   = "0123456789abcdef0123456789abcdef"
	caSecret    = "ca-gateway-secret"
	notifSecret = "notif-gateway-secret"
)

type env struct {
	t      *testing.T
	key    *rsa.PrivateKey
	gw     *Gateway
	srv    *httptest.Server
	auth   *spy.Upstream
	ca     *spy.Upstream
	notif  *spy.Upstream
	caDown atomic.Bool
	revoke *fake.Revocations
}

func setup(t *testing.T, mutate ...func(*config.Config)) *env {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	e := &env{t: t, key: key, auth: spy.NewUpstream(t), ca: spy.NewUpstream(t), notif: spy.NewUpstream(t), revoke: fake.NewRevocations()}

	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(jwks.Close)

	// Memberships: resident is RESIDENT of complexOne only.
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.caDown.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		if r.Header.Get("X-Internal-Secret") != "internal" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/internal/users/"+resident+"/complexes/"+complexOne+"/role" {
			_, _ = w.Write([]byte(`{"success":true,"data":{"role":"RESIDENT"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(internal.Close)

	cfg := config.Config{
		Env:                "development",
		Auth:               config.Upstream{URL: testutil.MustParseURL(e.auth.URL)},
		ControlDeAccesos:   config.Upstream{URL: testutil.MustParseURL(e.ca.URL), Secret: caSecret},
		Notificaciones:     config.Upstream{URL: testutil.MustParseURL(e.notif.URL), Secret: notifSecret},
		AuthJWKSURL:        jwks.URL,
		AuthIssuer:         issuer,
		AuthAudience:       audience,
		AuthTenantSecret:   tenantKey,
		InternalSecret:     "internal",
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		DevHS256Secret:     devSecret,
		ExposeDevRoutes:    true,
		PublicRatePerMin:   1000,
		UserRatePerMin:     1000,
		MaxBodyBytes:       1 << 10,
		UpstreamTimeout:    5 * time.Second,
		RoleCacheTTL:       time.Minute,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	verifier := authn.NewVerifier(authn.Config{JWKSURL: cfg.AuthJWKSURL, Issuer: issuer, Audience: audience, DevHS256Secret: cfg.DevHS256Secret})
	// The real resolver, pointed at the fake internal endpoint. The cache is
	// disabled (1ns TTL) so "control-de-accesos down" is observable at once.
	roles := membership.NewResolver(testutil.MustParseURL(internal.URL), "internal", time.Nanosecond, nil)
	e.gw = New(cfg, verifier, roles, e.revoke, ratelimit.NewMemory(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.srv = httptest.NewServer(e.gw)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) token(sub string, exp time.Time) string { return e.tokenWithSID(sub, "s1", exp) }

func (e *env) tokenWithSID(sub, sid string, exp time.Time) string {
	claims := jwt.MapClaims{
		"iss": issuer, "aud": []string{audience}, "sub": sub,
		"iat": time.Now().Unix(), "exp": exp.Unix(),
	}
	if sid != "" {
		claims["sid"] = sid
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	raw, err := tok.SignedString(e.key)
	require.NoError(e.t, err)
	return raw
}

func (e *env) do(method, path string, headers map[string]string, body string) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	require.NoError(e.t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(e.t, err)
	e.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func errorCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	var body struct {
		Success bool
		Error   struct{ Code string }
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body), "decode error body")
	require.False(t, body.Success, "error response with success=true")
	return body.Error.Code
}

func bearer(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

func with(h map[string]string, kv ...string) map[string]string {
	for i := 0; i+1 < len(kv); i += 2 {
		h[kv[i]] = kv[i+1]
	}
	return h
}

// signedWith signs an otherwise valid RS256 token with the given key and issuer.
func signedWith(key *rsa.PrivateKey, iss string) string {
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": iss, "aud": audience, "sub": resident, "exp": time.Now().Add(time.Hour).Unix()})
	tok.Header["kid"] = kid
	raw, _ := tok.SignedString(key)
	return raw
}
