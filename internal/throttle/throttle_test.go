package throttle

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
	throttle := New(srv.Client().Transport, srv.Listener.Addr().String())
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

// TestThrottleRetries checks that a request a host turns away is retried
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
			client := &http.Client{Transport: New(srv.Client().Transport, host)}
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
	throttle := New(srv.Client().Transport, srv.Listener.Addr().String())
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
	throttle := New(srv.Client().Transport, srv.Listener.Addr().String())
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

// TestThrottleHonorsPause checks that a refusal holds the next attempt for
// the wait the host names.
func TestThrottleHonorsPause(t *testing.T) {
	t.Parallel()
	tests := []struct {
		RetryAfter  string
		WantElapsed time.Duration
	}{{ // Test 0: A named wait is honored.
		RetryAfter: "1", WantElapsed: time.Second,
	}, { // Test 1: A refusal that names no wait pauses for the default.
		RetryAfter: "", WantElapsed: defaultPause,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv, client := newThrottled(t, func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					if test.RetryAfter != "" {
						w.Header().Set("Retry-After", test.RetryAfter)
					}
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				_, _ = w.Write([]byte(`{}`))
			})
			start := time.Now()
			status, err := fetch(context.Background(), client, srv.URL)
			if err != nil {
				t.Fatalf("fetch(): %v", err)
			}
			if status != http.StatusOK {
				t.Errorf("status = %d, want %d", status, http.StatusOK)
			}
			if got := time.Since(start); got < test.WantElapsed {
				t.Errorf("elapsed = %v, want at least %v", got, test.WantElapsed)
			}
		})
	}
}

// TestThrottlePauseHoldsOthers checks that a pause one request was given
// holds every request to the host, and that a request whose queue wait the
// pause outlasts fails with ErrBusy at once without reaching the host.
func TestThrottlePauseHoldsOthers(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	throttle := New(srv.Client().Transport, srv.Listener.Addr().String())
	throttle.queueWait = 200 * time.Millisecond
	client := &http.Client{Transport: throttle}
	for i := range 2 {
		start := time.Now()
		_, err := fetch(context.Background(), client, srv.URL)
		if !errors.Is(err, ErrBusy) {
			t.Errorf("fetch %d error = %v, want %v", i, err, ErrBusy)
		}
		if got := time.Since(start); got > time.Second {
			t.Errorf("fetch %d took %v, want an answer at once", i, got)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("host saw %d requests, want 1", got)
	}
}

// TestPauseFor checks Retry-After parsing, its cap, and the fallback.
func TestPauseFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult time.Duration
	}{{ // Test 0: Seconds are honored.
		In: "27", WantResult: 27 * time.Second,
	}, { // Test 1: A long wait is capped.
		In: "600", WantResult: 10 * time.Minute,
	}, { // Test 2: A missing header falls back.
		In: "", WantResult: defaultPause,
	}, { // Test 3: A date already past asks for no wait.
		In: "Wed, 21 Oct 2026 07:28:00 GMT", WantResult: 0,
	}, { // Test 4: A negative number falls back.
		In: "-3", WantResult: defaultPause,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := PauseFor(test.In); got != test.WantResult {
				t.Errorf("PauseFor(%q) = %v, want %v", test.In, got, test.WantResult)
			}
		})
	}
}

// TestCovers checks which hosts a throttle covers, by exact name or by a
// domain written with a leading dot.
func TestCovers(t *testing.T) {
	t.Parallel()
	th := New(http.DefaultTransport, "www.wikidata.org", ".wikipedia.org")
	tests := []struct {
		Host string
		Want bool
	}{{ // Test 0: An exact host.
		Host: "www.wikidata.org", Want: true,
	}, { // Test 1: A host under a covered domain.
		Host: "ja.wikipedia.org", Want: true,
	}, { // Test 2: The bare domain is not under itself.
		Host: "wikipedia.org", Want: false,
	}, { // Test 3: A name that only ends the same way.
		Host: "evilwikipedia.org", Want: false,
	}, { // Test 4: Another host.
		Host: "api.themoviedb.org", Want: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := th.covers(test.Host); got != test.Want {
				t.Errorf("covers(%q) = %v, want %v", test.Host, got, test.Want)
			}
		})
	}
}

// TestThrottleNamesPauseEnd checks a host's long pause is kept whole when the
// throttle allows it, and that the caller is told when it ends.
func TestThrottleNamesPauseEnd(t *testing.T) {
	t.Parallel()
	for maxPause, want := range map[time.Duration]time.Duration{24 * time.Hour: time.Hour, time.Minute: time.Minute} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		t.Cleanup(srv.Close)
		throttle := New(srv.Client().Transport, srv.Listener.Addr().String()).
			WithSlots(1).WithQueueWait(time.Second).WithMaxPause(maxPause)
		_, err := fetch(context.Background(), &http.Client{Transport: throttle}, srv.URL)
		var busy *BusyError
		if !errors.As(err, &busy) || !errors.Is(err, ErrBusy) {
			t.Fatalf("error = %v, want a BusyError", err)
		}
		if got := time.Until(busy.Until); got > want || got < want-10*time.Second {
			t.Errorf("pause ends in %v, want %v", got, want)
		}
		if got := calls.Load(); got != 1 {
			t.Errorf("host saw %d requests, want 1", got)
		}
	}
}

// TestWaitResumeLonger checks a pause made longer while a request waits holds
// that request too.
func TestWaitResumeLonger(t *testing.T) {
	t.Parallel()
	th := New(http.DefaultTransport, "www.wikidata.org")
	th.pause(50 * time.Millisecond)
	longer := time.Now().Add(300 * time.Millisecond)
	time.AfterFunc(10*time.Millisecond, func() { th.pause(time.Until(longer)) })
	if err := th.waitResume(context.Background(), time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("waitResume: %v", err)
	}
	if early := time.Until(longer); early > 5*time.Millisecond {
		t.Errorf("went on %v before the longer pause ended", early)
	}
}

// TestThrottleReadsAPIErrors checks an error MediaWiki sends as a 200 is never
// passed on or stored as an answer, and that a missing page still is.
func TestThrottleReadsAPIErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Code       string
		WantStatus int
		WantCalls  int32
	}{{ // Test 0: No error.
		WantStatus: http.StatusOK, WantCalls: 1,
	}, { // Test 1: A page that does not exist is an answer, and is stored.
		Code: "missingtitle", WantStatus: http.StatusOK, WantCalls: 1,
	}, { // Test 2: So is an item that does not exist.
		Code: "no-such-entity", WantStatus: http.StatusOK, WantCalls: 1,
	}, { // Test 3: A database that is behind is asked again, and never stored.
		Code: "maxlag", WantStatus: http.StatusServiceUnavailable, WantCalls: 2 * (maxRetries + 1),
	}, { // Test 4: An internal error is not stored.
		Code: "internal_api_error_DBQueryError", WantStatus: http.StatusBadGateway, WantCalls: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if test.Code != "" {
					w.Header().Set(apiErrorHeader, test.Code)
					w.Header().Set("Retry-After", "0")
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			th := New(srv.Client().Transport, srv.Listener.Addr().String())
			client := &http.Client{Transport: httpcache.New(t.TempDir(), time.Hour, httpcache.WithBase(th))}
			for range 2 {
				status, err := fetch(context.Background(), client, srv.URL)
				if err != nil || status != test.WantStatus {
					t.Errorf("fetch = %d, %v, want %d", status, err, test.WantStatus)
				}
			}
			if got := calls.Load(); got != test.WantCalls {
				t.Errorf("host asked %d times, want %d", got, test.WantCalls)
			}
		})
	}
}
