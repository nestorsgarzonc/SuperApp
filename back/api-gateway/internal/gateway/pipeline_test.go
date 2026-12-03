package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/authn"
	"superapp/api-gateway/internal/config"
	"superapp/api-gateway/internal/testdoubles/spy"
	"superapp/api-gateway/internal/testdoubles/stub"
	"superapp/api-gateway/internal/testutil"
)

const goodToken = "good-token"

var fixedNow = time.Unix(1_800_000_000, 0)

func TestServeHTTP_SpoofedHeaders_PL01(t *testing.T) {
	testCases := []struct {
		name   string
		header string

		expectedStatus          int
		expectedForwardedCustom string
	}{
		{
			name:                    "should drop the client value when the request spoofs X-User-ID",
			header:                  "X-User-ID",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs x-user-id",
			header:                  "x-user-id",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Complex-Role",
			header:                  "X-Complex-Role",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Tenant-ID",
			header:                  "X-Tenant-ID",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Correlation-ID",
			header:                  "X-Correlation-ID",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Gateway-Secret",
			header:                  "X-Gateway-Secret",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Gateway-Signature",
			header:                  "X-Gateway-Signature",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Gateway-Timestamp",
			header:                  "X-Gateway-Timestamp",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs x-gateway-anything",
			header:                  "x-gateway-anything",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Internal-Secret",
			header:                  "X-Internal-Secret",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Internal-Whatever",
			header:                  "X-Internal-Whatever",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Forwarded-Host",
			header:                  "X-Forwarded-Host",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Forwarded-Prefix",
			header:                  "X-Forwarded-Prefix",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs Forwarded",
			header:                  "Forwarded",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs X-Real-Ip",
			header:                  "X-Real-Ip",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
		{
			name:                    "should drop the client value when the request spoofs True-Client-Ip",
			header:                  "True-Client-Ip",
			expectedStatus:          http.StatusOK,
			expectedForwardedCustom: "keep",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)

			resp := p.do("GET", "/api/v1/access/qr-codes", authed(tc.header, "forged", "Accept", "application/json", "X-Custom", "keep"), "")

			require.Equal(t, tc.expectedStatus, resp.StatusCode)
			got, _ := p.ca.Got()
			assert.NotEqual(t, "forged", got.Header.Get(tc.header))
			assert.Equal(t, tc.expectedForwardedCustom, got.Header.Get("X-Custom"))
			assert.Equal(t, "application/json", got.Header.Get("Accept"))
		})
	}
}

func TestServeHTTP_BadAuthorization_PL02(t *testing.T) {
	testCases := []struct {
		name                  string
		authorization         string
		expectedVerifications int
	}{
		{
			name:                  "should return 401 without verifying when there is no Authorization header",
			authorization:         "",
			expectedVerifications: 0,
		},
		{
			name:                  "should return 401 without verifying when the scheme is Basic",
			authorization:         "Basic abc",
			expectedVerifications: 0,
		},
		{
			name:                  "should return 401 without verifying when Bearer has no token",
			authorization:         "Bearer ",
			expectedVerifications: 0,
		},
		{
			name:                  "should return 401 without verifying when Bearer only has spaces",
			authorization:         "Bearer    ",
			expectedVerifications: 0,
		},
		{
			name:                  "should return 401 without verifying when Bearer has no space",
			authorization:         "Bearer" + goodToken,
			expectedVerifications: 0,
		},
		{
			name:                  "should return 401 after verifying when the token is invalid",
			authorization:         "Bearer otro",
			expectedVerifications: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			headers := map[string]string{"X-Complex-ID": complexOne}
			if tc.authorization != "" {
				headers["Authorization"] = tc.authorization
			}

			resp := p.do("GET", "/api/v1/access/qr-codes", headers, "")

			assertResponse(t, resp, http.StatusUnauthorized, "AUTH_001")
			assert.Len(t, p.verifier.Tokens, tc.expectedVerifications)
			assert.Empty(t, p.roles.Lookups)
			assert.Empty(t, p.revoked.Sessions)
			assert.Empty(t, p.limiter.Keys)
			assert.Zero(t, p.hits())
		})
	}
}

