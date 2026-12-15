package wikipedia

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/httpcache"
)

// newThrottled returns a server running handler and a client whose transport
// throttles requests to it.
func newThrottled(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	throttle := NewThrottle(srv.Client().Transport, srv.Listener.Addr().String())
	return srv, &http.Client{Transport: throttle}
}

// fetch performs one GET with client and returns the status, closing the body.
func fetch(ctx context.Context, client *http.Client, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// TestThrottleRetries checks that a request Wikipedia turns away is retried
// after the wait it names, and that a run of refusals returns the last one.
func TestThrottleRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Refusals   int32
		Status     int
		WantStatus int
		WantCalls  int32
	}{{ // Test 0: One refusal, then success.
		Refusals: 1, Status: http.StatusTooManyRequests, WantStatus: http.StatusOK, WantCalls: 2,
	}, { // Test 1: Unavailable is retried the same way.
		Refusals: 2, Status: http.StatusServiceUnavailable, WantStatus: http.StatusOK, WantCalls: 3,
	}, { // Test 2: Refusals past the retry budget return the refusal.
		Refusals: 10, Status: http.StatusTooManyRequests, WantStatus: http.StatusTooManyRequests,
		WantCalls: maxRetries + 1,
	}, { // Test 3: Other failures are not retried.
		Refusals: 10, Status: http.StatusBadRequest, WantStatus: http.StatusBadRequest, WantCalls: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv, client := newThrottled(t, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) <= test.Refusals {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(test.Status)
					return
				}
				_, _ = w.Write([]byte(`{}`))
			})
			status, err := fetch(context.Background(), client, srv.URL)
			if err != nil {
				t.Fatalf("fetch(): %v", err)
			}
			if status != test.WantStatus {
				t.Errorf("status = %d, want %d", status, test.WantStatus)
			}
			if got := calls.Load(); got != test.WantCalls {
				t.Errorf("made %d calls, want %d", got, test.WantCalls)
			}
		})
	}
}

// TestThrottleCapsInFlight checks that no more than maxInFlight requests reach
// a throttled host at once, however many callers there are, and that requests
// to other hosts are not held to that cap.
func TestThrottleCapsInFlight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Throttled bool
		WantPeak  func(int32) bool
	}{{ // Test 0: A throttled host sees at most maxInFlight at once.
		Throttled: true, WantPeak: func(p int32) bool { return p <= maxInFlight },
	}, { // Test 1: Another host passes straight through.
		Throttled: false, WantPeak: func(p int32) bool { return p > maxInFlight },
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var now, peak atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := now.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(50 * time.Millisecond)
				now.Add(-1)
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			host := "other.example"
			if test.Throttled {
				host = srv.Listener.Addr().String()
			}
			client := &http.Client{Transport: NewThrottle(srv.Client().Transport, host)}
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := fetch(context.Background(), client, srv.URL); err != nil {
						t.Errorf("fetch(): %v", err)
					}
				}()
			}
			wg.Wait()
			if got := peak.Load(); !test.WantPeak(got) {
				t.Errorf("peak in flight = %d, unexpected for throttled=%v", got, test.Throttled)
			}
		})
	}
}

// TestThrottleQueueEndsWithContext checks that a caller waiting for a slot
// gives up when its context ends.
func TestThrottleQueueEndsWithContext(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	var started sync.WaitGroup
	started.Add(maxInFlight)
	srv, client := newThrottled(t, func(w http.ResponseWriter, _ *http.Request) {
		started.Done()
		<-hold
		_, _ = w.Write([]byte(`{}`))
	})
	var wg sync.WaitGroup
	for range maxInFlight {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = fetch(context.Background(), client, srv.URL)
		}()
	}
	started.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := fetch(ctx, client, srv.URL)
	close(hold)
	wg.Wait()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("fetch() error = %v, want %v", err, context.DeadlineExceeded)
	}
}

// TestThrottleQueueGivesUp checks that a caller who cannot get a slot within
// the queue wait fails with ErrBusy instead of waiting on.
func TestThrottleQueueGivesUp(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	var started sync.WaitGroup
	started.Add(maxInFlight)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started.Done()
		<-hold
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	throttle := NewThrottle(srv.Client().Transport, srv.Listener.Addr().String())
	throttle.queueWait = 50 * time.Millisecond
	client := &http.Client{Transport: throttle}
	var wg sync.WaitGroup
	for range maxInFlight {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = fetch(context.Background(), client, srv.URL)
		}()
	}
	started.Wait()
	_, err := fetch(context.Background(), client, srv.URL)
	close(hold)
	wg.Wait()
	if !errors.Is(err, ErrBusy) {
		t.Errorf("fetch() error = %v, want %v", err, ErrBusy)
	}
}

// TestCacheHitSkipsThrottle checks that, with the throttle under the response
// cache, a cached answer returns at once while every slot is busy with live
// requests.
func TestCacheHitSkipsThrottle(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	var started sync.WaitGroup
	started.Add(maxInFlight)
	var fastCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			started.Done()
			<-hold
		} else {
			fastCalls.Add(1)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	throttle := NewThrottle(srv.Client().Transport, srv.Listener.Addr().String())
	cache := httpcache.New(t.TempDir(), time.Hour, httpcache.WithBase(throttle))
	client := &http.Client{Transport: cache}

	if _, err := fetch(context.Background(), client, srv.URL+"/fast"); err != nil {
		t.Fatalf("first fetch(): %v", err)
	}
	var wg sync.WaitGroup
	for i := range maxInFlight {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = fetch(context.Background(), client, fmt.Sprintf("%s/slow?n=%d", srv.URL, i))
		}()
	}
	started.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	status, err := fetch(ctx, client, srv.URL+"/fast")
	close(hold)
	wg.Wait()
	if err != nil {
		t.Fatalf("cached fetch() while slots busy: %v", err)
	}
	if status != http.StatusOK {
		t.Errorf("cached fetch() status = %d, want %d", status, http.StatusOK)
	}
	if got := fastCalls.Load(); got != 1 {
		t.Errorf("server saw %d fast requests, want 1", got)
	}
}

// TestRetryWait checks Retry-After parsing, its cap, and the fallback.
func TestRetryWait(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult time.Duration
	}{{ // Test 0: Seconds are honored.
		In: "2", WantResult: 2 * time.Second,
	}, { // Test 1: A long wait is capped.
		In: "120", WantResult: maxRetryWait,
	}, { // Test 2: A missing header falls back.
		In: "", WantResult: defaultRetryWait,
	}, { // Test 3: A date form falls back.
		In: "Wed, 21 Oct 2026 07:28:00 GMT", WantResult: defaultRetryWait,
	}, { // Test 4: A negative number falls back.
		In: "-3", WantResult: defaultRetryWait,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := retryWait(test.In); got != test.WantResult {
				t.Errorf("retryWait(%q) = %v, want %v", test.In, got, test.WantResult)
			}
		})
	}
}
