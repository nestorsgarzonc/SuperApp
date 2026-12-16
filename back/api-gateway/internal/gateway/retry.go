package gateway

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// connectRetry retries a request whose connection to the upstream could not
// be opened (refused, or the host name does not resolve while its container
// is being replaced). Such a request never reached the service, so retrying it
// cannot run anything twice. Requests with a body are not retried: the body
// may already be partly consumed and the proxy cannot replay it.
type connectRetry struct {
	base   http.RoundTripper
	window time.Duration
	sleep  func(context.Context, time.Duration) error
}

func newConnectRetry(base http.RoundTripper, window time.Duration) http.RoundTripper {
	if window <= 0 {
		return base
	}
	return &connectRetry{base: base, window: window, sleep: sleepCtx}
}

func (c *connectRetry) RoundTrip(r *http.Request) (*http.Response, error) {
	deadline := time.Now().Add(c.window)
	wait := 50 * time.Millisecond
	for {
		resp, err := c.base.RoundTrip(r)
		if err == nil || !isConnectError(err) || (r.Body != nil && r.Body != http.NoBody) {
			return resp, err
		}
		if time.Now().Add(wait).After(deadline) {
			return resp, err
		}
		if c.sleep(r.Context(), wait) != nil {
			return resp, err
		}
		wait = min(wait*2, 400*time.Millisecond)
	}
}

func isConnectError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
