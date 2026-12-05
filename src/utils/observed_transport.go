package utils

import (
	"context"
	"expvar"
	"io"
	"net/http"
	"strconv"
	"time"
)

var (
	upstreamRequests     = expvar.NewInt("upstream_requests")
	upstreamBytes        = expvar.NewInt("upstream_response_bytes")
	upstreamHeaderMillis = expvar.NewInt("upstream_header_duration_ms")
	upstreamCanceled     = expvar.NewInt("upstream_canceled_requests")
	upstreamErrors       = expvar.NewInt("upstream_errors")
	upstreamStatuses     = expvar.NewMap("upstream_responses")
	upstreamIdleTimeouts = expvar.NewInt("upstream_idle_timeouts")
)

type observedTransport struct {
	base        http.RoundTripper
	idleTimeout time.Duration
}

func (t *observedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	upstreamRequests.Add(1)
	start := time.Now()
	ctx, cancel := context.WithCancel(req.Context())
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	upstreamHeaderMillis.Add(time.Since(start).Milliseconds())
	if err != nil {
		observeUpstreamStatus(req.Context(), req.URL.Hostname(), 0)
		cancel()
		recordUpstreamError(req.Context())
		return nil, err
	}
	upstreamStatuses.Add(strconv.Itoa(resp.StatusCode/100)+"xx", 1)
	observeUpstreamStatus(req.Context(), req.URL.Hostname(), resp.StatusCode)
	resp.Body = &observedBody{ReadCloser: resp.Body, cancel: cancel, requestContext: req.Context(), idleTimeout: t.idleTimeout}
	return resp, nil
}

type observedBody struct {
	io.ReadCloser
	cancel         context.CancelFunc
	requestContext context.Context
	idleTimeout    time.Duration
}

func (b *observedBody) Read(p []byte) (int, error) {
	if b.idleTimeout > 0 {
		timer := time.AfterFunc(b.idleTimeout, func() { upstreamIdleTimeouts.Add(1); b.cancel() })
		defer timer.Stop()
	}
	n, err := b.ReadCloser.Read(p)
	upstreamBytes.Add(int64(n))
	if err != nil && err != io.EOF {
		recordUpstreamError(b.requestContext)
	}
	return n, err
}

func (b *observedBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func recordUpstreamError(ctx context.Context) {
	if ctx.Err() == context.Canceled {
		upstreamCanceled.Add(1)
	} else {
		upstreamErrors.Add(1)
	}
}
