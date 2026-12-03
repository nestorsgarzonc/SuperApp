package c4tests

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	api "superapp/auth/internal"
	"superapp/auth/internal/core/domain"
	"superapp/auth/internal/core/usecases/authorization"
	shared "superapp/auth/internal/presentation/shared"
	"superapp/auth/internal/testdoubles/fake"
	"superapp/auth/internal/testdoubles/stub"
	"superapp/auth/internal/testutil"
)

const (
	callerID = "00000000-0000-4000-8000-000000000001"
	targetID = "00000000-0000-4000-8000-000000000002"
	tenantA  = "00000000-0000-4000-8000-0000000000a1"
	tenantB  = "00000000-0000-4000-8000-0000000000b2"
)

var gatewaySecret = []byte("0123456789abcdef0123456789abcdef")

func TestCheckPermission(t *testing.T) {
	testCases := []struct {
		name            string
		granted         bool
		grantedTenant   *string
		code            string
		tenant          *string
		expectedAllowed bool
		expectedErr     error
		expectedQueries int
		expectedTenant  *string
	}{
		{
			name:            "should deny by default when there are no permissions",
			code:            "auth.roles.read",
			expectedQueries: 1,
			expectedAllowed: false,
			expectedErr:     nil,
			expectedTenant:  nil,
		},
		{
			name:            "should allow when the permission is granted",
			granted:         true,
			code:            "auth.roles.read",
			expectedAllowed: true,
			expectedQueries: 1,
			expectedErr:     nil,
			expectedTenant:  nil,
		},
		{
			name:            "should return ErrInvalidArgument without querying when the code is empty",
			code:            "",
			expectedErr:     domain.ErrInvalidArgument,
			expectedAllowed: false,
			expectedQueries: 0,
			expectedTenant:  nil,
		},
		{
			name:            "should return ErrInvalidArgument without querying when the code has spaces",
			code:            "Invalid Code",
			expectedErr:     domain.ErrInvalidArgument,
			expectedAllowed: false,
			expectedQueries: 0,
			expectedTenant:  nil,
		},
		{
			name:            "should return ErrInvalidArgument without querying when the code has no dot",
			code:            "sinpunto",
			expectedErr:     domain.ErrInvalidArgument,
			expectedAllowed: false,
			expectedQueries: 0,
			expectedTenant:  nil,
		},
		{
			name:            "should return ErrInvalidArgument without querying when the code is capitalized",
			code:            "Auth.Roles.Read",
			expectedErr:     domain.ErrInvalidArgument,
			expectedAllowed: false,
			expectedQueries: 0,
			expectedTenant:  nil,
		},
		{
			name:            "should allow and send the tenant untouched when the permission belongs to that tenant",
			granted:         true,
			grantedTenant:   testutil.Ptr(tenantA),
			code:            "auth.roles.read",
			tenant:          testutil.Ptr(tenantA),
			expectedAllowed: true,
			expectedQueries: 1,
			expectedTenant:  testutil.Ptr(tenantA),
			expectedErr:     nil,
		},
		{
			name:            "should deny when the permission belongs to another tenant",
			granted:         true,
			grantedTenant:   testutil.Ptr(tenantA),
			code:            "auth.roles.read",
			tenant:          testutil.Ptr(tenantB),
			expectedQueries: 1,
			expectedTenant:  testutil.Ptr(tenantB),
			expectedAllowed: false,
			expectedErr:     nil,
		},
		{
			name:            "should not invent a tenant when none is given",
			granted:         true,
			grantedTenant:   testutil.Ptr(tenantA),
			code:            "auth.roles.read",
			expectedQueries: 1,
			expectedAllowed: false,
			expectedErr:     nil,
			expectedTenant:  nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := fake.NewRepository()
			if tc.granted {
				repo.Grant(callerID, "auth.roles.read", tc.grantedTenant)
			}

			res, err := authorization.New(repo).CheckPermission(ctx, authorization.CheckPermissionRequester{UserID: callerID, PermissionCode: tc.code, TenantID: tc.tenant})

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedAllowed, res.Allowed)
			assert.Equal(t, tc.expectedQueries, repo.PermissionCalls)
			assert.Equal(t, tc.expectedTenant, repo.LastPermission.TenantID)
		})
	}
}

