package ddd

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultPerMinute is the lookup budget per rolling minute. DoesTheDogDie allows 30
// requests a minute per key, and the margin leaves room for a second process sharing
// the key, such as a local run beside the live site.
const DefaultPerMinute = 25

// budgetWindow is the span the per-minute budget counts over.
const budgetWindow = time.Minute

// Budget is a transport that keeps requests under the API's per-minute limit. It
// never waits: a request over budget, or one made while the API has asked callers
// to back off, fails at once with ErrRateLimited, so a page shows the film as not
// checked instead of hanging. Install it beneath any response cache, so cached
// answers spend nothing.
type Budget struct {
	// base performs the requests that fit the budget.
	base http.RoundTripper
	// limit is the most requests allowed in any rolling window.
	limit int
	// now returns the current time, replaced in tests.
	now func() time.Time
	// mu guards sent and until.
	mu sync.Mutex
	// sent holds the send times inside the current rolling window, oldest first.
	sent []time.Time
	// until is when a back-off the API asked for ends, zero when none applies.
	until time.Time
}

// NewBudget returns a Budget allowing perMinute requests in any rolling minute over
// base, or over http.DefaultTransport when base is nil. It panics on a budget below
// one, which is a developer error.
func NewBudget(base http.RoundTripper, perMinute int) *Budget {
	if perMinute < 1 {
		panic("ddd.NewBudget: perMinute must be at least one")
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &Budget{base: base, limit: perMinute, now: time.Now}
}

// RoundTrip sends the request when the budget allows and records any back-off the
// response asks for.
func (b *Budget) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := b.take(); err != nil {
		return nil, err
	}
	resp, err := b.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		b.backOff(retryAfter(resp.Header.Get("Retry-After")))
	}
	return resp, nil
}

// take spends one request from the budget, or reports why it cannot.
func (b *Budget) take() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if now.Before(b.until) {
		return fmt.Errorf("%w: backing off until %s", ErrRateLimited, b.until.Format(time.TimeOnly))
	}
	cutoff := now.Add(-budgetWindow)
	keep := 0
	for keep < len(b.sent) && !b.sent[keep].After(cutoff) {
		keep++
	}
	b.sent = b.sent[keep:]
	if len(b.sent) >= b.limit {
		return fmt.Errorf("%w: %d requests in the last minute", ErrRateLimited, len(b.sent))
	}
	b.sent = append(b.sent, now)
	return nil
}

// backOff stops all requests for wait, as the API asked.
func (b *Budget) backOff(wait time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if until := b.now().Add(wait); until.After(b.until) {
		b.until = until
	}
}

// retryAfter parses a Retry-After header given in seconds, defaulting to the whole
// budget window when it is missing or unreadable.
func retryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs <= 0 {
		return budgetWindow
	}
	return time.Duration(secs) * time.Second
}