func TestServeHTTP_TokenTrimming_PL02(t *testing.T) {
	testCases := []struct {
		name          string
		authorization string
		expectedToken string
	}{
		{
			name:          "should trim the spaces around the token when the header pads it",
			authorization: "Bearer   " + goodToken + "  ",
			expectedToken: goodToken,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)

			resp := p.do("GET", "/api/v1/access/qr-codes", map[string]string{"Authorization": tc.authorization}, "")

			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, []string{tc.expectedToken}, p.verifier.Tokens)
		})
	}
}

func TestServeHTTP_Revocation_PL03(t *testing.T) {
	testCases := []struct {
		name             string
		setup            func(p *pipe)
		expectedStatus   int
		expectedLookups  []string
		expectedWarnings int
		expectedHits     int
	}{
		{
			name:             "should return 401 without calling the service when the session is revoked",
			setup:            func(p *pipe) { p.revoked.IsRevoked = true },
			expectedStatus:   401,
			expectedLookups:  []string{"s1"},
			expectedWarnings: 0,
			expectedHits:     0,
		},
		{
			name:             "should forward the request when the session is live",
			setup:            func(p *pipe) {},
			expectedStatus:   200,
			expectedLookups:  []string{"s1"},
			expectedHits:     1,
			expectedWarnings: 0,
		},
		{
			name:             "should allow the request and warn when redis fails",
			setup:            func(p *pipe) { p.revoked.Err = errors.New("redis down") },
			expectedStatus:   200,
			expectedLookups:  []string{"s1"},
			expectedWarnings: 1,
			expectedHits:     1,
		},
		{
			name:             "should not check revocation when a dev token has no sid",
			setup:            func(p *pipe) { p.verifier.Identity = authn.Identity{UserID: resident, DevToken: true} },
			expectedStatus:   200,
			expectedHits:     1,
			expectedLookups:  nil,
			expectedWarnings: 0,
		},
		{
			name:             "should not check revocation when there is no redis",
			setup:            func(p *pipe) { p.gw.revoked = nil },
			expectedStatus:   200,
			expectedHits:     1,
			expectedLookups:  nil,
			expectedWarnings: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			tc.setup(p)

			resp := p.do("GET", "/api/v1/me/memberships", authed(), "")

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedLookups, p.revoked.Sessions)
			assert.Len(t, p.log.Find("revocation check unavailable, allowing token"), tc.expectedWarnings)
			assert.Equal(t, tc.expectedHits, p.hits())
		})
	}
}

func TestServeHTTP_RateLimitKey_PL04(t *testing.T) {
	testCases := []struct {
		name           string
		method         string
		path           string
		headers        map[string]string
		trustForwarded bool
		expectedKeys   []string
		expectedLimits []int
	}{
		{
			name:           "should limit by ip with the public limit when the route is public",
			method:         "POST",
			path:           "/api/v1/auth/login",
			expectedKeys:   []string{"ip:127.0.0.1"},
			expectedLimits: []int{10},
		},
		{
			name:           "should limit by user with the user limit when the route is authenticated",
			method:         "GET",
			path:           "/api/v1/me/memberships",
			headers:        authed(),
			expectedKeys:   []string{"user:" + resident},
			expectedLimits: []int{300},
		},
		{
			name:           "should limit by the real ip when it comes through a trusted proxy",
			method:         "POST",
			path:           "/api/v1/auth/login",
			headers:        map[string]string{"X-Forwarded-For": "6.6.6.6, 9.9.9.9"},
			trustForwarded: true,
			expectedKeys:   []string{"ip:9.9.9.9"},
			expectedLimits: []int{10},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t, func(c *config.Config) { c.TrustForwardedFor = tc.trustForwarded })

			p.do(tc.method, tc.path, tc.headers, "{}")

			assert.Equal(t, tc.expectedKeys, p.limiter.Keys)
			assert.Equal(t, tc.expectedLimits, p.limiter.Limits)
		})
	}
}

