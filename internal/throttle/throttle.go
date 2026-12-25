// Package throttle limits the requests an HTTP client sends to hosts that turn
// bursts away, and honors the waits those hosts name.
package throttle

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

// ErrBusy reports a request that could not be sent within its queue wait,
// either because no slot came free or because its host asked for a pause
// that outlasts the wait. The caller gets on with what it has instead of
// hanging.
var ErrBusy = errors.New("throttle: host too busy")

// BusyError is an ErrBusy that knows when the host's pause ends.
type BusyError struct {
	// Until is when the host may be asked again.
	Until time.Time
}

// Error says how long the pause lasts.
func (e *BusyError) Error() string {
	return ErrBusy.Error() + " until " + e.Until.UTC().Format(time.RFC3339)
}

// Is reports that a BusyError is an ErrBusy.
func (e *BusyError) Is(target error) bool { return target == ErrBusy }

// Wikimedia asks API clients to keep requests few and in series, and answers
// a burst with too many requests and a wait. These bound the throttle.
const (
	// maxInFlight caps concurrent requests to the throttled hosts.
	maxInFlight = 2
	// maxRetries is how many times a turned-away request is tried again.
	maxRetries = 2
	// defaultPause is the pause after a refusal that names no wait.
	defaultPause = time.Second
	// maxPause caps the pause a host may ask for, so a bad header cannot
	// stall the client for long.
	maxPause = time.Minute
	// maxRetryAfter caps the seconds read from a header, so a huge number
	// cannot overflow.
	maxRetryAfter = 365 * 24 * 60 * 60
	// attemptTimeout bounds one request once it holds a slot, so time spent
	// queued never counts against it.
	attemptTimeout = 20 * time.Second
	// maxQueueWait bounds the time a request spends waiting for a slot and
	// for its host's pauses. When a host is turning requests away a page is
	// better served by what other sources gave than by waiting on it.
	maxQueueWait = 30 * time.Second
)

// Throttle is an http.RoundTripper that lets at most maxInFlight requests to
// its hosts run at once. When a host turns a request away as too many or
// unavailable, every request to the throttle's hosts pauses for the wait the
// host names, and the refused request is tried again after it. The slot stays
// held until the response body is closed. A request that cannot be sent
// within maxQueueWait fails with ErrBusy at once, without waiting the time
// out. It belongs under the response cache, so a cached answer never queues
// behind live requests. Requests to other hosts pass straight through. It is
// safe for concurrent use.
type Throttle struct {
	// base performs the requests.
	base http.RoundTripper
	// hosts lists the hosts whose requests are throttled. An entry that
	// starts with a dot covers every host under that domain.
	hosts []string
	// slots holds one token per request in flight to the throttled hosts.
	slots chan struct{}
	// queueWait bounds the time a request waits before it is sent.
	queueWait time.Duration
	// maxPause caps the pause a host may ask for.
	maxPause time.Duration
	// mu guards resume.
	mu sync.Mutex
	// resume is the time the hosts last asked the client to wait until.
	resume time.Time
}

// New returns a Throttle over base that limits requests to hosts. A host
// written with a leading dot, such as ".wikipedia.org", covers every host
// under that domain.
func New(base http.RoundTripper, hosts ...string) *Throttle {
	if base == nil {
		panic("throttle: New: base transport required")
	}
	return &Throttle{
		base: base, hosts: hosts, slots: make(chan struct{}, maxInFlight),
		queueWait: maxQueueWait, maxPause: maxPause,
	}
}

// WithSlots lets n requests run at once. Call it before the first request.
func (t *Throttle) WithSlots(n int) *Throttle {
	t.slots = make(chan struct{}, max(1, n))
	return t
}

// WithQueueWait bounds the time a request waits before it is sent. Call it
// before the first request.
func (t *Throttle) WithQueueWait(d time.Duration) *Throttle {
	t.queueWait = d
	return t
}

