package web

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// crawlLogEvery is how often the count of crawler answers is logged.
const crawlLogEvery = 10 * time.Minute

// CrawlCount counts the answers crawlers were given, by kind of page and
// status. It keeps totals only, never an address or who asked.
type CrawlCount struct {
	// mu guards answers.
	mu sync.Mutex
	// answers counts by kind of page and status, e.g. "place_200".
	answers map[string]int
}

// NewCrawlCount returns an empty count.
func NewCrawlCount() *CrawlCount {
	return &CrawlCount{answers: make(map[string]int)}
}

// Count counts the answers next gives crawlers. Everyone else passes through
// untouched.
func (c *CrawlCount) Count(next http.Handler) http.Handler {
	if next == nil {
		panic("CrawlCount.Count: handler required")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isCrawler(r.UserAgent()) {
			next.ServeHTTP(w, r)
			return
		}
		kind := crawlKind(r.URL)
		noted := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(noted, r)
		c.add(kind, noted.status)
	})
}

// add counts one answer.
func (c *CrawlCount) add(kind string, status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers[kind+"_"+strconv.Itoa(status)]++
}

// Totals returns the counts since the start, by kind of page and status.
func (c *CrawlCount) Totals() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.answers)
}

// Run logs the totals since the start at every interval in which a crawler
// came, until ctx ends.
func (c *CrawlCount) Run(ctx context.Context, log *slog.Logger) {
	tick := time.NewTicker(crawlLogEvery)
	defer tick.Stop()
	var last map[string]int
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		totals := c.Totals()
		if maps.Equal(totals, last) {
			continue
		}
		last = totals
		log.Info("crawler answers", crawlAttrs(totals)...)
	}
}

// crawlAttrs returns totals as log attributes in a steady order.
func crawlAttrs(totals map[string]int) []any {
	var out []any
	for _, key := range slices.Sorted(maps.Keys(totals)) {
		out = append(out, slog.Int(key, totals[key]))
	}
	return out
}

// crawlKind names the kind of page at address: a place, a title, a file made
// for machines, any other page, or one with a question mark, which robots.txt
// keeps crawlers out of.
func crawlKind(address *url.URL) string {
	path := address.Path
	switch {
	case address.RawQuery != "":
		return "query"
	case placeAddress(path):
		return "place"
	case strings.HasPrefix(path, "/movie/"), strings.HasPrefix(path, "/tv/"):
		return "title"
	case machinePath(path):
		return "file"
	default:
		return "other"
	}
}

// statusWriter remembers the status an answer went out with.
type statusWriter struct {
	http.ResponseWriter
	// status is the answer's status, 200 until another is written.
	status int
	// wrote is set once the status is out.
	wrote bool
}

// WriteHeader remembers the first status written.
func (w *statusWriter) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write marks the status as out, since a body sends a 200 when none was set.
func (w *statusWriter) Write(body []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(body)
}

// Unwrap returns the writer underneath, for http.ResponseController.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