func TestServeHTTP_RateLimitDecision_PL04(t *testing.T) {
	testCases := []struct {
		name               string
		method             string
		path               string
		headers            map[string]string
		deny               bool
		retry              time.Duration
		limiterErr         error
		expectedStatus     int
		expectedCode       string
		expectedRetryAfter string
		expectedWarnings   int
		expectedHits       int
	}{
		{
			name:               "should return 429 with Retry-After without querying roles when an authenticated route is limited",
			method:             "GET",
			path:               "/api/v1/access/qr-codes",
			headers:            authed("X-Complex-ID", complexOne),
			deny:               true,
			retry:              42 * time.Second,
			expectedStatus:     429,
			expectedCode:       "SYS_004",
			expectedRetryAfter: "42",
			expectedWarnings:   0,
			expectedHits:       0,
		},
		{
			name:               "should return 429 without calling the service when a public route is limited",
			method:             "POST",
			path:               "/api/v1/auth/login",
			deny:               true,
			expectedStatus:     429,
			expectedCode:       "SYS_004",
			expectedRetryAfter: "1",
			expectedWarnings:   0,
			expectedHits:       0,
		},
		{
			name:               "should allow the request and warn when the limiter fails",
			method:             "GET",
			path:               "/api/v1/me/memberships",
			headers:            authed(),
			limiterErr:         errors.New("redis down"),
			expectedStatus:     200,
			expectedWarnings:   1,
			expectedHits:       1,
			expectedCode:       "",
			expectedRetryAfter: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			p.limiter.Deny, p.limiter.Retry, p.limiter.Err = tc.deny, tc.retry, tc.limiterErr

			resp := p.do(tc.method, tc.path, tc.headers, "{}")

			assertResponse(t, resp, tc.expectedStatus, tc.expectedCode)
			if tc.expectedRetryAfter != "" {
				assert.NotEmpty(t, resp.Header.Get("Retry-After"))
			}
			if tc.retry > 0 {
				assert.Equal(t, tc.expectedRetryAfter, resp.Header.Get("Retry-After"))
			}
			assert.Empty(t, p.roles.Lookups)
			assert.Len(t, p.log.Find("rate limiter unavailable, allowing request"), tc.expectedWarnings)
			assert.Equal(t, tc.expectedHits, p.hits())
		})
	}
}

func TestServeHTTP_ComplexAndRole_PL05(t *testing.T) {
	testCases := []struct {
		name            string
		complexHeader   string
		rolesErr        error
		notMember       bool
		expectedStatus  int
		expectedCode    string
		expectedLookups []string
		expectedComplex string
		expectedRole    string
		expectedHits    int
	}{
		{
			name:            "should not query the role when there is no complex",
			complexHeader:   "",
			expectedStatus:  200,
			expectedHits:    1,
			expectedCode:    "",
			expectedLookups: nil,
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should not query the role when the complex is only spaces",
			complexHeader:   "   ",
			expectedStatus:  200,
			expectedHits:    1,
			expectedCode:    "",
			expectedLookups: nil,
			expectedComplex: "",
			expectedRole:    "",
		},
		{
			name:            "should normalize the complex when it is uppercase",
			complexHeader:   strings.ToUpper(complexOne),
			expectedStatus:  200,
			expectedLookups: []string{resident + "|" + complexOne},
			expectedComplex: complexOne,
			expectedRole:    "RESIDENT",
			expectedHits:    1,
			expectedCode:    "",
		},
		{
			name:            "should normalize the complex when it has braces",
			complexHeader:   "{" + complexOne + "}",
			expectedStatus:  200,
			expectedLookups: []string{resident + "|" + complexOne},
			expectedComplex: complexOne,
			expectedRole:    "RESIDENT",
			expectedHits:    1,
			expectedCode:    "",
		},
		{
			name:            "should normalize the complex when it has spaces around",
			complexHeader:   "  " + complexOne + " ",
			expectedStatus:  200,
			expectedLookups: []string{resident + "|" + complexOne},
			expectedComplex: complexOne,
			expectedRole:    "RESIDENT",
			expectedHits:    1,
			expectedCode:    "",
		},
		{
			name:            "should return 422 when the complex is plain text",
			complexHeader:   "nope",
			expectedStatus:  422,
			expectedCode:    "VAL_004",
			expectedLookups: nil,
			expectedComplex: "",
			expectedRole:    "",
			expectedHits:    0,
		},
		{
			name:            "should return 422 when the complex uuid is short",
			complexHeader:   complexOne[:35],
			expectedStatus:  422,
			expectedCode:    "VAL_004",
			expectedLookups: nil,
			expectedComplex: "",
			expectedRole:    "",
			expectedHits:    0,
		},
		{
			name:            "should return 422 when the complex carries an injection",
			complexHeader:   complexOne + ",x",
			expectedStatus:  422,
			expectedCode:    "VAL_004",
			expectedLookups: nil,
			expectedComplex: "",
			expectedRole:    "",
			expectedHits:    0,
		},
		{
			name:            "should return 503 without forwarding when the memberships service is down",
			complexHeader:   complexOne,
			rolesErr:        errors.New("down"),
			expectedStatus:  503,
			expectedCode:    "SYS_005",
			expectedLookups: []string{resident + "|" + complexOne},
			expectedComplex: "",
			expectedRole:    "",
			expectedHits:    0,
		},
		{
			name:            "should return 403 without forwarding when the user is not a member",
			complexHeader:   complexOne,
			notMember:       true,
			expectedStatus:  403,
			expectedCode:    "PERM_003",
			expectedLookups: []string{resident + "|" + complexOne},
			expectedComplex: "",
			expectedRole:    "",
			expectedHits:    0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			p.roles.Err = tc.rolesErr
			p.roles.Member = !tc.notMember
			headers := authed()
			if tc.complexHeader != "" {
				headers["X-Complex-ID"] = tc.complexHeader
			}

			resp := p.do("GET", "/api/v1/access/qr-codes", headers, "")

			assertResponse(t, resp, tc.expectedStatus, tc.expectedCode)
			assert.Equal(t, tc.expectedLookups, p.roles.Lookups)
			assert.Equal(t, tc.expectedHits, p.hits())
			if tc.expectedHits == 0 {
				return
			}
			got, _ := p.ca.Got()
			assert.Equal(t, tc.expectedComplex, got.Header.Get("X-Complex-ID"))
			assert.Equal(t, tc.expectedRole, got.Header.Get("X-Complex-Role"))
		})
	}
}