// WithMaxPause caps the pause a host may ask for. Call it before the first
// request.
func (t *Throttle) WithMaxPause(d time.Duration) *Throttle {
	t.maxPause = d
	return t
}

// RoundTrip waits for a slot and for any pause the hosts asked for, then
// performs the request, retrying refusals. Each attempt runs for at most
// attemptTimeout.
func (t *Throttle) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.covers(req.URL.Host) {
		return t.base.RoundTrip(req)
	}
	ctx := req.Context()
	giveUp := time.Now().Add(t.queueWait)
	if err := t.acquire(ctx, giveUp); err != nil {
		return nil, err
	}
	release := func() { <-t.slots }
	for attempt := 0; ; attempt++ {
		if err := t.waitResume(ctx, giveUp); err != nil {
			release()
			return nil, err
		}
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		resp, err := t.base.RoundTrip(req.WithContext(actx))
		if err != nil {
			cancel()
			release()
			return nil, err
		}
		resp.StatusCode = trueStatus(resp)
		if refused(resp.StatusCode) {
			t.pause(min(PauseFor(resp.Header.Get("Retry-After")), t.maxPause))
		}
		if !refused(resp.StatusCode) || attempt == maxRetries {
			resp.Body = &slotBody{ReadCloser: resp.Body, done: func() { cancel(); release() }}
			return resp, nil
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		cancel()
	}
}

// covers reports whether requests to host are throttled.
func (t *Throttle) covers(host string) bool {
	return slices.ContainsFunc(t.hosts, func(h string) bool {
		return h == host || strings.HasPrefix(h, ".") && strings.HasSuffix(host, h)
	})
}

// acquire takes a slot, failing with ErrBusy when none comes free by giveUp.
func (t *Throttle) acquire(ctx context.Context, giveUp time.Time) error {
	queued := time.NewTimer(time.Until(giveUp))
	defer queued.Stop()
	select {
	case t.slots <- struct{}{}:
		return nil
	case <-queued.C:
		return ErrBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

// waitResume waits out the pause the hosts asked for, and any longer one asked
// for meanwhile. It fails with ErrBusy at once when the pause ends after giveUp.
func (t *Throttle) waitResume(ctx context.Context, giveUp time.Time) error {
	for {
		t.mu.Lock()
		resume := t.resume
		t.mu.Unlock()
		wait := time.Until(resume)
		if wait <= 0 {
			return nil
		}
		if resume.After(giveUp) {
			return &BusyError{Until: resume}
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

// pause holds every request to the hosts for d from now, keeping any longer
// pause already asked for.
func (t *Throttle) pause(d time.Duration) {
	resume := time.Now().Add(d)
	t.mu.Lock()
	defer t.mu.Unlock()
	if resume.After(t.resume) {
		t.resume = resume
	}
}

// apiErrorHeader names the error in a MediaWiki answer, which comes with
// status 200 all the same.
const apiErrorHeader = "MediaWiki-API-Error"

// trueStatus returns the status an answer should have had. MediaWiki sends its
// errors as 200, and one read or stored as an answer says there is nothing
// where there may be plenty. A page or item that does not exist is an answer.
func trueStatus(resp *http.Response) int {
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode
	}
	switch resp.Header.Get(apiErrorHeader) {
	case "", "missingtitle", "invalidtitle", "no-such-entity":
		return resp.StatusCode
	case "maxlag", "ratelimited", "readonly":
		return http.StatusServiceUnavailable
	}
	return http.StatusBadGateway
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

// PauseFor reads a Retry-After header, given in seconds or as a date, and
// falls back to a second when it is missing or neither.
func PauseFor(header string) time.Duration {
	header = strings.TrimSpace(header)
	if secs, err := strconv.Atoi(header); err == nil && secs >= 0 {
		return time.Duration(min(secs, maxRetryAfter)) * time.Second
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(0, time.Until(at))
	}
	return defaultPause
}
