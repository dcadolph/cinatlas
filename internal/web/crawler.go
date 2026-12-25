package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/dcadolph/cinatlas/internal/httpcache"
)

const (
	// crawlerMaxAge lets a crawler keep its answer for a day. The edge never
	// stores it, so no visitor is given a crawler's older copy.
	crawlerMaxAge = "private, max-age=86400"
	// crawlerRetry is how many seconds a crawler waits before asking again
	// for a page that is not ready.
	crawlerRetry = "3600"
	// crawlerRenders is how many pages are drawn for crawlers at once.
	crawlerRenders = 2
)

// crawlerMarks are the words that give a crawler away in its user agent.
var crawlerMarks = []string{"bot", "crawl", "spider", "slurp", "externalagent"}

// notCrawlers are user agents that carry a crawler's mark and are not one:
// the fetchers that draw a link's preview for a person who shared it, and a
// make of phone.
var notCrawlers = []string{
	"twitterbot", "slackbot", "discordbot", "linkedinbot", "telegrambot", "whatsapp",
	"facebookexternalhit", "cubot",
}

// crawlerBarred lists the paths robots.txt keeps crawlers out of. Each also
// covers what is under it.
var crawlerBarred = []string{"/search", "/find", "/fit", "/watch", "/sin", "/globe", "/people/suggest",
	"/play/day", "/play/guess", "/play/share", "/near/here"}

// isCrawler reports whether a user agent is a search engine's or another
// crawler's, and not a person's browser or link preview.
func isCrawler(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	for _, name := range notCrawlers {
		if strings.Contains(ua, name) {
			return false
		}
	}
	for _, mark := range crawlerMarks {
		if strings.Contains(ua, mark) {
			return true
		}
	}
	return false
}

// barredPath reports whether robots.txt keeps crawlers out of path.
func barredPath(path string) bool {
	for _, barred := range crawlerBarred {
		if path == barred || strings.HasPrefix(path, barred+"/") {
			return true
		}
	}
	return false
}

// machinePath reports whether path is a file made for machines or browsers,
// not a page.
func machinePath(path string) bool {
	return strings.HasPrefix(path, "/static/") || path == "/robots.txt" || strings.HasPrefix(path, "/sitemap")
}

// serveCrawlers answers crawlers without asking any source: from a saved
// page, or from one drawn out of stored answers. A page those cannot fill is
// a 503, so a crawler never records a short page and never costs a lookup. A
// title refused that way is noted for the filler, and one saved at another
// address leads there. A
// place's page is never one: all it says is in memory, so it waits its turn
// and goes out without the pictures that are not stored. Everyone else goes to
// next.
func (s *Server) serveCrawlers(next http.Handler) http.Handler {
	renders := make(chan struct{}, crawlerRenders)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if machinePath(r.URL.Path) || !isCrawler(r.UserAgent()) {
			next.ServeHTTP(w, r)
			return
		}
		if barredPath(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Crawlers are kept out of this page by robots.txt.", http.StatusForbidden)
			return
		}
		if s.pages != nil && r.URL.RawQuery == "" {
			if body, ok := s.pages.Get(r.URL.Path); ok {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", crawlerMaxAge)
				_, _ = w.Write(body)
				return
			}
			if to := s.savedTitle(r.URL.Path); to != "" && to != r.URL.Path {
				w.Header().Set("Cache-Control", crawlerMaxAge)
				http.Redirect(w, r, to, http.StatusMovedPermanently)
				return
			}
		}
		refuse := func() {
			if r.URL.RawQuery == "" {
				s.noteRefused(r.URL.Path)
			}
			crawlerNotReady(w)
		}
		place := placeAddress(r.URL.Path)
		if !takeRender(r.Context(), renders, place) {
			refuse()
			return
		}
		defer func() { <-renders }()
		drawn := storedRender(next, r)
		if !drawn.OK || drawn.Missing > 0 && !place {
			refuse()
			return
		}
		for name, values := range drawn.Header() {
			w.Header()[name] = values
		}
		if drawn.Code < http.StatusBadRequest {
			w.Header().Set("Cache-Control", crawlerMaxAge)
		}
		w.WriteHeader(drawn.Code)
		_, _ = drawn.Body.WriteTo(w)
	})
}

// placeAddress reports whether path is a place's own page.
func placeAddress(path string) bool {
	return strings.HasPrefix(path, "/place/") && path != "/place/films"
}

// takeRender takes a place among the pages being drawn, and reports false when
// there is none. With wait set it holds on for one until ctx ends.
func takeRender(ctx context.Context, renders chan struct{}, wait bool) bool {
	select {
	case renders <- struct{}{}:
		return true
	default:
	}
	if !wait {
		return false
	}
	select {
	case renders <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// storedPage is a page drawn from stored answers alone.
type storedPage struct {
	// ResponseRecorder holds the page.
	*httptest.ResponseRecorder
	// Missing counts the answers that were not stored.
	Missing int
	// OK is false when the page failed, or says it is too short to keep.
	OK bool
}

// storedRender answers r through next from stored answers alone.
func storedRender(next http.Handler, r *http.Request) storedPage {
	ctx, stored := httpcache.StoredOnly(r.Context())
	rec := httptest.NewRecorder()
	next.ServeHTTP(rec, r.WithContext(ctx))
	short := rec.Code == http.StatusOK && rec.Header().Get("Cache-Control") == "no-store"
	return storedPage{
		ResponseRecorder: rec, Missing: stored.Missing(),
		OK: !short && rec.Code < http.StatusInternalServerError,
	}
}

// crawlerNotReady asks a crawler to come back later.
func crawlerNotReady(w http.ResponseWriter) {
	w.Header().Set("Retry-After", crawlerRetry)
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "This page is not ready yet.", http.StatusServiceUnavailable)
}
