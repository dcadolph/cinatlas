package wikipedia

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
)

// newAPI returns a fake action API serving canned sections, links, and coordinates.
func newAPI(t *testing.T, sections, links, coords string) *HTTPClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("prop") == "sections":
			_, _ = w.Write([]byte(sections))
		case q.Get("prop") == "links|wikitext":
			_, _ = w.Write([]byte(links))
		case strings.HasPrefix(q.Get("prop"), "coordinates"):
			_, _ = w.Write([]byte(coords))
		default:
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
}

// TestFilmingLocations checks the full mine: section match, link collection,
// coordinate batch, coordinate-less links dropped, article order preserved.
func TestFilmingLocations(t *testing.T) {
	t.Parallel()
	c := newAPI(t,
		`{"parse":{"sections":[{"index":"2","line":"Plot"},{"index":"5","line":"Filming"}]}}`,
		`{"parse":{"links":[`+
			`{"ns":0,"title":"Venice, Los Angeles","exists":true},`+
			`{"ns":0,"title":"Michael Mann","exists":true},`+
			`{"ns":0,"title":"Broadway (Los Angeles)","exists":true},`+
			`{"ns":14,"title":"Category:Films","exists":true}],`+
			`"wikitext":"[[Michael Mann]] shot the film in [[Venice, Los Angeles|Venice]] `+
			`and on [[Broadway (Los Angeles)|Broadway]]."}}`,
		`{"query":{"pages":[`+
			`{"title":"Broadway (Los Angeles)","coordinates":[{"lat":34.04,"lon":-118.25}]},`+
			`{"title":"Michael Mann"},`+
			`{"title":"Venice, Los Angeles","pageprops":{"wikibase_item":"Q1011063"},`+
			`"coordinates":[{"lat":33.985,"lon":-118.47}]}]}}`,
	)
	got, err := c.FilmingLocations(context.Background(), "Heat_(1995_film)")
	if err != nil {
		t.Fatalf("FilmingLocations: %v", err)
	}
	const link = "https://en.wikipedia.org/wiki/Heat_(1995_film)#Filming"
	venice := model.ResolvedLocation("Venice, Los Angeles", "wikipedia", 33.985, -118.47)
	venice.SourceURL, venice.Item = link, "Q1011063"
	broadway := model.ResolvedLocation("Broadway (Los Angeles)", "wikipedia", 34.04, -118.25)
	broadway.SourceURL = link
	want := []model.Location{venice, broadway}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FilmingLocations\n got %+v\nwant %+v", got, want)
	}
}

// TestNoFilmingSection checks that an article without a matching section
// yields nothing without error.
func TestNoFilmingSection(t *testing.T) {
	t.Parallel()
	c := newAPI(t,
		`{"parse":{"sections":[{"index":"1","line":"Plot"},{"index":"2","line":"Reception"}]}}`,
		`{}`, `{}`,
	)
	got, err := c.FilmingLocations(context.Background(), "Some_Film")
	if err != nil || got != nil {
		t.Errorf("FilmingLocations = %v, %v, want nil, nil", got, err)
	}
}

// TestEmptyTitle checks that a blank title makes no request.
func TestEmptyTitle(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("request made for a blank title")
	}))
	t.Cleanup(srv.Close)
	c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
	got, err := c.FilmingLocations(context.Background(), " ")
	if err != nil || got != nil {
		t.Errorf("FilmingLocations(blank) = %v, %v, want nil, nil", got, err)
	}
}

// TestGetRetries checks that a request Wikipedia turns away is retried after
// the wait it names, and that a run of refusals ends in an error.
func TestGetRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want      error
		Refusals  int32
		Status    int
		WantCalls int32
	}{{ // Test 0: One refusal, then success.
		Refusals: 1, Status: http.StatusTooManyRequests, WantCalls: 2, Want: nil,
	}, { // Test 1: Unavailable is retried the same way.
		Refusals: 2, Status: http.StatusServiceUnavailable, WantCalls: 3, Want: nil,
	}, { // Test 2: Refusals past the retry budget fail.
		Refusals: 10, Status: http.StatusTooManyRequests, WantCalls: maxRetries + 1, Want: ErrRequest,
	}, { // Test 3: Other failures are not retried.
		Refusals: 10, Status: http.StatusBadRequest, WantCalls: 1, Want: ErrRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) <= test.Refusals {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(test.Status)
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
			var out struct{}
			err := c.get(context.Background(), nil, &out)
			if !errors.Is(err, test.Want) {
				t.Errorf("get() error = %v, want %v", err, test.Want)
			}
			if got := calls.Load(); got != test.WantCalls {
				t.Errorf("get() made %d calls, want %d", got, test.WantCalls)
			}
		})
	}
}

