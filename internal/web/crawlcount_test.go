package web

import (
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestCrawlCount checks crawler answers are counted by kind of page and
// status, and that nobody else's are.
func TestCrawlCount(t *testing.T) {
	t.Parallel()
	count := NewCrawlCount()
	site := count.Count(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie/2-late":
			crawlerNotReady(w)
		case "/place/gone":
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte("page"))
		}
	}))
	for _, path := range []string{
		"/place/austin", "/place/austin", "/place/gone", "/movie/1-heat", "/movie/2-late",
		"/tv/3-lost", "/robots.txt", "/", "/place", "/place/films?q=x", "/person?id=5",
	} {
		get(t, site, path, googlebot)
	}
	get(t, site, "/place/austin", "Safari")
	want := map[string]int{
		"place_200": 2, "place_404": 1, "title_200": 2, "title_503": 1, "file_200": 1, "other_200": 2, "query_200": 2,
	}
	if diff := cmp.Diff(want, count.Totals()); diff != "" {
		t.Errorf("totals mismatch (-want +got):\n%s", diff)
	}
}
