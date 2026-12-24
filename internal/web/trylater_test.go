package web

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/httpcache"
)

// testAnswer returns a round tripper that answers every request with status,
// header Retry-After when retry is set, and body.
func testAnswer(status int, retry, body string) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		header := http.Header{}
		if retry != "" {
			header.Set("Retry-After", retry)
		}
		return &http.Response{StatusCode: status, Header: header, Request: r,
			Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

// testOutages are the ways TMDB can fail to answer, by name.
func testOutages() map[string]http.RoundTripper {
	return map[string]http.RoundTripper{
		"timeout": roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		}),
		"429":         testAnswer(http.StatusTooManyRequests, "", ""),
		"500":         testAnswer(http.StatusInternalServerError, "", ""),
		"503":         testAnswer(http.StatusServiceUnavailable, "", ""),
		"refused key": testAnswer(http.StatusUnauthorized, "", ""),
		"unreadable":  testAnswer(http.StatusOK, "", "<html>oops</html>"),
	}
}

// TestTitleOutageTryLater checks a title TMDB cannot be asked about, with
// nothing stored, answers a 503 that no cache keeps and names its kind.
func TestTitleOutageTryLater(t *testing.T) {
	t.Parallel()
	pages := map[string]string{
		"/movie/1-heat":           "This film page isn't loading right now",
		"/movie?id=1":             "This film page isn't loading right now",
		"/movie?q=Heat":           "This film page isn't loading right now",
		"/movie?imdb=tt0113277":   "This page isn't loading right now",
		"/tv/77-night-shift":      "This series page isn't loading right now",
		"/person?id=5":            "This person's page isn't loading right now",
		"/person?q=Mann":          "This search isn't loading right now",
		"/tv?q=Night+Shift&x=%22": "This series page isn't loading right now",
	}
	for name, outage := range testOutages() {
		for path, heading := range pages {
			t.Run(name+path, func(t *testing.T) {
				t.Parallel()
				routes := newTestServerOver(t, func(http.RoundTripper) http.RoundTripper {
					return httpcache.New(t.TempDir(), time.Hour, httpcache.WithBase(outage))
				}).Routes()
				rec := httptest.NewRecorder()
				routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503", rec.Code)
				}
				if got := rec.Header().Get("Retry-After"); got != "300" {
					t.Errorf("Retry-After = %q, want 300", got)
				}
				if got := rec.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", got)
				}
				body := html.UnescapeString(rec.Body.String())
				again := `<a class="btn-primary" href="` + path + `">Try again</a>`
				for _, want := range []string{"<h1>" + heading + "</h1>", "reach our film database", again, `id="search-input"`} {
					if !strings.Contains(body, want) {
						t.Errorf("body lacks %q", want)
					}
				}
			})
		}
	}
}

// TestTryLaterWait checks a longer wait TMDB names is passed on and a shorter
// one is not.
func TestTryLaterWait(t *testing.T) {
	t.Parallel()
	for testNum, test := range []struct{ Retry, WantRetry string }{
		{Retry: "900", WantRetry: "900"},
		{Retry: "5", WantRetry: "300"},
	} {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			routes := newTestServerOver(t, func(http.RoundTripper) http.RoundTripper {
				return testAnswer(http.StatusTooManyRequests, test.Retry, "")
			}).Routes()
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/movie/1-heat", nil))
			if got := rec.Header().Get("Retry-After"); got != test.WantRetry {
				t.Errorf("Retry-After = %q, want %q", got, test.WantRetry)
			}
		})
	}
}

// TestTitleOutageServesOldAnswer checks a title whose stored answer has gone
// stale is still drawn from it while TMDB is out of reach, and not kept.
func TestTitleOutageServesOldAnswer(t *testing.T) {
	t.Parallel()
	for name, outage := range testOutages() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var down atomic.Bool
			routes := newTestServerOver(t, func(base http.RoundTripper) http.RoundTripper {
				// Another host's long window keeps a sweep from removing the stale answers.
				return httpcache.New(t.TempDir(), time.Nanosecond, httpcache.WithHostTTL("other.example", time.Hour),
					httpcache.WithBase(roundTripFunc(func(r *http.Request) (*http.Response, error) {
						if down.Load() {
							return outage.RoundTrip(r)
						}
						return base.RoundTrip(r)
					})))
			}).Routes()
			get := func(path string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				return rec
			}
			paths := []string{"/movie/1-heat", "/tv/77-night-shift", "/person?id=5", "/person?q=Mann", "/movie?imdb=tt0113277"}
			last := len(paths) - 1
			for _, path := range paths {
				if rec := get(path); rec.Code >= http.StatusBadRequest {
					t.Fatalf("GET %s before the outage = %d", path, rec.Code)
				}
			}
			down.Store(true)
			for range 2 {
				for _, path := range paths[:last] {
					rec := get(path)
					if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
						t.Errorf("GET %s = %d %q, want 200 no-store", path, rec.Code, rec.Header().Get("Cache-Control"))
					}
				}
				if rec := get(paths[last]); rec.Header().Get("Location") != "/movie/1-heat" {
					t.Errorf("GET %s = %d to %q, want the film", paths[last], rec.Code, rec.Header().Get("Location"))
				}
			}
		})
	}
}

// TestTitleNotFoundStays checks TMDB's own "not found" is still a 404.
func TestTitleNotFoundStays(t *testing.T) {
	t.Parallel()
	routes := newTestServerOver(t, func(http.RoundTripper) http.RoundTripper {
		return testAnswer(http.StatusNotFound, "", `{"status_code":34}`)
	}).Routes()
	for _, path := range []string{"/movie/1-heat", "/tv/77-night-shift", "/movie?imdb=tt0113277", "/person?id=5"} {
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Retry-After") != "" {
			t.Errorf("GET %s = %d, Retry-After %q, want a plain 404", path, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
}

// TestPersonSearchKeepsWords checks a people search that failed keeps the words
// typed, and that one that worked and found nobody still says so.
func TestPersonSearchKeepsWords(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		Answer     http.RoundTripper
		WantStatus int
		Want       string
	}{
		"failed": {testAnswer(http.StatusInternalServerError, "", ""), http.StatusServiceUnavailable, `value="Zed Nobody"`},
		"nobody": {testAnswer(http.StatusOK, "", `{"results":[]}`), http.StatusNotFound, "No person found for"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			routes := newTestServerOver(t, func(http.RoundTripper) http.RoundTripper { return test.Answer }).Routes()
			rec := get(t, routes, "/person?q=Zed+Nobody", "Safari")
			if rec.Code != test.WantStatus || !strings.Contains(rec.Body.String(), test.Want) {
				t.Errorf("answer = %d, want %d with %q", rec.Code, test.WantStatus, test.Want)
			}
		})
	}
}
