package web

import (
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	// visitorRate is how many pages a second one visitor may ask for once
	// the burst is spent.
	visitorRate = 5
	// visitorBurst is how many pages a visitor may ask for at once.
	visitorBurst = 60
	// maxVisitors caps the visitors remembered at once.
	maxVisitors = 20_000
	// visitorHeader names the visitor's address when the edge proxy forwards
	// a request.
	visitorHeader = "CF-Connecting-IP"
)

// allowance is what one visitor has left to spend.
type allowance struct {
	// left is how many pages the visitor may still ask for.
	left float64
	// at is when left was last counted.
	at time.Time
}

// visitorLimit holds each visitor to a steady rate of pages with room for a
// burst. It is safe for concurrent use.
type visitorLimit struct {
	// now returns the current time and is replaced in tests.
	now func() time.Time
	// max caps the visitors remembered.
	max int
	// mu guards visitors.
	mu sync.Mutex
	// visitors maps a visitor to what they have left.
	visitors map[string]allowance
}

// newVisitorLimit returns a limit that remembers up to limit visitors.
func newVisitorLimit(limit int) *visitorLimit {
	return &visitorLimit{now: time.Now, max: limit, visitors: map[string]allowance{}}
}

// Allow spends one page for visitor, and reports false when none is left.
func (l *visitorLimit) Allow(visitor string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	a, known := l.visitors[visitor]
	if !known {
		l.makeRoom(now)
		a = allowance{left: visitorBurst, at: now}
	}
	a.left = min(visitorBurst, a.left+now.Sub(a.at).Seconds()*visitorRate)
	a.at = now
	allowed := a.left >= 1
	if allowed {
		a.left--
	}
	l.visitors[visitor] = a
	return allowed
}

// makeRoom keeps space for one more visitor. It forgets those whose burst is
// whole again, who lose nothing by it, and then arbitrary ones down to nine
// tenths of the cap, so a flood of new addresses does not search the whole
// map on every request. The caller holds mu.
func (l *visitorLimit) makeRoom(now time.Time) {
	if len(l.visitors) < l.max {
		return
	}
	for visitor, a := range l.visitors {
		if a.left+now.Sub(a.at).Seconds()*visitorRate >= visitorBurst {
			delete(l.visitors, visitor)
		}
	}
	for visitor := range l.visitors {
		if len(l.visitors) <= l.max*9/10 {
			return
		}
		delete(l.visitors, visitor)
	}
}

// visitorOf returns who sent a request: the address the edge proxy names when
// trustEdge is set, or the connection's own. An IPv6 address counts by its
// /64, which is what one home or phone is given.
func visitorOf(r *http.Request, trustEdge bool) string {
	raw := ""
	if trustEdge {
		raw = r.Header.Get(visitorHeader)
	}
	if raw == "" {
		raw = r.RemoteAddr
		if host, _, err := net.SplitHostPort(raw); err == nil {
			raw = host
		}
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return raw
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if home, err := addr.Prefix(64); err == nil {
			return home.String()
		}
	}
	return addr.String()
}

// LimitVisitors holds each visitor to a steady rate of pages, answering 429
// past it. Static files, robots.txt, and the sitemap are not counted. Set
// trustEdge only when every request is known to come through the edge proxy,
// since anyone else could name any address they like.
func LimitVisitors(trustEdge bool, next http.Handler) http.Handler {
	if next == nil {
		panic("LimitVisitors: handler required")
	}
	limit := newVisitorLimit(maxVisitors)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !machinePath(r.URL.Path) && !limit.Allow(visitorOf(r, trustEdge)) {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Too many pages at once. Try again in a moment.", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
