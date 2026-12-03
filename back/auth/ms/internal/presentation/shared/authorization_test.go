package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/auth/internal/core/domain"
)

const (
	testSecret  = "0123456789abcdef0123456789abcdef"
	testActor   = "00000000-0000-4000-8000-000000000001"
	testTarget  = "00000000-0000-4000-8000-000000000002"
	testTenant  = "00000000-0000-4000-8000-000000000009"
	otherTenant = "00000000-0000-4000-8000-000000000010"
)

func TestTenant(t *testing.T) {
	now := time.Now().Unix()
	testCases := []struct {
		name           string
		timestamp      int64
		signed         bool
		signature      string
		expectedTenant *string
		expectedErr    error
	}{
		{
			name:           "should return the tenant when the gateway signature is valid and fresh",
			timestamp:      now,
			signed:         true,
			expectedTenant: new(testTenant),
			expectedErr:    nil,
		},
		{
			name:           "should return ErrForbidden when the signature is invalid",
			timestamp:      now,
			signature:      "00",
			expectedErr:    domain.ErrForbidden,
			expectedTenant: nil,
		},
		{
			name:           "should return ErrForbidden when the signature is stale",
			timestamp:      now - 120,
			signed:         true,
			expectedErr:    domain.ErrForbidden,
			expectedTenant: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := New(Services{}, []byte(testSecret))
			ts := strconv.FormatInt(tc.timestamp, 10)
			signature := tc.signature
			if tc.signed {
				signature = sign(testSecret, testActor, testTenant, ts)
			}
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Header.Set("X-Tenant-ID", testTenant)
			r.Header.Set("X-Gateway-Timestamp", ts)
			r.Header.Set("X-Gateway-Signature", signature)

			got, err := api.Tenant(r, testActor)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedTenant, got)
		})
	}
}

func TestTenant_NoHeader(t *testing.T) {
	testCases := []struct {
		name string

		expectedTenant *string
		expectedErr    error
	}{
		{
			name:           "should return no tenant and no error when the request has no tenant header",
			expectedTenant: nil,
			expectedErr:    nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := New(Services{}, nil)
			r := httptest.NewRequest(http.MethodGet, "/", nil)

			tenant, err := api.Tenant(r, "user")

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedTenant, tenant)
		})
	}
}

func TestTenantMemberAssertion(t *testing.T) {
	testCases := []struct {
		name         string
		signedTenant string
		params       TenantMemberAssertionParams
		expectedErr  error
	}{
		{
			name:         "should accept the assertion when actor, target and tenant match the signature",
			signedTenant: testTenant,
			params:       TenantMemberAssertionParams{ActorID: testActor, TargetID: testTarget, TenantID: testTenant},
			expectedErr:  nil,
		},
		{
			name:         "should return ErrForbidden when the assertion was signed for a different target",
			signedTenant: testTenant,
			params:       TenantMemberAssertionParams{ActorID: testActor, TargetID: testActor, TenantID: testTenant},
			expectedErr:  domain.ErrForbidden,
		},
		{
			name:         "should return ErrForbidden when the assertion was signed for a different tenant",
			signedTenant: otherTenant,
			params:       TenantMemberAssertionParams{ActorID: testActor, TargetID: testTarget, TenantID: testTenant},
			expectedErr:  domain.ErrForbidden,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			api := New(Services{}, []byte(testSecret))
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/users/"+testTarget+"/roles", nil)
			r.Header.Set("X-Gateway-Membership-Timestamp", ts)
			r.Header.Set("X-Gateway-Membership-Signature", sign(testSecret, testActor, testTarget, tc.signedTenant, ts))

			err := api.TenantMemberAssertion(r, tc.params)

			require.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

// sign mirrors the gateway: HMAC-SHA256 over the newline-joined parts.
func sign(secret string, parts ...string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	for i, part := range parts {
		if i > 0 {
			_, _ = mac.Write([]byte("\n"))
		}
		_, _ = mac.Write([]byte(part))
	}
	return hex.EncodeToString(mac.Sum(nil))
}