func TestServeHTTP_TrustedIdentity_PL06(t *testing.T) {
	testCases := []struct {
		name           string
		path           string
		upstream       func(p *pipe) *spy.Upstream
		expectedSecret string
	}{
		{
			name:           "should send the user id and its own secret when forwarding to control-de-accesos",
			path:           "/api/v1/access/qr-codes",
			upstream:       func(p *pipe) *spy.Upstream { return p.ca },
			expectedSecret: caSecret,
		},
		{
			name:           "should send the user id and its own secret when forwarding to notificaciones",
			path:           "/api/v1/notifications/me/devices",
			upstream:       func(p *pipe) *spy.Upstream { return p.notif },
			expectedSecret: notifSecret,
		},
		{
			name:           "should send the user id without a gateway secret when forwarding to auth",
			path:           "/api/v1/users/me",
			upstream:       func(p *pipe) *spy.Upstream { return p.auth },
			expectedSecret: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)

			p.do("GET", tc.path, authed(), "")

			got, hits := tc.upstream(p).Got()
			require.Equal(t, 1, hits)
			assert.Equal(t, resident, got.Header.Get("X-User-ID"))
			assert.Equal(t, tc.expectedSecret, got.Header.Get("X-Gateway-Secret"))
		})
	}
}

func TestServeHTTP_SignedTenant_PL07(t *testing.T) {
	testCases := []struct {
		name           string
		path           string
		withComplex    bool
		secret         string
		upstream       func(p *pipe) *spy.Upstream
		expectedSigned bool
	}{
		{
			name:           "should sign the tenant when the route is auth with a complex and a secret",
			path:           "/api/v1/users/me",
			withComplex:    true,
			secret:         tenantKey,
			upstream:       func(p *pipe) *spy.Upstream { return p.auth },
			expectedSigned: true,
		},
		{
			name:           "should not send tenant headers when auth has no complex",
			path:           "/api/v1/users/me",
			secret:         tenantKey,
			upstream:       func(p *pipe) *spy.Upstream { return p.auth },
			expectedSigned: false,
		},
		{
			name:           "should not send tenant headers when there is no tenant secret",
			path:           "/api/v1/users/me",
			withComplex:    true,
			upstream:       func(p *pipe) *spy.Upstream { return p.auth },
			expectedSigned: false,
		},
		{
			name:           "should not send tenant headers when the route is control-de-accesos",
			path:           "/api/v1/access/qr-codes",
			withComplex:    true,
			secret:         tenantKey,
			upstream:       func(p *pipe) *spy.Upstream { return p.ca },
			expectedSigned: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t, func(cfg *config.Config) { cfg.AuthTenantSecret = tc.secret })
			headers := authed()
			if tc.withComplex {
				headers["X-Complex-ID"] = complexOne
			}

			resp := p.do("GET", tc.path, headers, "")

			require.Equal(t, http.StatusOK, resp.StatusCode)
			got, _ := tc.upstream(p).Got()
			if !tc.expectedSigned {
				assert.Empty(t, got.Header.Get(HeaderTenantID))
				assert.Empty(t, got.Header.Get(HeaderTenantTimestamp))
				assert.Empty(t, got.Header.Get(HeaderTenantSignature))
				return
			}
			const timestamp = "1800000000"
			assert.Equal(t, complexOne, got.Header.Get(HeaderTenantID))
			assert.Equal(t, timestamp, got.Header.Get(HeaderTenantTimestamp))
			assert.Equal(t, SignTenant(tenantKey, resident, complexOne, timestamp), got.Header.Get(HeaderTenantSignature))
		})
	}
}