// TestGetCapsInFlight checks that no more than maxInFlight requests reach
// Wikipedia at once, however many callers there are.
func TestGetCapsInFlight(t *testing.T) {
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
		time.Sleep(20 * time.Millisecond)
		now.Add(-1)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out struct{}
			if err := c.get(context.Background(), nil, &out); err != nil {
				t.Errorf("get(): %v", err)
			}
		}()
	}
	wg.Wait()
	if got := peak.Load(); got > maxInFlight {
		t.Errorf("peak in flight = %d, want at most %d", got, maxInFlight)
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

// TestFilmingLocationsSkipsRedirects checks that a section link reaching a
// page through a redirect, as citation links such as "OCLC (identifier)" do,
// yields no place, while a large state linked directly comes back marked wide.
func TestFilmingLocationsSkipsRedirects(t *testing.T) {
	t.Parallel()
	c := newAPI(t,
		`{"parse":{"sections":[{"index":"3","line":"Production"}]}}`,
		`{"parse":{"links":[`+
			`{"ns":0,"title":"Rio de Janeiro","exists":true},`+
			`{"ns":0,"title":"OCLC (identifier)","exists":true},`+
			`{"ns":0,"title":"New Mexico","exists":true}],`+
			`"wikitext":"It was filmed in [[Rio de Janeiro]], [[OCLC (identifier)|OCLC]], `+
			`and [[New Mexico]]."}}`,
		`{"query":{"redirects":[{"from":"OCLC (identifier)","to":"OCLC"}],"pages":[`+
			`{"title":"OCLC","coordinates":[{"lat":40.1,"lon":-83.1,"type":"landmark","dim":"1000"}]},`+
			`{"title":"New Mexico","coordinates":[{"lat":34.5,"lon":-106,"type":"adm1st","dim":"1000000"}]},`+
			`{"title":"Rio de Janeiro","coordinates":[{"lat":-22.9,"lon":-43.2,"dim":"1000"}]}]}}`,
	)
	got, err := c.FilmingLocations(context.Background(), "City_of_God_(2002_film)")
	if err != nil {
		t.Fatalf("FilmingLocations: %v", err)
	}
	const link = "https://en.wikipedia.org/wiki/City_of_God_(2002_film)#Production"
	newMexico := model.ResolvedLocation("New Mexico", "wikipedia", 34.5, -106)
	newMexico.Wide, newMexico.SourceURL = true, link
	rio := model.ResolvedLocation("Rio de Janeiro", "wikipedia", -22.9, -43.2)
	rio.SourceURL = link
	want := []model.Location{rio, newMexico}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestArticleURL checks article links: underscores for spaces, plain
// parentheses and colons as Wikipedia writes them, and only link-breaking
// characters escaped.
func TestArticleURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Title   string
		Section string
		Want    string
	}{
		{ // Test 0: An article at its filming section.
			Title: "Avengers: Doomsday", Section: "Filming",
			Want: "https://en.wikipedia.org/wiki/Avengers:_Doomsday#Filming",
		},
		{ // Test 1: Parentheses stay, and no section adds no anchor.
			Title: "Heat_(1995_film)", Section: " ",
			Want: "https://en.wikipedia.org/wiki/Heat_(1995_film)",
		},
		{ // Test 2: A question mark and a percent sign are escaped.
			Title: "What? 100% Real", Section: "Filming and production",
			Want: "https://en.wikipedia.org/wiki/What%3F_100%25_Real#Filming_and_production",
		},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := ArticleURL(test.Title, test.Section); got != test.Want {
				t.Errorf("ArticleURL(%q, %q) = %q, want %q", test.Title, test.Section, got, test.Want)
			}
		})
	}
}
