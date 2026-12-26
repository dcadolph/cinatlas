package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// googlebot is a crawler's user agent.
const googlebot = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"

// get asks handler for path as the given user agent.
func get(t *testing.T, handler http.Handler, path, userAgent string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("User-Agent", userAgent)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestIsCrawler checks crawlers are told from browsers and link previews.
func TestIsCrawler(t *testing.T) {
	t.Parallel()
	tests := []struct {
		UserAgent  string
		WantResult bool
	}{ // Tests 0 to 5: Crawlers.
		{UserAgent: googlebot, WantResult: true},
		{UserAgent: "Mozilla/5.0 (compatible; bingbot/2.0)", WantResult: true},
		{UserAgent: "Mozilla/5.0 (compatible; Baiduspider/2.0)", WantResult: true},
		{UserAgent: "Mozilla/5.0 (compatible; Yahoo! Slurp)", WantResult: true},
		{UserAgent: "GPTBot/1.2", WantResult: true},
		{UserAgent: "meta-externalagent/1.1", WantResult: true},
		// Tests 6 to 8: Link previews act for a person.
		{UserAgent: "Twitterbot/1.0"},
		{UserAgent: "facebookexternalhit/1.1"},
		{UserAgent: "Slackbot-LinkExpanding 1.0"},
		// Tests 9 to 11: People, one with a phone named like a crawler.
		{UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) Safari/604.1"},
		{UserAgent: "Mozilla/5.0 (Linux; Android 13; CUBOT KINGKONG 9) Chrome/120"},
		{UserAgent: ""},
	}
	for testNum, test := range tests {
		if got := isCrawler(test.UserAgent); got != test.WantResult {
			t.Errorf("test %d: isCrawler(%q) = %v, want %v", testNum, test.UserAgent, got, test.WantResult)
		}
	}
}

// TestCrawlersNeverAskSources checks what a crawler is given for each kind of
// page while nothing is stored, and that no source is asked for any of it.
func TestCrawlersNeverAskSources(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path       string
		WantStatus int
		WantRetry  string
	}{{ // Test 0: A title with nothing stored is not ready, not missing.
		Path: "/movie/1-heat", WantStatus: http.StatusServiceUnavailable, WantRetry: crawlerRetry,
	}, { // Test 1: The home page draws from memory.
		Path: "/", WantStatus: http.StatusOK,
	}, { // Test 2: A page that is not there says so.
		Path: "/nothing", WantStatus: http.StatusNotFound,
	}, { // Test 3: The globe's shared lookups are out of reach.
		Path: "/globe/pins?person=5", WantStatus: http.StatusForbidden,
	}, { // Test 4: So is After dark.
		Path: "/sin", WantStatus: http.StatusForbidden,
	}, { // Test 5: And search.
		Path: "/search?q=heat", WantStatus: http.StatusForbidden,
	}, { // Test 6: The crawl policy is open.
		Path: "/robots.txt", WantStatus: http.StatusOK,
	}, { // Test 7: A page whose name only starts like a barred one is not barred.
		Path: "/finder", WantStatus: http.StatusNotFound,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			server, asked := newCachedTestServer(t)
			rec := get(t, server.Routes(), test.Path, googlebot)
			if rec.Code != test.WantStatus {
				t.Errorf("GET %s = %d, want %d", test.Path, rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Retry-After"); got != test.WantRetry {
				t.Errorf("Retry-After = %q, want %q", got, test.WantRetry)
			}
			if got := asked.Load(); got != 0 {
				t.Errorf("sources asked %d times for a crawler, want 0", got)
			}
		})
	}
}

