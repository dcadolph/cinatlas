package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// fakeAtlas answers fixed place facts in both directions.
type fakeAtlas struct{}

// Locate returns fixed filming and setting facts, Toronto among
// them.
func (fakeAtlas) Locate(_ context.Context, _ string) (*locate.Located, error) {
	toronto := model.ResolvedLocation("Toronto", "wikidata", 43.65, -79.38)
	venice := model.ResolvedLocation("Venice Beach", "wikipedia", 33.985, -118.47)
	venice.SourceURL = "https://en.wikipedia.org/wiki/Heat_(1995_film)#Filming"
	return &locate.Located{
		Item: "Q42198",
		Filming: []model.Location{
			model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24),
			venice,
			toronto,
		},
		SetIn: []model.Location{model.UnresolvedLocation("Los Angeles", "wikidata")},
	}, nil
}

// Doubles returns fixed stand-in pairings, and nothing for the place named
// "nowhere" so the empty path can be exercised.
func (fakeAtlas) Doubles(_ context.Context, place string, reverse bool) ([]wikidata.Stand, error) {
	if place == "nowhere" {
		return nil, nil
	}
	shot, played := "Vancouver", "New York City"
	if reverse {
		shot, played = played, shot
	}
	return []wikidata.Stand{{
		Shot: shot, Played: played, KM: 3904,
		Films: []wikidata.Film{{Title: "Titanic", Year: 1997, IMDBID: "tt0120338"}},
	}}, nil
}

// At returns one fixed film for any place, reporting a multi-page total and
// decade facets.
func (fakeAtlas) At(_ context.Context, place string, query locate.AtQuery) (*locate.AtResult, error) {
	if place == "nowhere" {
		return &locate.AtResult{}, nil
	}
	result := &locate.AtResult{Total: 30, Counted: 30, Confirmed: 30, Decades: []int{1990, 1960}}
	if query.Offset > 0 {
		result.Movies = []model.Movie{{TMDBID: 2, Title: "Deep Cut", Year: 1962}}
		return result, nil
	}
	result.Movies = []model.Movie{{
		TMDBID: 1, Title: "Heat", Year: 1995,
		PosterURL: "https://image.tmdb.org/t/p/w342/heat.jpg",
	}, {TMDBID: 77, Title: "Night Shift", Year: 2010, Media: model.MediaTV}}
	return result, nil
}

// Picture answers a fixed photo for Los Angeles and none elsewhere.
func (fakeAtlas) Picture(_ context.Context, place string) (*wikidata.Picture, error) {
	if !strings.EqualFold(place, "los angeles") {
		return nil, nil
	}
	return &wikidata.Picture{
		URL:     "https://upload.wikimedia.org/la.jpg",
		Page:    "https://commons.wikimedia.org/wiki/File:LA.jpg",
		Artist:  "A Photographer",
		License: "CC BY-SA 4.0",
	}, nil
}

// newSite returns a test site backed by a fake TMDB and a fixed location finder.
func newSite(t *testing.T) *httptest.Server {
	t.Helper()
	site := httptest.NewServer(newTestServer(t).Routes())
	t.Cleanup(site.Close)
	return site
}

// heatStands is Heat's proven stand-in: Toronto as Chicago.
func heatStands() standins.Data {
	return standins.Data{
		Places: []standins.Place{
			{Item: "Q172", Name: "Toronto", Lat: 43.65, Lon: -79.38},
			{Item: "Q1297", Name: "Chicago", Lat: 41.88, Lon: -87.63},
		},
		Entries: []standins.Entry{{IMDBID: heatIMDB, TMDBID: 1, Title: "Heat", Year: 1995, Votes: 9,
			Shot: "Q172", Story: "Q1297", Article: "https://en.wikipedia.org/wiki/Heat_(1995_film)", Leads: true}},
	}
}

// testStands indexes stand-in data for a test server.
func testStands(t *testing.T, data standins.Data) *standins.Set {
	t.Helper()
	set, err := standins.New(data)
	if err != nil {
		t.Fatalf("standins.New: %v", err)
	}
	return set
}

// newTestServer returns a server backed by a fake TMDB and a fixed location
// finder.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	return newTestServerOver(t, func(base http.RoundTripper) http.RoundTripper { return base })
}