func TestServeHTTP_PublicRoute_PL08(t *testing.T) {
	testCases := []struct {
		name    string
		headers map[string]string

		expectedStatus        int
		expectedUserID        string
		expectedComplexID     string
		expectedGatewaySecret string
		expectedVerifications int
	}{
		{
			name:                  "should forward without verifying nor sending identity when a public route carries a bad token",
			headers:               map[string]string{"Authorization": "Bearer basura", "X-Complex-ID": complexOne, "X-User-ID": otherUser},
			expectedStatus:        http.StatusOK,
			expectedUserID:        "",
			expectedComplexID:     "",
			expectedGatewaySecret: "",
			expectedVerifications: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)

			resp := p.do("POST", "/api/v1/auth/login", tc.headers, "{}")

			require.Equal(t, tc.expectedStatus, resp.StatusCode)
			got, _ := p.auth.Got()
			assert.Len(t, p.verifier.Tokens, tc.expectedVerifications)
			assert.Equal(t, tc.expectedUserID, got.Header.Get("X-User-ID"))
			assert.Equal(t, tc.expectedComplexID, got.Header.Get("X-Complex-ID"))
			assert.Equal(t, tc.expectedGatewaySecret, got.Header.Get("X-Gateway-Secret"))
			assert.Empty(t, got.Header.Get(HeaderTenantID))
		})
	}
}

func TestServeHTTP_BodySize_PL09(t *testing.T) {
	testCases := []struct {
		name           string
		size           int
		chunked        bool
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "should forward the request when the body has 100 bytes",
			size:           100,
			expectedStatus: 200,
			expectedCode:   "",
		},
		{
			name:           "should return 413 when the body has 101 bytes with Content-Length",
			size:           101,
			expectedStatus: 413,
			expectedCode:   "SYS_003",
		},
		{
			name:           "should return 413 when the body has 101 bytes without Content-Length",
			size:           101,
			chunked:        true,
			expectedStatus: 413,
			expectedCode:   "SYS_003",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			req, err := http.NewRequest("POST", p.srv.URL+"/api/v1/access-grants", strings.NewReader(strings.Repeat("x", tc.size)))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+goodToken)
			if tc.chunked {
				req.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", tc.size)))
				req.ContentLength = -1
			}

			resp, err := http.DefaultClient.Do(req)

			require.NoError(t, err)
			defer resp.Body.Close()
			assertResponse(t, resp, tc.expectedStatus, tc.expectedCode)
			if tc.expectedStatus == http.StatusRequestEntityTooLarge && !tc.chunked {
				assert.Zero(t, p.hits())
				assert.Empty(t, p.verifier.Tokens)
			}
		})
	}
}

func TestServeHTTP_UpstreamFailure_PL10(t *testing.T) {
	testCases := []struct {
		name             string
		setup            func(t *testing.T) (func(*config.Config), func(p *pipe))
		expectedStatus   int
		expectedWarnings int
	}{
		{
			name: "should return 504 when the service exceeds the upstream timeout",
			setup: func(t *testing.T) (func(*config.Config), func(p *pipe)) {
				slow := stub.SlowServer(t, 2*time.Second)
				return func(c *config.Config) {
					c.UpstreamTimeout = 100 * time.Millisecond
					c.ControlDeAccesos.URL = testutil.MustParseURL(slow.URL)
				}, func(*pipe) {}
			},
			expectedStatus:   504,
			expectedWarnings: 1,
		},
		{
			name: "should return 503 and warn with the request id when the service is down",
			setup: func(t *testing.T) (func(*config.Config), func(p *pipe)) {
				return func(*config.Config) {}, func(p *pipe) { p.ca.Close() }
			},
			expectedStatus:   503,
			expectedWarnings: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mutate, breakUpstream := tc.setup(t)
			p := newPipe(t, mutate)
			breakUpstream(p)

			resp := p.do("GET", "/api/v1/access/qr-codes", authed("X-Request-ID", "req-1"), "")

			assertResponse(t, resp, tc.expectedStatus, "SYS_005")
			if tc.expectedStatus == http.StatusServiceUnavailable {
				warnings := p.log.Find("upstream unavailable")
				require.Len(t, warnings, tc.expectedWarnings)
				assert.Equal(t, "req-1", warnings[0]["request_id"])
			}
		})
	}
}

