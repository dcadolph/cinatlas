package web

import (
	"compress/gzip"
	"net/http"
	"strings"
)

// staticMaxAge is how long clients may cache static assets. Embedded files
// carry no modtime, so without this header every page view refetches them.
const staticMaxAge = "public, max-age=86400"

// robotsTxt keeps crawlers out of the search pages, whose addresses never
// end, out of the globe, which is the most expensive page to serve, out of
// After dark, and out of every address with a question mark. The place pages
// are closed too, until a refresh on the host has been seen to leave memory for
// the crawlers they will bring. The other pages with an address of their own
// are open, and the sitemap lists them.
const robotsTxt = `User-agent: *
Allow: /static/
Disallow: /search
Disallow: /find
Disallow: /fit
Disallow: /watch
Disallow: /sin
Disallow: /globe
Disallow: /people
Disallow: /place
Disallow: /play/day
Disallow: /play/guess
Disallow: /play/share
Disallow: /near/here
Disallow: /*?

Sitemap: ` + siteURL + `/sitemap.xml
`

// robotsMaxAge is how long the edge keeps the crawl policy. Kept for a day, a
// change to it took most of a day to reach anyone.
const robotsMaxAge = "public, max-age=600"

// handleRobots serves the crawl policy.
func (s *Server) handleRobots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", robotsMaxAge)
	_, _ = w.Write([]byte(robotsTxt))
}

// gzipWriter compresses the response body and drops the Content-Length the
// inner handler computed for the uncompressed form.
type gzipWriter struct {
	http.ResponseWriter
	// gz is the compressor wrapping the underlying writer.
	gz *gzip.Writer
}

// WriteHeader strips the stale Content-Length before the status goes out.
func (w *gzipWriter) WriteHeader(status int) {
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(status)
}

// Write sends the bytes through the compressor.
func (w *gzipWriter) Write(b []byte) (int, error) {
	return w.gz.Write(b)
}

// compress gzips responses for clients that accept it. Everything cinatlas
// serves itself is text, since posters and backdrops ride TMDB's CDN, so the
// whole surface compresses well. Range requests are flattened to full
// responses, which no text client cares about and keeps the encoding simple.
// Link pictures pass through, since a PNG is compressed already.
func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, cardFolder) || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("Range")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gz := gzip.NewWriter(w)
		defer func() { _ = gz.Close() }()
		next.ServeHTTP(&gzipWriter{ResponseWriter: w, gz: gz}, r)
	})
}