// newCachedTestServer is newTestServer with the response cache in place, as
// the live site has it, and a count of the requests that got past it.
func newCachedTestServer(t *testing.T) (*Server, *atomic.Int32) {
	t.Helper()
	asked := new(atomic.Int32)
	server := newTestServerOver(t, func(base http.RoundTripper) http.RoundTripper {
		counted := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			asked.Add(1)
			return base.RoundTrip(r)
		})
		return httpcache.New(t.TempDir(), time.Hour, httpcache.WithBase(counted))
	})
	return server, asked
}

// roundTripFunc is an http.RoundTripper made of a function.
type roundTripFunc func(r *http.Request) (*http.Response, error)

// RoundTrip calls f.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// newTestServerOver is newTestServer with its client's transport passed
// through wrap.
func newTestServerOver(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper) *Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("query") {
		case "zzz":
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		case "Soon":
			_, _ = w.Write([]byte(`{"results":[{"id":3,"title":"Soon","release_date":"2099-01-01"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[` +
			`{"id":1,"title":"Heat","release_date":"1995-12-15"},` +
			`{"id":2,"title":"Heat","release_date":"2013-06-14"}]}`))
	})
	mux.HandleFunc("/movie/1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":1,"title":"Heat","release_date":"1995-12-15",` +
			`"imdb_id":"tt0113277","overview":"A heist crew and a detective collide.",` +
			`"tagline":"A Los Angeles crime saga.","runtime":170,"vote_average":7.9,` +
			`"genres":[{"id":80,"name":"Crime"}],` +
			`"poster_path":"/heat.jpg","backdrop_path":"/heat-wide.jpg",` +
			`"credits":{"cast":[{"id":10,"name":"Al Pacino","character":"Vincent Hanna"}],` +
			`"crew":[{"id":20,"name":"Michael Mann","job":"Director"}]},` +
			`"videos":{"results":[{"key":"heatTrailer","site":"YouTube","type":"Trailer",` +
			`"official":true}]}}`))
	})
	mux.HandleFunc("/movie/3", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":3,"title":"Soon","release_date":"2099-01-01","imdb_id":"tt0113277"}`))
	})
	mux.HandleFunc("/movie/1/watch/providers", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":1,"results":{` +
			`"US":{"link":"https://watch.example/us","flatrate":[{"provider_name":"Max"}],` +
			`"rent":[{"provider_name":"Apple TV"}]},` +
			`"GB":{"link":"https://watch.example/gb","flatrate":[{"provider_name":"Netflix"}]}}}`))
	})
	mux.HandleFunc("/movie/9/watch/providers", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/watch/providers/regions", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[` +
			`{"iso_3166_1":"US","english_name":"United States of America"},` +
			`{"iso_3166_1":"GB","english_name":"United Kingdom"}]}`))
	})
	serviceLists := map[string]string{
		"/watch/providers/movie": `{"results":[` +
			`{"provider_id":8,"provider_name":"Netflix","logo_path":"/netflix.jpg",` +
			`"display_priorities":{"US":3}},` +
			`{"provider_id":1796,"provider_name":"Netflix Standard with Ads",` +
			`"logo_path":"/netflix-ads.jpg","display_priorities":{"US":155}},` +
			`{"provider_id":2303,"provider_name":"Paramount Plus Premium",` +
			`"logo_path":"/paramount.jpg","display_priorities":{"US":20}},` +
			`{"provider_id":2,"provider_name":"Apple TV Store","logo_path":"/apple.jpg",` +
			`"display_priorities":{"US":13}}]}`,
		"/watch/providers/tv": `{"results":[` +
			`{"provider_id":8,"provider_name":"Netflix","logo_path":"/netflix.jpg",` +
			`"display_priorities":{"US":3}},` +
			`{"provider_id":582,"provider_name":"Paramount+ Amazon Channel",` +
			`"logo_path":"/paramount-amazon.jpg","display_priorities":{"US":32}},` +
			`{"provider_id":1855,"provider_name":"Starz Amazon Channel",` +
			`"logo_path":"/starz-amazon.jpg","display_priorities":{"US":94}},` +
			`{"provider_id":43,"provider_name":"Starz","logo_path":"/starz.jpg",` +
			`"display_priority":168}]}`,
	}
	for path, body := range serviceLists {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("watch_region") == "GB" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(body))
		})
	}
	mux.HandleFunc("/tv/77", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":77,"name":"Night Shift","first_air_date":"2010-01-01",` +
			`"last_air_date":"2014-06-01","status":"Ended","number_of_seasons":4,` +
			`"number_of_episodes":40,"networks":[{"name":"FX"}],` +
			`"created_by":[{"id":30,"name":"Ann Writer"}],"external_ids":{"imdb_id":"tt0113277"},` +
			`"aggregate_credits":{"cast":[{"id":31,"name":"Lead Actor",` +
			`"roles":[{"character":"The Lead"}]}]}}`))
	})
	mux.HandleFunc("/tv/77/watch/providers", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":77,"results":{"US":{"link":"https://watch.example/tv",` +
			`"flatrate":[{"provider_name":"Hulu"}]}}}`))
	})
	mux.HandleFunc("/tv/77/recommendations", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":78,"name":"Day Shift","first_air_date":"2016-01-01"}]}`))
	})
	mux.HandleFunc("/find/", func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/find/") {
		case "tt0113277":
			_, _ = w.Write([]byte(`{"movie_results":[{"id":1,"title":"Heat","release_date":"1995-12-15"}]}`))
		case "tt7777777":
			_, _ = w.Write([]byte(`{"movie_results":[],"tv_results":[{"id":77,"name":"Night Shift",` +
				`"first_air_date":"2010-01-01"}]}`))
		default:
			_, _ = w.Write([]byte(`{"movie_results":[],"tv_results":[]}`))
		}
	})
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":77,"name":"Night Shift","first_air_date":"2010-01-01"},` +
			`{"id":79,"name":"Night Shift Again","first_air_date":"2020-01-01"}]}`))
	})
	mux.HandleFunc("/search/multi", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[` +
			`{"media_type":"movie","id":1,"title":"Heat","release_date":"1995-12-15",` +
			`"poster_path":"/heat.jpg"},` +
			`{"media_type":"tv","id":77,"name":"Night Shift","first_air_date":"2010-01-01"},` +
			`{"media_type":"person","id":5,"name":"Michael Mann",` +
			`"known_for_department":"Directing"}]}`))
	})
	mux.HandleFunc("/trending/movie/week", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":3,"title":"Trending Now",` +
			`"release_date":"2026-04-04","poster_path":"/trend.jpg"}]}`))
	})
	mux.HandleFunc("/movie/now_playing", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":6,"title":"Theater Feature",` +
			`"release_date":"2026-06-06","poster_path":"/theater.jpg"}]}`))
	})
	mux.HandleFunc("/movie/1/recommendations", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":4,"title":"Companion Piece",` +
			`"release_date":"2019-09-09","poster_path":"/companion.jpg"}]}`))
	})
	mux.HandleFunc("/search/person", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":5,"name":"Michael Mann"}]}`))
	})
	person := func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":5,"name":"Michael Mann","imdb_id":"nm0000520",` +
			`"known_for_department":"Directing","combined_credits":{"cast":[` +
			`{"id":77,"media_type":"tv","name":"Night Shift","character":"Guest",` +
			`"first_air_date":"2010-01-01","vote_count":500}],` +
			`"crew":[{"id":1,"media_type":"movie","title":"Heat","job":"Director",` +
			`"release_date":"1995-12-15","poster_path":"/heat.jpg","vote_count":7000}]}}`))
	}
	mux.HandleFunc("/person/5", person)
	mux.HandleFunc("/person/190", person)
	for _, media := range []string{"movie", "tv"} {
		mux.HandleFunc("/genre/"+media+"/list", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"genres":[{"id":80,"name":"Crime"}]}`))
		})
	}
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)

	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL),
		tmdb.WithHTTPClient(&http.Client{Transport: wrap(backend.Client().Transport)}))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	server, err := New(client, fakeAtlas{}, nil, logutil.New("error"))
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	server.stands = testStands(t, heatStands())
	return server
}

// fetch returns the status and body for a site path.
func fetch(t *testing.T, site *httptest.Server, path string) (int, string) {
	t.Helper()
	resp, err := http.Get(site.URL + path)
	if err != nil {
		t.Fatalf("get %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return resp.StatusCode, string(b)
}

// TestPages checks each page renders the expected content.
func TestPages(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	tests := []struct {
		Path         string
		WantStatus   int
		WantContains []string
	}{{ // Test 0: Home page renders the globe hero, its questions, search, and
		// both walls.
		Path: "/", WantStatus: http.StatusOK,
		WantContains: []string{
			"cin", "atlas", "Every frame", `data-mode="home"`, `id="home-pins"`,
			`"spots":[{"name":"`, "/static/globe.js", "/static/globe.css",
			"/movie?q=Saving&#43;Private&#43;Ryan", "/globe?q=Bryan&#43;Cranston",
		},
	}, { // Test 1: Movie page renders hero, chips, cast, locations, map, globe
		// link, set-in, source badges, similar, and alternates.
		Path: "/movie?q=heat", WantStatus: http.StatusOK,
		WantContains: []string{
			"Heat", "1995", "Michael Mann", "Al Pacino", "Vincent Hanna",
			"Los Angeles", "Venice Beach", "Wikipedia filming section",
			`href="https://www.wikidata.org/wiki/Q42198#P915"`, "Add a filming location on Wikidata",
			`<a class="loc-src" href="https://en.wikipedia.org/wiki/Heat_%281995_film%29#Filming"`,
			`<em class="loc-src">Wikidata</em>`,
			"Open the globe", "/globe?id=1", "Set in",
			"image.tmdb.org/t/p/w342/heat.jpg",
			"image.tmdb.org/t/p/w1280/heat-wide.jpg", "A Los Angeles crime saga.",
			"2h 50m", "★ 7.9", "Crime",
			"More like this", "Companion Piece",
			"Not the one?", "2013", "imdb.com/title/tt0113277",
			`data-region="US"`, `<option value="GB">United Kingdom</option>`,
			`<option value="US" selected>United States of America</option>`,
			`data-mode="title"`, `id="movie-pins"`, `data-provider="Max"`, `title="Apple TV: rent"`,
			"https://watch.example/us", "/static/prefs.js",
		},
	}, { // Test 2: Movie page by id skips search.
		Path: "/movie/1-heat", WantStatus: http.StatusOK,
		WantContains: []string{
			"Heat", "Al Pacino", "<h2>Stand-ins</h2>", "Chicago on screen.", "Toronto in real life.", "On screen this is <strong>Chicago</strong>. The camera was really here:",
			"Toronto <em>701 km away</em>", "with lines to where the story is set", "See it on the globe", "/globe?id=1",
			"Watch the trailer", `data-trailer="heatTrailer"`, "https://www.youtube.com/watch?v=heatTrailer",
		},
	}, { // Test 3: Person page renders a poster-shelf filmography with movie
		// links and sort and decade controls.
		Path: "/person?q=mann", WantStatus: http.StatusOK,
		WantContains: []string{
			"Michael Mann", "Directing", "Heat", "/movie/1-heat", "Director",
			"image.tmdb.org/t/p/w342/heat.jpg", "year-badge",
			"Most famous", "All decades", "1990s",
		},
	}, { // Test 4: No match renders a friendly not-found page.
		Path: "/movie?q=zzz", WantStatus: http.StatusNotFound,
		WantContains: []string{"No movie found"},
	}, { // Test 5: Static stylesheet serves.
		Path: "/static/style.css", WantStatus: http.StatusOK,
		WantContains: []string{"--gold"},
	}, { // Test 6: Unknown paths render the styled 404.
		Path: "/bogus", WantStatus: http.StatusNotFound,
		WantContains: []string{"That reel does not exist", `<h1 class="sr-only">Nothing to show here</h1>`},
	}, { // Test 7: Globe page renders every resolved pin for the map script.
		Path: "/globe?id=1", WantStatus: http.StatusOK,
		WantContains: []string{
			"maplibre-gl", "Los Angeles", "Venice Beach",
			"back to the film", "/movie/1-heat",
			`"played":"Chicago"`, `id="movie-standins"`, `"km":701`,
			"Where the camera was", "Where the story is set",
		},
	}, { // Test 8: Place page renders the shelf, pagination, and controls.
		Path: "/place?q=los+angeles", WantStatus: http.StatusOK,
		WantContains: []string{
			"Movies filmed in", "los angeles", "Heat", "/movie/1-heat",
			"Night Shift", "/tv/77-night-shift", "30 films", "Page 1 of 2", "page=2", "Next",
			"https://upload.wikimedia.org/la.jpg", "Photo by A Photographer, CC BY-SA 4.0",
			"https://commons.wikimedia.org/wiki/File:LA.jpg", "Only what I can stream",
			"Most famous", "Title A to Z", "1990s", "1960s",
		},
	}, { // Test 8b: Deep pages serve their own slice with a previous link.
		Path: "/place?q=los+angeles&page=2", WantStatus: http.StatusOK,
		WantContains: []string{"Deep Cut", "Page 2 of 2", "page=1", "Previous"},
	}, { // Test 9: Place with no recorded films renders the honest empty state.
		Path: "/place?q=nowhere", WantStatus: http.StatusNotFound,
		WantContains: []string{"We could not find a place called"},
	}, { // Test 9a: The bare place page asks for a place and seeds some to try.
		Path: "/place", WantStatus: http.StatusOK,
		WantContains: []string{
			"Name a city, region, or country", `action="/place"`, `href="/place?q=Paris"`,
		},
	}, { // Test 9b: The bare person page asks for a name and links the first listed people.
		Path: "/person", WantStatus: http.StatusOK,
		WantContains: []string{
			"Name an actor or director", `action="/person"`, `href="/people/5064-meryl-streep"`,
			`<a href="/person" title=`,
		},
	}, { // Test 10: Unified search renders movies, people, and the place shelf.
		Path: "/search?q=heat", WantStatus: http.StatusOK,
		WantContains: []string{
			"Movies", "Heat", "/movie/1-heat",
			"People", "Michael Mann", "/person?id=5",
			"Filmed in", "everything filmed here",
		},
	}, { // Test 10b: Unified search lists series in their own shelf, linked
		// to series pages.
		Path: "/search?q=heat", WantStatus: http.StatusOK,
		WantContains: []string{"Series", "Night Shift", `href="/tv/77-night-shift"`},
	}, { // Test 10c: A series page renders the run, counts, network,
		// creators, cast, availability, similar series, and its globe.
		Path: "/tv/77-night-shift", WantStatus: http.StatusOK,
		WantContains: []string{
			"Night Shift", "2010–2014", "Filming locations", "4 seasons", "40 episodes", "FX",
			"Created by", "Ann Writer", "Lead Actor", "The Lead",
			`data-media="tv"`, `data-provider="Hulu"`, "https://watch.example/tv",
			"Day Shift", `href="/tv/78-day-shift"`, "/globe?tv=77",
			"Find the trailer on YouTube", "search_query=Night%20Shift+2010+series+trailer",
		},
	}, { // Test 10d: A series search resolves the top match and offers others.
		Path: "/tv?q=night+shift", WantStatus: http.StatusOK,
		WantContains: []string{"Night Shift", "Not the one?", `href="/tv/79-night-shift-again"`},
	}, { // Test 10e: A series missing upstream is a 404, not a gateway error.
		Path: "/tv?id=404", WantStatus: http.StatusNotFound,
		WantContains: []string{"That title is not in the database."},
	}, { // Test 10f: A person's series credit links to the series page.
		Path: "/person?id=5", WantStatus: http.StatusOK,
		WantContains: []string{`href="/tv/77-night-shift"`, "Night Shift"},
	}, { // Test 10g: A series globe links back to the series.
		Path: "/globe?tv=77", WantStatus: http.StatusOK,
		WantContains: []string{"Night Shift", "back to the series", "/tv/77-night-shift"},
	}, { // Test 10h: Filters that match nothing say so and offer a way back.
		Path: "/person?id=5&decade=1950&sort=newest", WantStatus: http.StatusOK,
		WantContains: []string{"The work", "Nothing in Michael Mann", `href="/person?id=5&amp;sort=newest"`},
	}, { // Test 10i: A page past the end says so instead of showing nothing.
		Path: "/person?id=5&page=9", WantStatus: http.StatusOK,
		WantContains: []string{"There is no page 9."},
	}, { // Test 10j: A person's globe offers its scopes and the panel fold button.
		Path: "/globe?person=5", WantStatus: http.StatusOK,
		WantContains: []string{
			"Michael Mann",
			`class="panel-toggle" aria-expanded="true"`, "Best known 30", "Up to 80",
			`class="site-nav"`, `class="globe-menu"`,
		},
	}, { // Test 11: Unified search with no query renders guidance.
		Path: "/search", WantStatus: http.StatusNotFound,
		WantContains: []string{"Type a film, a name, or a place."},
	}}
	for testNum, test := range tests {
		t.Run(test.Path, func(t *testing.T) {
			t.Parallel()
			status, body := fetch(t, site, test.Path)
			if status != test.WantStatus {
				t.Errorf("test %d: status = %d, want %d", testNum, status, test.WantStatus)
			}
			for _, want := range test.WantContains {
				if !strings.Contains(body, want) {
					t.Errorf("test %d: body missing %q", testNum, want)
				}
			}
		})
	}
}