func TestServeHTTP_UpstreamResponse_PL11(t *testing.T) {
	testCases := []struct {
		name       string
		origin     string
		expectedIP string
	}{
		{
			name:       "should expose only the gateway request id and CORS and send the real ip when the service imposes its own",
			origin:     "http://localhost:3000",
			expectedIP: "127.0.0.1",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			echo := stub.EchoServer(t)
			p := newPipe(t, func(c *config.Config) { c.ControlDeAccesos.URL = testutil.MustParseURL(echo.URL) })

			resp := p.do("GET", "/api/v1/access/qr-codes", authed("Origin", tc.origin, "X-Request-ID", "req-7", "X-Forwarded-For", "6.6.6.6"), "")

			h := resp.Header
			assert.Equal(t, []string{"req-7"}, h.Values("X-Request-ID"))
			assert.Equal(t, []string{tc.origin}, h.Values("Access-Control-Allow-Origin"))
			assert.Empty(t, h.Get("Access-Control-Allow-Credentials"))
			assert.Empty(t, h.Get("X-Seen-Origin"))
			assert.Equal(t, tc.expectedIP, h.Get("X-Seen-XFF"))
			assert.Equal(t, tc.expectedIP, h.Get("X-Seen-Real"))
			assert.Equal(t, "http", h.Get("X-Seen-Proto"))
		})
	}
}

func TestServeHTTP_RequestID_PL12(t *testing.T) {
	testCases := []struct {
		name         string
		requestID    string
		expectedKept bool
	}{
		{
			name:         "should keep the request id when it has one character",
			requestID:    "a",
			expectedKept: true,
		},
		{
			name:         "should keep the request id when it has 128 characters",
			requestID:    strings.Repeat("a", 128),
			expectedKept: true,
		},
		{
			name:         "should keep the request id when it only has allowed characters",
			requestID:    "A-z_0.9:x",
			expectedKept: true,
		},
		{
			name:         "should replace the request id when it has 129 characters",
			requestID:    strings.Repeat("a", 129),
			expectedKept: false,
		},
		{
			name:         "should replace the request id when it has a space",
			requestID:    "a b",
			expectedKept: false,
		},
		{
			name:         "should replace the request id when it has a slash",
			requestID:    "a/b",
			expectedKept: false,
		},
		{
			name:         "should generate a request id when it is missing",
			requestID:    "",
			expectedKept: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			headers := authed()
			if tc.requestID != "" {
				headers["X-Request-ID"] = tc.requestID
			}

			resp := p.do("GET", "/api/v1/me/memberships", headers, "")

			got, _ := p.ca.Got()
			id := resp.Header.Get("X-Request-ID")
			if tc.expectedKept {
				assert.Equal(t, tc.requestID, id)
			} else {
				assert.NotEqual(t, tc.requestID, id)
				assert.Len(t, id, 36)
			}
			assert.Equal(t, id, got.Header.Get("X-Request-ID"))
			assert.Equal(t, id, got.Header.Get("X-Correlation-ID"))
		})
	}
}

func TestServeHTTP_Healthz_PL13(t *testing.T) {
	testCases := []struct {
		name           string
		path           string
		expectedStatus int
		expectedBody   string
	}{
		{
			name:           "should answer ok without verifying when the path is /healthz",
			path:           "/healthz",
			expectedStatus: 200,
			expectedBody:   `{"status":"ok"}`,
		},
		{
			name:           "should return 404 when the path is /healthz with a trailing slash",
			path:           "/healthz/",
			expectedStatus: 404,
			expectedBody:   "RES_001",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)

			resp := p.do("GET", tc.path, nil, "")

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Contains(t, string(body), tc.expectedBody)
			assert.Empty(t, p.verifier.Tokens)
			assert.Zero(t, p.hits())
		})
	}
}

