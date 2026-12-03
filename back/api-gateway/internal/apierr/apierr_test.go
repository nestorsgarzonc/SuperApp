package apierr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWrite_AE01(t *testing.T) {
	testCases := []struct {
		name  string
		error Error

		expectedStatus int
		expectedBody   string
	}{
		{
			name:           "should write the unauthenticated error envelope when Write receives Unauthenticated",
			error:          Unauthenticated,
			expectedStatus: 401,
			expectedBody:   `{"success":false,"error":{"code":"AUTH_001","message":"Authentication required"}}`,
		},
		{
			name:           "should write the not member error envelope when Write receives NotMember",
			error:          NotMember,
			expectedStatus: 403,
			expectedBody:   `{"success":false,"error":{"code":"PERM_003","message":"You do not have access to this complex"}}`,
		},
		{
			name:           "should write the not found error envelope when Write receives NotFound",
			error:          NotFound,
			expectedStatus: 404,
			expectedBody:   `{"success":false,"error":{"code":"RES_001","message":"Route not found"}}`,
		},
		{
			name:           "should write the payload too large error envelope when Write receives PayloadTooLarge",
			error:          PayloadTooLarge,
			expectedStatus: 413,
			expectedBody:   `{"success":false,"error":{"code":"SYS_003","message":"Request body too large"}}`,
		},
		{
			name:           "should write the bad complex id error envelope when Write receives BadComplexID",
			error:          BadComplexID,
			expectedStatus: 422,
			expectedBody:   `{"success":false,"error":{"code":"VAL_004","message":"X-Complex-ID must be a UUID"}}`,
		},
		{
			name:           "should write the rate limited error envelope when Write receives RateLimited",
			error:          RateLimited,
			expectedStatus: 429,
			expectedBody:   `{"success":false,"error":{"code":"SYS_004","message":"Too many requests"}}`,
		},
		{
			name:           "should write the unavailable error envelope when Write receives Unavailable",
			error:          Unavailable,
			expectedStatus: 503,
			expectedBody:   `{"success":false,"error":{"code":"SYS_005","message":"Service temporarily unavailable"}}`,
		},
		{
			name:           "should write the upstream timeout error envelope when Write receives UpstreamTimeout",
			error:          UpstreamTimeout,
			expectedStatus: 504,
			expectedBody:   `{"success":false,"error":{"code":"SYS_005","message":"Service did not answer in time"}}`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			Write(rec, tc.error)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			assert.JSONEq(t, tc.expectedBody, rec.Body.String())
		})
	}
}

func TestWriteRetryAfter_AE02(t *testing.T) {
	testCases := []struct {
		name               string
		retryAfter         time.Duration
		expectedRetryAfter string
	}{
		{
			name:               "should send 1 when retryAfter is zero",
			retryAfter:         0,
			expectedRetryAfter: "1",
		},
		{
			name:               "should send 1 when retryAfter is one nanosecond",
			retryAfter:         time.Nanosecond,
			expectedRetryAfter: "1",
		},
		{
			name:               "should send 1 when retryAfter is 499ms and rounds down to zero",
			retryAfter:         499 * time.Millisecond,
			expectedRetryAfter: "1",
		},
		{
			name:               "should send 1 when retryAfter is 1.4s",
			retryAfter:         1400 * time.Millisecond,
			expectedRetryAfter: "1",
		},
		{
			name:               "should round up to 2 when retryAfter is 1.5s",
			retryAfter:         1500 * time.Millisecond,
			expectedRetryAfter: "2",
		},
		{
			name:               "should send 60 when retryAfter is 59.6s",
			retryAfter:         59600 * time.Millisecond,
			expectedRetryAfter: "60",
		},
		{
			name:               "should send 1 when retryAfter is negative",
			retryAfter:         -time.Second,
			expectedRetryAfter: "1",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			WriteRetryAfter(rec, tc.retryAfter)

			assert.Equal(t, http.StatusTooManyRequests, rec.Code)
			assert.Equal(t, tc.expectedRetryAfter, rec.Header().Get("Retry-After"))

			var body struct{ Error struct{ Code string } }

			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, "SYS_004", body.Error.Code)
		})
	}
}