// TestMapFocus checks the embedded map centers on the densest cluster of
// filming places, never on a lone state centroid, and falls back to coarse
// TestPersonURL checks person links keep every set filter, drop empty and zero
// values, and encode in a stable order.
func TestPersonURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		Params     url.Values
	}{{ // Test 0: Every set filter rides along with the page.
		Params: url.Values{
			"sort": {"newest"}, "decade": {"1990"}, "media": {"movie"},
			"role": {"crew"}, "genre": {"Crime"}, "page": {"2"},
		},
		WantResult: "/person?decade=1990&genre=Crime&id=5&media=movie&page=2&role=crew&sort=newest",
	}, { // Test 1: Empty and zero values are left out.
		Params:     url.Values{"sort": {""}, "decade": {"0"}, "media": {""}},
		WantResult: "/person?id=5",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, personURL(5, test.Params)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMovieByIMDB checks that an IMDB id opens its film, sends a series to the
// series page rather than fetching it as a movie, and reports an unknown id.
func TestMovieByIMDB(t *testing.T) {
	t.Parallel()
	routes := newTestServer(t).Routes()
	tests := []struct {
		IMDB         string
		WantStatus   int
		WantLocation string
		WantContains string
	}{{ // Test 0: A film id redirects to the film's page.
		IMDB: "tt0113277", WantStatus: http.StatusFound, WantLocation: "/movie/1-heat",
	}, { // Test 1: A series id redirects to the series page.
		IMDB: "tt7777777", WantStatus: http.StatusFound, WantLocation: "/tv/77-night-shift",
	}, { // Test 2: An unknown id says so.
		IMDB: "tt0000001", WantStatus: http.StatusNotFound, WantContains: "not in the database under that id",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/movie?imdb="+test.IMDB, nil))
			if rec.Code != test.WantStatus {
				t.Fatalf("GET /movie?imdb=%s = %d, want %d", test.IMDB, rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Location"); got != test.WantLocation {
				t.Errorf("redirect = %q, want %q", got, test.WantLocation)
			}
			if !strings.Contains(rec.Body.String(), test.WantContains) {
				t.Errorf("body lacks %q", test.WantContains)
			}
		})
	}
}

// TestTitleRedirects checks every older or misspelled address of a title
// leads to the one it has now.
func TestTitleRedirects(t *testing.T) {
	t.Parallel()
	routes := newTestServer(t).Routes()
	tests := []struct {
		Path         string
		WantStatus   int
		WantLocation string
	}{
		{Path: "/movie/1-heat", WantStatus: http.StatusOK},                                               // Test 0: The address.
		{Path: "/movie?id=1", WantStatus: http.StatusMovedPermanently, WantLocation: "/movie/1-heat"},    // Test 1: The older form.
		{Path: "/movie/1", WantStatus: http.StatusMovedPermanently, WantLocation: "/movie/1-heat"},       // Test 2: No name.
		{Path: "/movie/1-cold", WantStatus: http.StatusMovedPermanently, WantLocation: "/movie/1-heat"},  // Test 3: Another name.
		{Path: "/tv?id=77", WantStatus: http.StatusMovedPermanently, WantLocation: "/tv/77-night-shift"}, // Test 4: A series.
		{Path: "/movie?q=heat", WantStatus: http.StatusOK},                                               // Test 5: A search stays.
		{Path: "/movie/heat", WantStatus: http.StatusNotFound},                                           // Test 6: No id.
		{Path: "/tv/-5", WantStatus: http.StatusNotFound},                                                // Test 7: An empty id.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
			if got := rec.Header().Get("Location"); rec.Code != test.WantStatus || got != test.WantLocation {
				t.Errorf("GET %s = %d to %q, want %d to %q", test.Path, rec.Code, got, test.WantStatus, test.WantLocation)
			}
		})
	}
}