func TestServeHTTP_CheckOrder_PL14(t *testing.T) {
	testCases := []struct {
		name           string
		path           string
		body           string
		expectedStatus int
	}{
		{
			name:           "should return 404 before verifying when the route is unknown",
			path:           "/api/v1/nope",
			expectedStatus: 404,
		},
		{
			name:           "should return 404 before verifying when the route is internal",
			path:           "/api/v1/notifications/internal/x",
			expectedStatus: 404,
		},
		{
			name:           "should return 404 before verifying when the path traverses",
			path:           "/api/v1/notifications/%2e%2e/internal",
			expectedStatus: 404,
		},
		{
			name:           "should return 413 before verifying when a large body has no token",
			path:           "/api/v1/access-grants",
			body:           strings.Repeat("x", 200),
			expectedStatus: 413,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)

			resp := p.do("POST", tc.path, nil, tc.body)

			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Empty(t, p.verifier.Tokens)
			assert.Zero(t, p.hits())
		})
	}
}

func TestServeHTTP_AccessLog_PL15(t *testing.T) {
	testCases := []struct {
		name           string
		notMember      bool
		requestID      string
		expectedStatus int64
	}{
		{
			name:           "should log one request line without the token when the request is forwarded",
			requestID:      "ok-1",
			expectedStatus: 200,
		},
		{
			name:           "should log one request line without the token when the request is denied",
			notMember:      true,
			requestID:      "deny-1",
			expectedStatus: 403,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPipe(t)
			p.roles.Member = !tc.notMember

			p.do("GET", "/api/v1/access/qr-codes", authed("X-Request-ID", tc.requestID, "X-Complex-ID", complexOne), "")

			lines := p.log.Find("request")
			require.Len(t, lines, 1)
			assert.Equal(t, tc.expectedStatus, lines[0]["status"])
			assert.Equal(t, tc.requestID, lines[0]["request_id"])
			assert.Equal(t, "control-de-accesos", lines[0]["route"])
			assert.Equal(t, resident, lines[0]["user_id"])
			assert.Equal(t, "GET", lines[0]["method"])
			for key, value := range lines[0] {
				assert.NotContains(t, fmt.Sprint(value), goodToken, "token leaked in %s", key)
			}
		})
	}
}

func TestServeHTTP_Streaming_PL16(t *testing.T) {
	testCases := []struct {
		name  string
		event string

		expectedReceived string
	}{
		{
			name:             "should deliver the first event before the service finishes when it streams",
			event:            "data: hola\n\n",
			expectedReceived: "data: hola\n\n",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sse := stub.SSEServer(t, tc.event)
			p := newPipe(t, func(c *config.Config) { c.Notificaciones.URL = testutil.MustParseURL(sse.URL) })

			resp := p.do("GET", "/api/v1/notifications/stream", authed(), "")

			got := make(chan string, 1)
			go func() {
				buf := make([]byte, len(tc.event))
				n, _ := io.ReadFull(resp.Body, buf)
				got <- string(buf[:n])
			}()
			select {
			case received := <-got:
				assert.Equal(t, tc.expectedReceived, received)
			case <-time.After(2 * time.Second):
				assert.Fail(t, "the event was held by the gateway")
			}
		})
	}
}

func TestServeHTTP_ClientGone_PL17(t *testing.T) {
	testCases := []struct {
		name             string
		expectedWarnings int
	}{
		{
			name:             "should not log the upstream as unavailable when the client cancels",
			expectedWarnings: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan struct{})
			hanging := stub.HangingServer(t, received)
			p := newPipe(t, func(c *config.Config) { c.ControlDeAccesos.URL = testutil.MustParseURL(hanging.URL) })
			ctx, cancel := context.WithCancel(context.Background())
			req, err := http.NewRequestWithContext(ctx, "GET", p.srv.URL+"/api/v1/access/qr-codes", nil)
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer "+goodToken)
			done := make(chan struct{})
			go func() {
				defer close(done)
				if resp, err := http.DefaultClient.Do(req); err == nil {
					resp.Body.Close()
				}
			}()
			<-received

			cancel()
			<-done

			require.Eventually(t, func() bool { return len(p.log.Find("request")) > 0 }, 2*time.Second, 5*time.Millisecond)
			assert.Len(t, p.log.Find("upstream unavailable"), tc.expectedWarnings)
		})
	}
}