// TestCrawlerGetsStoredPage checks a crawler is given a title drawn from what
// a visitor's page left in the cache, kept out of the edge, and that a
// visitor's page is unchanged by it.
func TestCrawlerGetsStoredPage(t *testing.T) {
	t.Parallel()
	server, asked := newCachedTestServer(t)
	routes := server.Routes()
	person := get(t, routes, "/movie/1-heat", "Safari")
	if person.Code != http.StatusOK || person.Header().Get("Cache-Control") != pageMaxAge {
		t.Fatalf("visitor got %d with %q", person.Code, person.Header().Get("Cache-Control"))
	}
	before := asked.Load()
	crawler := get(t, routes, "/movie/1-heat", googlebot)
	if crawler.Code != http.StatusOK || crawler.Body.String() != person.Body.String() {
		t.Errorf("crawler got %d, want the visitor's page", crawler.Code)
	}
	if got := crawler.Header().Get("Cache-Control"); got != crawlerMaxAge {
		t.Errorf("crawler Cache-Control = %q, want %q", got, crawlerMaxAge)
	}
	moved := get(t, routes, "/movie?id=1", googlebot)
	if moved.Code != http.StatusMovedPermanently || moved.Header().Get("Location") != "/movie/1-heat" {
		t.Errorf("old address = %d to %q, want a 301", moved.Code, moved.Header().Get("Location"))
	}
	if got := asked.Load(); got != before {
		t.Errorf("sources asked %d more times for a crawler, want 0", got-before)
	}
}

// TestCrawlerNeverGetsShortPage checks a page marked too short to keep is a
// 503 for a crawler, though nothing was missing from the store.
func TestCrawlerNeverGetsShortPage(t *testing.T) {
	t.Parallel()
	server, _ := newCachedTestServer(t)
	routes := server.Routes()
	if rec := get(t, routes, "/movie/1-heat", "Safari"); rec.Code != http.StatusOK {
		t.Fatalf("visitor got %d", rec.Code)
	}
	answer, ok := server.answers.Get(heatIMDB)
	if !ok {
		t.Fatal("no answer remembered for the title")
	}
	short := *answer.located
	short.Partial = true
	server.answers.Put(heatIMDB, placeAnswer{located: &short, at: server.answers.now()})
	if rec := get(t, routes, "/movie/1-heat", googlebot); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("crawler got %d for a short page, want 503", rec.Code)
	}
}

// TestCrawlerRendersBounded checks that crawlers past the limit are turned
// away while others' pages are being drawn, and that visitors are not.
func TestCrawlerRendersBounded(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	entered, release := make(chan struct{}), make(chan struct{})
	handler := server.serveCrawlers(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			entered <- struct{}{}
			<-release
		}
	}))
	done := make(chan int, crawlerRenders)
	for range crawlerRenders {
		go func() {
			req := httptest.NewRequest(http.MethodGet, "/slow", nil)
			req.Header.Set("User-Agent", googlebot)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			done <- rec.Code
		}()
		<-entered
	}
	if rec := get(t, handler, "/", googlebot); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("crawler past the limit got %d, want 503", rec.Code)
	}
	if rec := get(t, handler, "/", "Safari"); rec.Code != http.StatusOK {
		t.Errorf("visitor got %d while crawlers wait, want 200", rec.Code)
	}
	close(release)
	for range crawlerRenders {
		if code := <-done; code != http.StatusOK {
			t.Errorf("waiting crawler got %d, want 200", code)
		}
	}
	if rec := get(t, handler, "/", googlebot); rec.Code != http.StatusOK {
		t.Errorf("crawler after the wait got %d, want 200", rec.Code)
	}
}

// posterAtlas is a fakeAtlas whose photos and posters come over the network.
type posterAtlas struct {
	fakeAtlas
	// finder finds posters.
	finder locate.IMDBFinder
	// picture finds photos.
	picture func(ctx context.Context) (*wikidata.Picture, error)
}

// At returns one title, with a poster when the finder answers.
func (p posterAtlas) At(ctx context.Context, _ string, _ locate.AtQuery) (*locate.AtResult, error) {
	hits := []wikidata.Film{{Title: "Heat", Year: 1995, IMDBID: heatIMDB}}
	return &locate.AtResult{Total: 1, Counted: 1, Movies: locate.Enrich(ctx, p.finder, hits)}, nil
}

// Picture answers from picture.
func (p posterAtlas) Picture(ctx context.Context, _ string) (*wikidata.Picture, error) {
	return p.picture(ctx)
}