func TestTopName(t *testing.T) {
	t.Parallel()
	film := model.Movie{Title: "Voicemails for Isabelle"}
	show := model.Movie{Title: "Breaking Bad", Media: model.MediaTV}
	person := model.Person{Name: "Michael Mann"}
	tests := []struct {
		In         tmdb.Multi
		WantResult string
	}{{ // Test 0: A film ranked first names the full film title.
		In:         tmdb.Multi{Movies: []model.Movie{film}, People: []model.Person{person}, First: "movie"},
		WantResult: "Voicemails for Isabelle",
	}, { // Test 1: A series ranked first names the series.
		In:         tmdb.Multi{Movies: []model.Movie{film}, Shows: []model.Movie{show}, First: model.MediaTV},
		WantResult: "Breaking Bad",
	}, { // Test 2: A person ranked first names the person.
		In:         tmdb.Multi{Movies: []model.Movie{film}, People: []model.Person{person}, First: "person"},
		WantResult: "Michael Mann",
	}, { // Test 3: A first kind with no entries falls back to any match.
		In:         tmdb.Multi{Shows: []model.Movie{show}, First: "person"},
		WantResult: "Breaking Bad",
	}, { // Test 4: No matches names nothing.
		In:         tmdb.Multi{},
		WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, topName(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPastReleases checks that a home shelf keeps only titles already out,
// in order, capped at the limit.
func TestPastReleases(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		In        []model.Movie
		Limit     int
		WantTitle []string
	}{{ // Test 0: Future and undated titles drop, order holds.
		In: []model.Movie{{Title: "B", ReleaseDate: "2020-01-01"}, {Title: "Soon", ReleaseDate: "2027-01-14"},
			{Title: "Undated"}, {Title: "A", ReleaseDate: "2026-12-21"}},
		Limit:     12,
		WantTitle: []string{"B", "A"},
	}, { // Test 1: The cap holds.
		In: []model.Movie{{Title: "A", ReleaseDate: "2001-01-01"}, {Title: "B", ReleaseDate: "2002-01-01"},
			{Title: "C", ReleaseDate: "2003-01-01"}},
		Limit:     2,
		WantTitle: []string{"A", "B"},
	}, { // Test 2: Nothing in.
		Limit: 12,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, m := range pastReleases(test.In, now, test.Limit) {
				got = append(got, m.Title)
			}
			if diff := cmp.Diff(test.WantTitle, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// dropsFunc adapts a function to the DropFinder interface.
type dropsFunc func(imdbID string) []wikidata.Dropped

// DroppedFor calls the underlying function.
func (f dropsFunc) DroppedFor(imdbID string) []wikidata.Dropped {
	return f(imdbID)
}

// UnconfirmedFor names no unconfirmed places.
func (dropsFunc) UnconfirmedFor(string) []string {
	return nil
}

// CountryOnlyFor names no countries.
func (dropsFunc) CountryOnlyFor(string) []string {
	return nil
}

// unsureDrops drops nothing and leaves its names unconfirmed for every title.
type unsureDrops []string

// DroppedFor drops nothing.
func (unsureDrops) DroppedFor(string) []wikidata.Dropped {
	return nil
}

// UnconfirmedFor returns the names.
func (u unsureDrops) UnconfirmedFor(string) []string {
	return u
}

// CountryOnlyFor names no countries.
func (unsureDrops) CountryOnlyFor(string) []string {
	return nil
}

// TestLocateTitleUnconfirmed checks that an unconfirmed place stays on the
// title's page, leaves what the site shows unasked, and stays put for a
// documentary.
func TestLocateTitleUnconfirmed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Genres          []string
		WantUnconfirmed []string
		WantVerdict     string
	}{{ // Test 0: Toronto stays on the page but not in the title check.
		WantUnconfirmed: []string{"Toronto"}, WantVerdict: "2 places, 1 stand-ins",
	}, { // Test 1: A documentary is shot where its subject is.
		Genres: []string{"Documentary"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.UseDrops(unsureDrops{"Toronto"})
			located, err := s.locateTitle(t.Context(), "tt0113277", test.Genres)
			if err != nil {
				t.Fatalf("locateTitle: %v", err)
			}
			if len(located.Filming) != 3 {
				t.Errorf("page shows %d places, want 3", len(located.Filming))
			}
			if diff := cmp.Diff(test.WantUnconfirmed, located.Unconfirmed); diff != "" {
				t.Errorf("unconfirmed mismatch (-want +got):\n%s", diff)
			}
			if test.WantVerdict == "" {
				return
			}
			verdict, err := s.checkTitle(t.Context(), "heat")
			if err != nil {
				t.Fatalf("checkTitle: %v", err)
			}
			if verdict.Detail != test.WantVerdict || verdict.Pass {
				t.Errorf("title check = %+v, want %q and no pass", verdict, test.WantVerdict)
			}
		})
	}
}

// TestLocateTitleDrops checks that a title's places lose what the atlas left
// out on the first read and on a remembered one.
func TestLocateTitleDrops(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.UseDrops(dropsFunc(func(imdbID string) []wikidata.Dropped {
		if imdbID != "tt0113277" {
			return nil
		}
		return []wikidata.Dropped{{Label: "Toronto", Why: wikidata.DropSet}}
	}))
	for read := range 2 {
		located, err := s.locateTitle(t.Context(), "tt0113277", nil)
		if err != nil {
			t.Fatalf("read %d: %v", read, err)
		}
		for _, loc := range located.Filming {
			if loc.Name == "Toronto" {
				t.Errorf("read %d still films in Toronto", read)
			}
		}
	}
}

// TestLocateTitleDocumentary checks a documentary keeps the places the atlas
// left out as set only and loses those on the wrong-pairs list.
func TestLocateTitleDocumentary(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.UseDrops(dropsFunc(func(string) []wikidata.Dropped {
		return []wikidata.Dropped{
			{Label: "Toronto", Why: wikidata.DropSet}, {Label: "Los Angeles", Why: wikidata.DropWrong},
		}
	}))
	located, err := s.locateTitle(t.Context(), "tt0113277", []string{"Documentary"})
	if err != nil {
		t.Fatalf("locateTitle: %v", err)
	}
	var names []string
	for _, loc := range located.Filming {
		names = append(names, loc.Name)
	}
	if !slices.Contains(names, "Toronto") {
		t.Errorf("documentary lost Toronto, a set-only drop: %v", names)
	}
	if slices.Contains(names, "Los Angeles") {
		t.Errorf("documentary kept Los Angeles, a wrong pair: %v", names)
	}
}

// TestAttachPlacesAnimated checks an animated title shows only the filming
// places its article confirms, and keeps where its story is set.
func TestAttachPlacesAnimated(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	movie := &model.Movie{IMDBID: "tt0113277", Genres: []string{"Family", "Animation"}}
	s.attachPlaces(t.Context(), movie)
	if len(movie.Locations) == 0 {
		t.Error("animated title lost the places its article confirms")
	}
	for _, loc := range movie.Locations {
		if loc.Source != "wikipedia" {
			t.Errorf("animated title shows %s from %s, want only article places", loc.Name, loc.Source)
		}
	}
	if len(movie.SetIn) == 0 {
		t.Error("animated title lost where its story is set")
	}
	live := &model.Movie{IMDBID: "tt0113277", Genres: []string{"Crime"}}
	s.attachPlaces(t.Context(), live)
	if len(live.Locations) == 0 {
		t.Error("a live-action title lost its filming places")
	}
}

// TestTitlePageProvenOnly checks a title with nothing proven shows no
// stand-ins, whatever Wikidata records, and draws no line on its globe.
func TestTitlePageProvenOnly(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.stands = testStands(t, standins.Data{})
	site := httptest.NewServer(s.Routes())
	t.Cleanup(site.Close)
	_, body := fetch(t, site, "/movie/1-heat")
	for _, none := range []string{"Stand-ins</h2>", "really here", "with lines to where"} {
		if strings.Contains(body, none) {
			t.Errorf("title page says %q with nothing proven", none)
		}
	}
	_, globe := fetch(t, site, "/globe?id=1")
	for _, none := range []string{`"played":`, "Where the story is set"} {
		if strings.Contains(globe, none) {
			t.Errorf("globe says %q with nothing proven", none)
		}
	}
}