func TestServeHTTP_UpstreamErrors_PL18(t *testing.T) {
	testCases := []struct {
		name   string
		status int

		expectedStatus int
		expectedBody   string
	}{
		{
			name:           "should pass the response through untouched when the service answers 400",
			status:         400,
			expectedStatus: 400,
			expectedBody:   `{"success":false,"error":{"code":"SVC_400","message":"del servicio"}}`,
		},
		{
			name:           "should pass the response through untouched when the service answers 404",
			status:         404,
			expectedStatus: 404,
			expectedBody:   `{"success":false,"error":{"code":"SVC_404","message":"del servicio"}}`,
		},
		{
			name:           "should pass the response through untouched when the service answers 409",
			status:         409,
			expectedStatus: 409,
			expectedBody:   `{"success":false,"error":{"code":"SVC_409","message":"del servicio"}}`,
		},
		{
			name:           "should pass the response through untouched when the service answers 500",
			status:         500,
			expectedStatus: 500,
			expectedBody:   `{"success":false,"error":{"code":"SVC_500","message":"del servicio"}}`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"success":false,"error":{"code":"SVC_%d","message":"del servicio"}}`, tc.status)
			service := stub.StatusServer(t, tc.status, "application/problem+json", body)
			p := newPipe(t, func(c *config.Config) { c.ControlDeAccesos.URL = testutil.MustParseURL(service.URL) })

			resp := p.do("POST", "/api/v1/access-grants", authed(), "{}")

			got, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedStatus, resp.StatusCode)
			assert.Equal(t, tc.expectedBody, string(got))
			assert.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))
			assert.Empty(t, p.log.Find("upstream unavailable"))
		})
	}
}

// pipe is a gateway wired only to doubles; the three upstreams are fake
// microservices (httptest) that record what they receive.
type pipe struct {
	t        *testing.T
	gw       *Gateway
	srv      *httptest.Server
	verifier *spy.Verifier
	roles    *spy.Roles
	revoked  *spy.Revocations
	limiter  *spy.Limiter
	log      *spy.Log
	auth     *spy.Upstream
	ca       *spy.Upstream
	notif    *spy.Upstream
}

func newPipe(t *testing.T, mutate ...func(*config.Config)) *pipe {
	t.Helper()
	p := &pipe{
		t:        t,
		verifier: &spy.Verifier{ValidToken: goodToken, Identity: authn.Identity{UserID: resident, SessionID: "s1"}},
		roles:    &spy.Roles{RoleName: "RESIDENT", Member: true},
		revoked:  &spy.Revocations{},
		limiter:  &spy.Limiter{},
		log:      &spy.Log{},
		auth:     spy.NewUpstream(t),
		ca:       spy.NewUpstream(t),
		notif:    spy.NewUpstream(t),
	}
	cfg := config.Config{
		Env:                "production",
		Auth:               config.Upstream{URL: testutil.MustParseURL(p.auth.URL)},
		ControlDeAccesos:   config.Upstream{URL: testutil.MustParseURL(p.ca.URL), Secret: caSecret},
		Notificaciones:     config.Upstream{URL: testutil.MustParseURL(p.notif.URL), Secret: notifSecret},
		AuthTenantSecret:   tenantKey,
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		PublicRatePerMin:   10,
		UserRatePerMin:     300,
		MaxBodyBytes:       100,
		UpstreamTimeout:    5 * time.Second,
	}
	for _, m := range mutate {
		m(&cfg)
	}
	p.gw = New(cfg, p.verifier, p.roles, p.revoked, p.limiter, slog.New(p.log))
	p.gw.now = func() time.Time { return fixedNow }
	p.srv = httptest.NewServer(p.gw)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pipe) do(method, path string, headers map[string]string, body string) *http.Response {
	p.t.Helper()
	req, err := http.NewRequest(method, p.srv.URL+path, strings.NewReader(body))
	require.NoError(p.t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(p.t, err)
	p.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func (p *pipe) hits() int {
	_, a := p.auth.Got()
	_, c := p.ca.Got()
	_, n := p.notif.Got()
	return a + c + n
}

func authed(kv ...string) map[string]string {
	return with(map[string]string{"Authorization": "Bearer " + goodToken}, kv...)
}

func assertResponse(t *testing.T, resp *http.Response, status int, code string) {
	t.Helper()
	require.Equal(t, status, resp.StatusCode)
	if code != "" {
		assert.Equal(t, code, errorCode(t, resp))
	}
}
