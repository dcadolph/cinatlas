package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// newSinSite builds a site whose backend serves two sin candidates: Hot Film,
// tagged with anchor keywords, and Cold Front, a war film that must never
// survive the score gate despite its R rating.
func newSinSite(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"results":[{"id":700,"name":%q}]}`, r.URL.Query().Get("query"))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[
			{"id":41,"title":"Hot Film","release_date":"1993-05-01","popularity":70},
			{"id":42,"title":"Cold Front","release_date":"1998-07-24","popularity":95}]}`))
	})
	mux.HandleFunc("/movie/41", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":41,"imdb_id":"tt0000041","vote_count":1000,
			"keywords":{"keywords":[{"name":"eroticism"},{"name":"sex scene"}]},
			"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"NC-17"}]}]}}`))
	})
	mux.HandleFunc("/movie/42", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":42,"imdb_id":"tt0000042","vote_count":2000,
			"keywords":{"keywords":[{"name":"world war ii"},{"name":"beach landing"}]},
			"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}}`))
	})
	mux.HandleFunc("/person/55", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":55,"name":"Test Star","profile_path":"/t.jpg"}`))
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)

	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	server, err := New(client, fakeAtlas{}, nil, logutil.New("error"))
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	site := httptest.NewServer(server.Routes())
	t.Cleanup(site.Close)
	return site
}

// TestSinShell checks every back room page arrives as a shell: the age gate
// with its wording, the search box and shelves or a person's header, and a
// pointer to its shelf, but no film titles or posters until the visitor says
// yes.
func TestSinShell(t *testing.T) {
	t.Parallel()
	site := newSinSite(t)
	tests := []struct {
		Path      string
		WantShelf string
		WantText  []string
	}{{ // Test 0: The landing points at the general shelf.
		Path: "/sin", WantShelf: `data-src="/sin/shelf"`, WantText: []string{"Erotic Thriller", "Sex Comedy"},
	}, { // Test 1: An empty search is the landing.
		Path: "/sin?q=+++", WantShelf: `data-src="/sin/shelf"`, WantText: []string{"Forbidden Affairs"},
	}, { // Test 2: A chip carries its slug to the shelf.
		Path: "/sin?chip=steamy", WantShelf: `data-src="/sin/shelf?chip=steamy"`, WantText: []string{"chip-sin-active"},
	}, { // Test 3: A free-text mood carries its words to the shelf.
		Path: "/sin?q=something+steamy", WantShelf: `data-src="/sin/shelf?q=something&#43;steamy"`,
		WantText: []string{"something steamy"},
	}, { // Test 4: A person's page shows their header and carries their id.
		Path: "/sin?person=55", WantShelf: `data-src="/sin/shelf?person=55"`,
		WantText: []string{"Test Star, after dark", "Full filmography"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			status, body := fetch(t, site, test.Path)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200", status)
			}
			want := append([]string{
				"The back room is for adults", "include sexual content", "I'm 18 or older, enter",
				`id="sin-enter" type="button" hidden`, `id="sin-back" href="/"`, "Take me back",
				`class="sin-mode sin-locked"`, `name="robots"`, test.WantShelf,
			}, test.WantText...)
			for _, w := range want {
				if !strings.Contains(body, w) {
					t.Errorf("shell missing %q", w)
				}
			}
			for _, banned := range []string{"Hot Film", "Ranked by heat", "image.tmdb.org/t/p/w342", "localStorage.setItem"} {
				if strings.Contains(body, banned) {
					t.Errorf("shell carries %q before the yes", banned)
				}
			}
		})
	}
}

// TestSinLeaveClears checks every page outside the back room ends the tab's
// age yes and deletes the old remembered-forever one, and the back room page
// itself runs the same script without clearing its own yes.
func TestSinLeaveClears(t *testing.T) {
	t.Parallel()
	site, sinSite := newSite(t), newSinSite(t)
	for _, page := range []struct {
		Site *httptest.Server
		Path string
	}{{Site: site, Path: "/"}, {Site: site, Path: "/movie/1-heat"}, {Site: site, Path: "/globe?id=1"}, {Site: sinSite, Path: "/sin"}} {
		_, body := fetch(t, page.Site, page.Path)
		for _, want := range []string{`sessionStorage.removeItem("cinatlas.sin")`, `localStorage.removeItem("cinatlas.sin18")`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %s", page.Path, want)
			}
		}
	}
}