func TestHandler_CheckPermission(t *testing.T) {
	testCases := []struct {
		name               string
		callerCanReadUsers bool
		expectedStatus     int
		expectedBody       string
	}{
		{
			name:           "should return 403 without leaking data when checking another user without auth.users.read",
			expectedStatus: http.StatusForbidden,
			expectedBody:   "",
		},
		{
			name:               "should answer allowed when checking another user with auth.users.read",
			callerCanReadUsers: true,
			expectedStatus:     http.StatusOK,
			expectedBody:       `"allowed":true`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := fake.NewRepository()
			repo.Grant(targetID, "auth.roles.read", nil)
			if tc.callerCanReadUsers {
				repo.Grant(callerID, "auth.users.read", nil)
			}
			handler := api.New(shared.Services{TokenVerifier: stub.Verifier{ValidToken: "good", Subject: callerID}, Authorization: authorization.New(repo)}, nil)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/check-permission", strings.NewReader(`{"user_id":"`+targetID+`","permission":"auth.roles.read"}`))
			r.Header.Set("Authorization", "Bearer good")
			w := httptest.NewRecorder()

			handler.ServeHTTP(w, r)

			require.Equal(t, tc.expectedStatus, w.Code, w.Body.String())
			if tc.expectedBody == "" {
				assert.NotContains(t, w.Body.String(), `"allowed"`)
				return
			}
			assert.Contains(t, w.Body.String(), tc.expectedBody)
		})
	}
}

func TestTenant(t *testing.T) {
	testCases := []struct {
		name           string
		secret         []byte
		withHeaders    bool
		secondsAgo     int64
		tampered       bool
		expectedTenant *string
		expectedErr    error
	}{
		{
			name:           "should return the tenant when the signature is valid",
			secret:         gatewaySecret,
			withHeaders:    true,
			expectedTenant: testutil.Ptr(tenantA),
			expectedErr:    nil,
		},
		{
			name:           "should return ErrForbidden when the signature is tampered",
			secret:         gatewaySecret,
			withHeaders:    true,
			tampered:       true,
			expectedErr:    domain.ErrForbidden,
			expectedTenant: nil,
		},
		{
			name:           "should return the tenant when the signature is 59 seconds old",
			secret:         gatewaySecret,
			withHeaders:    true,
			secondsAgo:     59,
			expectedTenant: testutil.Ptr(tenantA),
			expectedErr:    nil,
		},
		{
			name:           "should return ErrForbidden when the signature is 61 seconds old",
			secret:         gatewaySecret,
			withHeaders:    true,
			secondsAgo:     61,
			expectedErr:    domain.ErrForbidden,
			expectedTenant: nil,
		},
		{
			name:           "should return ErrForbidden when the signature date is in the future",
			secret:         gatewaySecret,
			withHeaders:    true,
			secondsAgo:     -61,
			expectedErr:    domain.ErrForbidden,
			expectedTenant: nil,
		},
		{
			name:           "should not invent a tenant when there are no headers",
			secret:         gatewaySecret,
			expectedTenant: nil,
			expectedErr:    nil,
		},
		{
			name:           "should return ErrForbidden when the secret has fewer than 32 bytes",
			secret:         []byte("secreto-corto"),
			withHeaders:    true,
			expectedErr:    domain.ErrForbidden,
			expectedTenant: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			a := shared.New(shared.Services{}, tc.secret)
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.withHeaders {
				ts := strconv.FormatInt(time.Now().Unix()-tc.secondsAgo, 10)
				signature := testutil.HMACHex(tc.secret, callerID+"\n"+tenantA+"\n"+ts)
				if tc.tampered {
					signature = "00" + signature[2:]
				}
				r.Header.Set("X-Tenant-ID", tenantA)
				r.Header.Set("X-Gateway-Timestamp", ts)
				r.Header.Set("X-Gateway-Signature", signature)
			}

			got, err := a.Tenant(r, callerID)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedTenant, got)
		})
	}
}
