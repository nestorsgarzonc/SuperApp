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
	}{
		{
			name:  "should write the unauthenticated error envelope when Write receives Unauthenticated",
			error: Unauthenticated,
		},
		{
			name:  "should write the not member error envelope when Write receives NotMember",
			error: NotMember,
		},
		{
			name:  "should write the not found error envelope when Write receives NotFound",
			error: NotFound,
		},
		{
			name:  "should write the payload too large error envelope when Write receives PayloadTooLarge",
			error: PayloadTooLarge,
		},
		{
			name:  "should write the bad complex id error envelope when Write receives BadComplexID",
			error: BadComplexID,
		},
		{
			name:  "should write the rate limited error envelope when Write receives RateLimited",
			error: RateLimited,
		},
		{
			name:  "should write the unavailable error envelope when Write receives Unavailable",
			error: Unavailable,
		},
		{
			name:  "should write the upstream timeout error envelope when Write receives UpstreamTimeout",
			error: UpstreamTimeout,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			Write(rec, tc.error)

			assert.Equal(t, tc.error.Status, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Len(t, body, 2, "body must only have success and error")
			assert.Equal(t, false, body["success"])
			inner, _ := body["error"].(map[string]any)
			assert.Len(t, inner, 2, "error must only have code and message")
			assert.Equal(t, tc.error.Code, inner["code"])
			assert.Equal(t, tc.error.Message, inner["message"])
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