// TestSinBrand checks the site's name turns to sin after dark and stays as it
// is on every other page.
func TestSinBrand(t *testing.T) {
	t.Parallel()
	site, sinSite := newSite(t), newSinSite(t)
	for i, test := range []struct {
		Site    *httptest.Server
		Path    string
		WantSin bool
	}{{ // Test 0: The back room.
		Site: sinSite, Path: "/sin", WantSin: true,
	}, { // Test 1: The home page.
		Site: site, Path: "/", WantSin: false,
	}} {
		_, body := fetch(t, test.Site, test.Path)
		if got := strings.Contains(body, `<span class="brand-sin">sin</span>`); got != test.WantSin {
			t.Errorf("test %d: %s name sprayed = %t, want %t", i, test.Path, got, test.WantSin)
		}
	}
}

// TestSinShelf checks the shelf behind the gate: the landing and an empty
// search open on the general shelf with the anchored film on it, a chip
// keeps the film with its certification and link pack, a person's shelf
// carries the same film, and a free-text mood ranks it above the cold one.
// Outside a free-text mood, which only ranks, the war film its R rating alone
// would admit never appears.
func TestSinShelf(t *testing.T) {
	t.Parallel()
	site := newSinSite(t)
	tests := []struct {
		Path     string
		WantText []string
		RankOnly bool
	}{{ // Test 0: The landing shelf.
		Path: "/sin/shelf", WantText: []string{"Ranked by heat", "Hot Film"},
	}, { // Test 1: An empty search is the landing shelf.
		Path: "/sin/shelf?q=", WantText: []string{"Ranked by heat", "Hot Film"},
	}, { // Test 2: A chip shelf with the film's certification and links.
		Path:     "/sin/shelf?chip=steamy",
		WantText: []string{"Steamy", "Hot Film", "NC-17", "parentalguide", "mrskin.com", "movie-censorship.com"},
	}, { // Test 3: A person's shelf.
		Path: "/sin/shelf?person=55", WantText: []string{"The sinful filmography", "Hot Film", "mrskin.com"},
	}, { // Test 4: A free-text mood.
		Path: "/sin/shelf?q=something+steamy", WantText: []string{"Hot Film"}, RankOnly: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			status, body := fetch(t, site, test.Path)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200", status)
			}
			for _, want := range test.WantText {
				if !strings.Contains(body, want) {
					t.Errorf("shelf missing %q", want)
				}
			}
			cold := strings.Index(body, "Cold Front")
			if test.RankOnly && cold >= 0 && cold < strings.Index(body, "Hot Film") {
				t.Error("cold film ranked above the anchored one")
			}
			if !test.RankOnly && cold >= 0 {
				t.Error("war film reached the shelf on its rating")
			}
			if strings.Contains(body, "<html") || strings.Contains(body, "sin-gate") {
				t.Error("shelf is a whole page, want a fragment")
			}
		})
	}
}

// TestSinNotFound checks a bad chip slug or person id is a 404 on both the
// page and its shelf, not an empty room.
func TestSinNotFound(t *testing.T) {
	t.Parallel()
	site := newSinSite(t)
	for _, path := range []string{
		"/sin?chip=wholesome", "/sin/shelf?chip=wholesome",
		"/sin?person=abc", "/sin/shelf?person=abc",
		"/sin?person=777", "/sin/shelf?person=777",
	} {
		if status, _ := fetch(t, site, path); status != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, status)
		}
	}
}

// TestPageCacheHeader checks rendered pages carry the short page cache window
// and a not-found page is never kept.
func TestPageCacheHeader(t *testing.T) {
	t.Parallel()
	site := newSinSite(t)
	tests := []struct {
		Path       string
		WantStatus int
		WantCache  string
	}{{ // Test 0: The home page.
		Path: "/", WantStatus: http.StatusOK, WantCache: pageMaxAge,
	}, { // Test 1: The back room shell.
		Path: "/sin", WantStatus: http.StatusOK, WantCache: pageMaxAge,
	}, { // Test 2: The back room shelf fragment.
		Path: "/sin/shelf", WantStatus: http.StatusOK, WantCache: pageMaxAge,
	}, { // Test 3: A chip that does not exist.
		Path: "/sin?chip=wholesome", WantStatus: http.StatusNotFound, WantCache: "no-store",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			resp, err := http.Get(site.URL + test.Path)
			if err != nil {
				t.Fatalf("get %s: %v", test.Path, err)
			}
			_ = resp.Body.Close()
			got := [2]string{fmt.Sprint(resp.StatusCode), resp.Header.Get("Cache-Control")}
			want := [2]string{fmt.Sprint(test.WantStatus), test.WantCache}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s mismatch (-want +got):\n%s", test.Path, diff)
			}
		})
	}
}

