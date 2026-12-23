package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestVisitorLimit checks a burst, the steady rate after it, and that
// visitors do not spend each other's pages.
func TestVisitorLimit(t *testing.T) {
	t.Parallel()
	limit := newVisitorLimit(10)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	limit.now = func() time.Time { return now }
	spend := func(visitor string, tries int) int {
		allowed := 0
		for range tries {
			if limit.Allow(visitor) {
				allowed++
			}
		}
		return allowed
	}
	if got := spend("a", visitorBurst+20); got != visitorBurst {
		t.Errorf("first burst allowed %d pages, want %d", got, visitorBurst)
	}
	if got := spend("b", 1); got != 1 {
		t.Error("a second visitor was refused for the first one's pages")
	}
	now = now.Add(2 * time.Second)
	if got := spend("a", 50); got != 2*visitorRate {
		t.Errorf("two seconds later allowed %d pages, want %d", got, 2*visitorRate)
	}
	now = now.Add(time.Hour)
	if got := spend("a", visitorBurst+20); got != visitorBurst {
		t.Errorf("an hour later allowed %d pages, want %d", got, visitorBurst)
	}
}

// TestVisitorLimitBounded checks a flood of visitors never grows the map past
// its cap, and that rested visitors are forgotten before a spent one.
func TestVisitorLimitBounded(t *testing.T) {
	t.Parallel()
	limit := newVisitorLimit(100)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	limit.now = func() time.Time { return now }
	for i := range 99 {
		limit.Allow(fmt.Sprint(i))
	}
	now = now.Add(time.Minute)
	for limit.Allow("spent") {
		continue
	}
	limit.Allow("new")
	if limit.Allow("spent") {
		t.Error("making room forgot a visitor who had spent their pages")
	}
	for i := range 1000 {
		limit.Allow(fmt.Sprint("flood", i))
		if len(limit.visitors) > 100 {
			t.Fatalf("%d visitors remembered, want at most 100", len(limit.visitors))
		}
	}
}

// TestVisitorOf checks whose address counts, with and without the edge proxy.
func TestVisitorOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Remote     string
		Header     string
		TrustEdge  bool
		WantResult string
	}{{ // Test 0: The connection's own address.
		Remote: "192.0.2.1:4000", WantResult: "192.0.2.1",
	}, { // Test 1: A header is not believed without the edge.
		Remote: "192.0.2.1:4000", Header: "198.51.100.7", WantResult: "192.0.2.1",
	}, { // Test 2: The edge names the visitor.
		Remote: "192.0.2.1:4000", Header: "198.51.100.7", TrustEdge: true, WantResult: "198.51.100.7",
	}, { // Test 3: The edge names nobody.
		Remote: "192.0.2.1:4000", TrustEdge: true, WantResult: "192.0.2.1",
	}, { // Test 4: An IPv6 home counts once.
		Remote: "[2001:db8:1:2:3:4:5:6]:4000", WantResult: "2001:db8:1:2::/64",
	}, { // Test 5: An IPv4 address in IPv6 form is the same visitor.
		Remote: "[::ffff:192.0.2.1]:4000", WantResult: "192.0.2.1",
	}, { // Test 6: An address that does not parse still counts as one.
		Remote: "pipe", WantResult: "pipe",
	}}
	for testNum, test := range tests {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = test.Remote
		if test.Header != "" {
			r.Header.Set(visitorHeader, test.Header)
		}
		if got := visitorOf(r, test.TrustEdge); got != test.WantResult {
			t.Errorf("test %d: visitorOf = %q, want %q", testNum, got, test.WantResult)
		}
	}
}

// TestLimitVisitors checks pages are counted and refused past the burst, and
// files for machines never are.
func TestLimitVisitors(t *testing.T) {
	t.Parallel()
	handler := LimitVisitors(false, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for range visitorBurst * 3 {
		if rec := get(t, handler, "/static/style.css", "Safari"); rec.Code != http.StatusOK {
			t.Fatalf("static file = %d, want 200", rec.Code)
		}
	}
	var last *httptest.ResponseRecorder
	for range visitorBurst * 3 {
		last = get(t, handler, "/movie/1-heat", "Safari")
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Errorf("past the burst = %d, Retry-After %q, want a 429 with one", last.Code, last.Header().Get("Retry-After"))
	}
	for _, path := range []string{"/robots.txt", "/sitemap.xml"} {
		if rec := get(t, handler, path, "Safari"); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d for a visitor past the limit, want 200", path, rec.Code)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("LimitVisitors(nil) did not panic")
		}
	}()
	LimitVisitors(false, nil)
}
