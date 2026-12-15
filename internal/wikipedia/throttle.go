package wikipedia

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Host is the English Wikipedia host, the one production throttles.
const Host = "en.wikipedia.org"

// ErrBusy reports a request that waited maxQueueWait for a slot without one
// coming free. The caller gets on with what it has instead of hanging.
var ErrBusy = errors.New("wikipedia: too busy")

// Wikipedia asks API clients to keep requests few and in series, and answers a
// burst with too many requests. These bound the throttle's share and retries.
const (
	// maxInFlight caps concurrent requests to the throttled hosts.
	maxInFlight = 2
	// maxRetries is how many times a turned-away request is tried again.
	maxRetries = 2
	// defaultRetryWait is the wait before a retry when Wikipedia names none.
	defaultRetryWait = time.Second
	// maxRetryWait caps the wait Wikipedia may ask for before a retry.
	maxRetryWait = 5 * time.Second
	// attemptTimeout bounds one request once it holds a slot, so time spent
	// queued for a slot never counts against it.
	attemptTimeout = 20 * time.Second
	// maxQueueWait bounds the wait for a slot. When Wikipedia is turning
	// requests away the line can run for many minutes, and a page is better
	// served by the places other sources gave than by waiting on it.
	maxQueueWait = 30 * time.Second
)

// Throttle is an http.RoundTripper that lets at most maxInFlight requests to
// its hosts run at once and retries a request they turn away as too many or
// unavailable, after the wait they ask for. The slot stays held through the
// wait and until the response body is closed, so the whole client backs off
// rather than one caller. A request that cannot get a slot within
// maxQueueWait fails with ErrBusy. It belongs under the response cache, so a
// cached answer never queues behind live requests. Requests to other hosts
// pass straight through. It is safe for concurrent use.
type Throttle struct {
	// base performs the requests.
	base http.RoundTripper
	// hosts lists the hosts whose requests are throttled.
	hosts []string
	// slots holds one token per request in flight to the throttled hosts.
	slots chan struct{}
	// queueWait bounds the wait for a slot.
	queueWait time.Duration
}

// NewThrottle returns a Throttle over base that limits requests to hosts.
func NewThrottle(base http.RoundTripper, hosts ...string) *Throttle {
	if base == nil {
		panic("wikipedia: NewThrottle: base transport required")
	}
	return &Throttle{
		base: base, hosts: hosts, slots: make(chan struct{}, maxInFlight), queueWait: maxQueueWait,
	}
}

// RoundTrip waits up to queueWait for a slot, then performs the request,
// retrying refusals. Each attempt runs for at most attemptTimeout.
func (t *Throttle) RoundTrip(req *http.Request) (*http.Response, error) {
	if !slices.Contains(t.hosts, req.URL.Host) {
		return t.base.RoundTrip(req)
	}
	ctx := req.Context()
	queued := time.NewTimer(t.queueWait)
	select {
	case t.slots <- struct{}{}:
		queued.Stop()
	case <-queued.C:
		return nil, ErrBusy
	case <-ctx.Done():
		queued.Stop()
		return nil, ctx.Err()
	}
	release := func() { <-t.slots }
	for attempt := 0; ; attempt++ {
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		resp, err := t.base.RoundTrip(req.WithContext(actx))
		if err != nil {
			cancel()
			release()
			return nil, err
		}
		if !refused(resp.StatusCode) || attempt == maxRetries {
			resp.Body = &slotBody{ReadCloser: resp.Body, done: func() { cancel(); release() }}
			return resp, nil
		}
		wait := retryWait(resp.Header.Get("Retry-After"))
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		cancel()
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			release()
			return nil, ctx.Err()
		}
	}
}

// refused reports whether a status asks the client to back off and retry.
func refused(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable
}

// slotBody is a response body that frees its request's slot and attempt
// deadline when closed.
type slotBody struct {
	io.ReadCloser
	// once makes done run a single time, however often Close is called.
	once sync.Once
	// done frees the slot and ends the attempt's context.
	done func()
}

// Close closes the body and then frees the slot.
func (b *slotBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.done)
	return err
}

// retryWait reads a Retry-After header given in seconds, capped at
// maxRetryWait, and falls back to defaultRetryWait when it is missing or not a
// number of seconds.
func retryWait(header string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || secs < 0 {
		return defaultRetryWait
	}
	return min(time.Duration(secs)*time.Second, maxRetryWait)
}