// newLongSinSite builds a site whose every shelf has the given number of
// films, in pages of 20, the least voted ones last.
func newLongSinSite(t *testing.T, films int) *httptest.Server {
	t.Helper()
	const perPage = 20
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"results":[{"id":700,"name":%q}]}`, r.URL.Query().Get("query"))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		first := (max(page, 1) - 1) * perPage
		var out []string
		for i := first; i < min(first+perPage, films); i++ {
			out = append(out, fmt.Sprintf(`{"id":%d,"title":"Film %d"}`, i+1, i+1))
		}
		_, _ = fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(out, ","))
	})
	mux.HandleFunc("/movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		_, _ = fmt.Fprintf(w, `{"id":%d,"vote_count":%d,"keywords":{"keywords":[{"name":"erotica"}]}}`, id, 10_000-id)
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(client, fakeAtlas{}, nil, logutil.New("error"))
	if err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(server.Routes())
	t.Cleanup(site.Close)
	return site
}

// sinFilm finds the address of each film on a shelf.
var sinFilm = regexp.MustCompile(`class="shelf-card" href="([^"]+)"`)

// TestSinShelfLength checks a shelf of up to 100 films shows them all and a
// longer one opens with 60 and a link to more, which adds 60 at a time, holds
// no film twice, and goes once all are shown.
func TestSinShelfLength(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path      string
		WantLine  string
		WantMore  string
		Films     int
		WantShown int
	}{{ // Test 0: One film.
		Films: 1, Path: "/sin/shelf?chip=steamy", WantShown: 1, WantLine: ">1 film<",
	}, { // Test 1: A shelf of 100 is shown whole.
		Films: 100, Path: "/sin/shelf?chip=steamy", WantShown: 100, WantLine: ">100 films<",
	}, { // Test 2: One more opens with 60.
		Films: 101, Path: "/sin/shelf?chip=queer", WantShown: 60, WantLine: ">Showing 60 of 101<",
		WantMore: `href="/sin?chip=queer&amp;show=120" data-src="/sin/shelf?chip=queer&amp;show=120"`,
	}, { // Test 3: More adds the next 60.
		Films: 193, Path: "/sin/shelf?chip=queer&show=120", WantShown: 120, WantLine: ">Showing 120 of 193<",
		WantMore: `href="/sin?chip=queer&amp;show=180"`,
	}, { // Test 4: The end has no way to more.
		Films: 193, Path: "/sin/shelf?chip=queer&show=240", WantShown: 193, WantLine: ">193 films<",
	}, { // Test 5: A count that is no whole step is rounded up to one.
		Films: 193, Path: "/sin/shelf?show=61", WantShown: 120, WantLine: ">Showing 120 of 193<",
		WantMore: `href="/sin?show=180"`,
	}, { // Test 6: A count that is no number is the opening one.
		Films: 193, Path: "/sin/shelf?show=lots", WantShown: 60, WantLine: ">Showing 60 of 193<",
		WantMore: `href="/sin?show=120"`,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, body := fetch(t, newLongSinSite(t, test.Films), test.Path)
			seen := map[string]bool{}
			films := sinFilm.FindAllStringSubmatch(body, -1)
			for _, film := range films {
				seen[film[1]] = true
			}
			if len(films) != test.WantShown || len(seen) != test.WantShown {
				t.Errorf("%d films shown, %d different, want %d", len(films), len(seen), test.WantShown)
			}
			if !strings.Contains(body, test.WantLine) {
				t.Errorf("shelf lacks the line %q", test.WantLine)
			}
			if test.WantMore == "" && strings.Contains(body, "sin-more") {
				t.Error("shelf has a way to more with every film shown")
			}
			if !strings.Contains(body, test.WantMore) {
				t.Errorf("shelf lacks %q", test.WantMore)
			}
		})
	}
	_, body := fetch(t, newLongSinSite(t, 1), "/sin?chip=queer&show=120")
	if want := `data-src="/sin/shelf?chip=queer&amp;show=120"`; !strings.Contains(body, want) {
		t.Errorf("the page behind the link lacks %s", want)
	}
}
