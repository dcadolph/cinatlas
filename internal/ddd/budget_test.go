package ddd

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// testRoundTripper answers every request with the given status and Retry-After
// header and counts the calls that reach it.
type testRoundTripper struct {
	// status is the response status code.
	status int
	// retryAfter is the Retry-After header value, empty for none.
	retryAfter string
	// calls counts requests that reached the transport.
	calls int
}

// RoundTrip records the call and returns the configured response.
func (t *testRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	t.calls++
	header := http.Header{}
	if t.retryAfter != "" {
		header.Set("Retry-After", t.retryAfter)
	}
	return &http.Response{StatusCode: t.status, Header: header, Body: http.NoBody, Request: req}, nil
}

// TestBudget checks the rolling per-minute limit, that a 429 stops all requests for
// the asked wait or a whole minute by default, and that requests over budget never
// reach the API.
func TestBudget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Status     int
		RetryAfter string
		// Steps are offsets from the start at which one request is sent.
		Steps     []time.Duration
		WantSent  []bool
		WantCalls int
	}{{ // Test 0: The limit holds inside a minute and frees as old sends age out.
		Status:    http.StatusOK,
		Steps:     []time.Duration{0, time.Second, 2 * time.Second, 30 * time.Second, 61 * time.Second},
		WantSent:  []bool{true, true, false, false, true},
		WantCalls: 3,
	}, { // Test 1: A 429 with Retry-After stops requests for that long.
		Status:     http.StatusTooManyRequests,
		RetryAfter: "5",
		Steps:      []time.Duration{0, 4 * time.Second, 6 * time.Second},
		WantSent:   []bool{true, false, true},
		WantCalls:  2,
	}, { // Test 2: A 429 without Retry-After stops requests for a whole minute.
		Status:    http.StatusTooManyRequests,
		Steps:     []time.Duration{0, 59 * time.Second, 61 * time.Second},
		WantSent:  []bool{true, false, true},
		WantCalls: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			start := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
			clock := start
			base := &testRoundTripper{status: test.Status, retryAfter: test.RetryAfter}
			budget := NewBudget(base, 2)
			budget.now = func() time.Time { return clock }
			sent := make([]bool, 0, len(test.Steps))
			for _, step := range test.Steps {
				clock = start.Add(step)
				req, err := http.NewRequest(http.MethodGet, "http://example.test/dddsearch", nil)
				if err != nil {
					t.Fatalf("request: %v", err)
				}
				resp, err := budget.RoundTrip(req)
				switch {
				case err == nil:
					_ = resp.Body.Close()
					sent = append(sent, true)
				case errors.Is(err, ErrRateLimited):
					sent = append(sent, false)
				default:
					t.Fatalf("unexpected error: %v", err)
				}
			}
			if diff := cmp.Diff(test.WantSent, sent); diff != "" {
				t.Errorf("sent mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantCalls, base.calls); diff != "" {
				t.Errorf("calls mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNewBudget checks a nil base falls back to the default transport and a budget
// below one panics.
func TestNewBudget(t *testing.T) {
	t.Parallel()
	if b := NewBudget(nil, 1); b.base != http.DefaultTransport {
		t.Errorf("base = %v, want http.DefaultTransport", b.base)
	}
	defer func() {
		if recover() == nil {
			t.Errorf("NewBudget(nil, 0) did not panic")
		}
	}()
	NewBudget(nil, 0)
}