// newPlaceServer returns a cached test server whose place pages ask sources
// for their pictures, and a count of the requests those sources saw.
func newPlaceServer(t *testing.T) (*Server, *atomic.Int32) {
	t.Helper()
	server, asked := newCachedTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	server.locator = posterAtlas{finder: server.tmdb, picture: func(ctx context.Context) (*wikidata.Picture, error) {
		// The photo stands behind the same store as everything else.
		if _, err := server.tmdb.WatchRegions(ctx); err != nil {
			return nil, err
		}
		return &wikidata.Picture{URL: "https://img.test/austin.jpg", Page: "https://img.test/austin"}, nil
	}}
	return server, asked
}

// TestCrawlerPlacesNeverNotReady checks a crawler is given a place's page with
// its name and titles while no picture is stored, that no source is asked, and
// that a title page stays a 503.
func TestCrawlerPlacesNeverNotReady(t *testing.T) {
	t.Parallel()
	server, asked := newPlaceServer(t)
	routes := server.Routes()
	for _, path := range []string{"/place/austin-texas", "/place/austin-texas?sort=az"} {
		rec := get(t, routes, path, googlebot)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{"Austin, Texas", `art-title">Heat<`, "hero-plain", "1995"} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s is missing %q", path, want)
			}
		}
		if strings.Contains(body, "/movie/0") {
			t.Errorf("GET %s links a title that has no page", path)
		}
	}
	if rec := get(t, routes, "/movie/1-heat", googlebot); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a title with nothing stored = %d, want 503", rec.Code)
	}
	if got := asked.Load(); got != 0 {
		t.Errorf("sources asked %d times for a crawler, want 0", got)
	}
}

// TestCrawlerPlacesWait checks a crawler asking for a place while others' pages
// are being drawn waits its turn, and gives up only when it goes away.
func TestCrawlerPlacesWait(t *testing.T) {
	t.Parallel()
	renders := make(chan struct{}, 1)
	renders <- struct{}{}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if takeRender(gone, renders, true) {
		t.Error("a crawler that went away was given a turn")
	}
	if takeRender(t.Context(), renders, false) {
		t.Error("a page that does not wait was given a turn")
	}
	got := make(chan bool)
	go func() { got <- takeRender(t.Context(), renders, true) }()
	<-renders
	if !<-got {
		t.Error("a waiting place was turned away")
	}
}

// TestPageFacts checks title and place pages state what they are about, and
// that text cannot end the script it sits in.
func TestPageFacts(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	routes := server.Routes()
	tests := []struct {
		Path         string
		WantContains []string
	}{{ // Test 0: A film.
		Path: "/movie/1-heat", WantContains: []string{
			`<script type="application/ld+json">{"@context":"https://schema.org","@type":"Movie","name":"Heat",` +
				`"url":"https://cinatlas.com/movie/1-heat"`,
			`"dateCreated":"1995-12-15"`, `"director":[{"@type":"Person","name":"Michael Mann"}]`,
			`"actor":[{"@type":"Person","name":"Al Pacino"}]`,
			`"locationCreated":[{"@type":"Place","name":"Los Angeles"}`,
			`"contentLocation":[{"@type":"Place","name":"Los Angeles"}]`,
			`"sameAs":"https://www.imdb.com/title/tt0113277/"`,
		},
	}, { // Test 1: A series.
		Path: "/tv/77-night-shift", WantContains: []string{`"@type":"TVSeries","name":"Night Shift"`},
	}, { // Test 2: A place, with the titles it shows.
		Path: "/place/austin-texas", WantContains: []string{
			`"@type":"CollectionPage","name":"Movies filmed in Austin, Texas","url":"https://cinatlas.com/place/austin-texas"`,
			`"about":{"@type":"Place","name":"Austin, Texas"}`,
			`"position":1,"item":{"@type":"Movie","name":"Heat"`,
			`"position":2,"item":{"@type":"TVSeries","name":"Night Shift"`,
		},
	}}
	for testNum, test := range tests {
		body := get(t, routes, test.Path, "Safari").Body.String()
		for _, want := range test.WantContains {
			if !strings.Contains(body, want) {
				t.Errorf("test %d: GET %s is missing %s", testNum, test.Path, want)
			}
		}
	}
	hostile := server.factsJS(titleFacts(&model.Movie{Title: "</script><b>"}))
	if strings.Contains(string(hostile), "<") {
		t.Errorf("facts carry a raw tag: %s", hostile)
	}
}
