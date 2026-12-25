package web

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// listedID is a title on the built-in list of those TMDB lacks.
const listedID = "tt0708416"

// TestListedTitlePlain checks a title TMDB lacks is plain text in all four
// lists of titles, and that the ones beside it keep their links.
func TestListedTitlePlain(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	double := standins.Double{Titles: []standins.Entry{
		{IMDBID: listedID, Title: "Amok Time", Year: 1967}, {IMDBID: heatIMDB, Title: "Heat", Year: 1995}}}
	pages := map[string]struct {
		Template string
		Data     pageData
	}{
		"country only": {"index.html", pageData{Place: &placeView{Name: "X", Path: "/place/x"}, CountryOnly: []model.Movie{
			{IMDBID: listedID, Title: "Amok Time", Year: 1967}, {IMDBID: heatIMDB, Title: "Heat", Year: 1995}}}},
		"fakes":  {"doubles.html", pageData{Fakes: []fake{{Double: double}}}},
		"proven": {"doubles.html", pageData{PlaceName: "X", Doubles: []standins.Double{double}}},
		"unproven": {"doubles.html", pageData{PlaceName: "X", Stands: []wikidata.Stand{{Films: []wikidata.Film{
			{IMDBID: listedID, Title: "Amok Time", Year: 1967}, {IMDBID: heatIMDB, Title: "Heat", Year: 1995}}}}}},
	}
	for name, page := range pages {
		var out bytes.Buffer
		if err := s.tmpl.ExecuteTemplate(&out, page.Template, page.Data); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body := out.String()
		if !strings.Contains(body, "Amok Time") || strings.Contains(body, listedID) {
			t.Errorf("%s: the missing title is gone or still linked", name)
		}
		if !strings.Contains(body, `<a href="/movie?imdb=`+heatIMDB+`">Heat</a>`) {
			t.Errorf("%s: the title beside it lost its link", name)
		}
	}
}

// TestListedTitleHasNoPage checks a listed title answers 404 to everyone with
// no lookup, is not in the sitemap, and is passed over by a filler that just
// started, and that all of it ends when TMDB has the title.
func TestListedTitleHasNoPage(t *testing.T) {
	t.Parallel()
	server, asked := newCachedTestServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	const path = "/movie/5-amok-time"
	if err := server.pages.Put(path, listedID, []byte("page"), false); err != nil {
		t.Fatal(err)
	}
	routes := server.Routes()
	filler := newPageFiller(server, testCatalog{titles: []string{listedID}})
	for _, agent := range []string{"Safari", googlebot} {
		if rec := get(t, routes, "/movie?imdb="+listedID, agent); rec.Code != http.StatusNotFound {
			t.Errorf("status for %s = %d, want 404", agent, rec.Code)
		}
	}
	if job, ok := filler.next(); ok || asked.Load() != 0 {
		t.Errorf("next = %+v, %v after %d lookups, want nothing to do and none", job, ok, asked.Load())
	}
	if strings.Contains(get(t, routes, "/sitemap.xml", "Safari").Body.String(), path) {
		t.Error("the sitemap lists the missing title")
	}
}

// TestAgainTurn checks each refresh asks again about its part of the list, and
// that a title TMDB now has gets its link and page back.
func TestAgainTurn(t *testing.T) {
	t.Parallel()
	server := newTestServerOver(t, tmdbAnswering(func() (*http.Response, error) {
		return testAnswer(http.StatusOK, "", `{"movie_results":[{"id":1,"title":"Heat"}]}`).RoundTrip(nil)
	}))
	catalog := testCatalog{built: time.Date(2026, 12, 24, 2, 40, 0, 0, time.UTC)}
	filler := newPageFiller(server, catalog)
	if got := filler.againTurn(t.Context()); got != fillAgainPause || len(filler.again) == 0 {
		t.Fatalf("rest = %v with %d left, want %v and more", got, len(filler.again), fillAgainPause)
	}
	filler.again = []string{listedID}
	filler.againTurn(t.Context())
	if server.tmdb.Lacks(listedID) {
		t.Error("the title is still missing after TMDB had it")
	}
	if rec := get(t, server.Routes(), "/movie?imdb="+listedID, "Safari"); rec.Code != http.StatusFound {
		t.Errorf("status = %d, want its page back", rec.Code)
	}
	if got := filler.againTurn(t.Context()); got != fillIdle {
		t.Errorf("rest with nothing left = %v, want %v", got, fillIdle)
	}
}

// TestAgainTurnFailure checks a title that could not be asked about waits at
// the back of the line.
func TestAgainTurnFailure(t *testing.T) {
	t.Parallel()
	server := newTestServerOver(t, tmdbAnswering(func() (*http.Response, error) {
		return testAnswer(http.StatusInternalServerError, "", "").RoundTrip(nil)
	}))
	filler := newPageFiller(server, testCatalog{})
	filler.again = []string{"tt1", "tt2"}
	if got := filler.againTurn(t.Context()); got != fillTitleFail || filler.again[0] != "tt2" || len(filler.again) != 2 {
		t.Errorf("rest = %v, line %v, want %v and tt1 last", got, filler.again, fillTitleFail)
	}
}

// TestSeriesByIMDB checks a series linked by its IMDB id opens its page.
func TestSeriesByIMDB(t *testing.T) {
	t.Parallel()
	rec := get(t, newTestServer(t).Routes(), "/tv?imdb=tt7777777", "Safari")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/tv/77-night-shift" {
		t.Errorf("answer = %d to %q, want the series", rec.Code, rec.Header().Get("Location"))
	}
}

// TestPruneShrunkPlaces checks a saved place page goes once its place has too
// few titles, that titles and other places stay, and that nothing goes while no
// places are loaded.
func TestPruneShrunkPlaces(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	kept := austins[0]
	for path, key := range map[string]string{kept.Path(): kept.Item, "/place/shrunk": "Q999999", "/movie/1-heat": heatIMDB} {
		if err := server.pages.Put(path, key, []byte("page"), false); err != nil {
			t.Fatal(err)
		}
	}
	built := time.Date(2026, 12, 24, 2, 40, 0, 0, time.UTC)
	newPageFiller(server, testCatalog{built: built}).prune()
	if got := len(server.pages.All()); got != 3 {
		t.Errorf("%d pages left with no places loaded, want 3", got)
	}
	newPageFiller(server, testCatalog{built: built, places: austins[:1]}).prune()
	if diff := cmp.Diff([]string{"/movie/1-heat", kept.Path()}, storePaths(server.pages)); diff != "" {
		t.Errorf("saved pages mismatch (-want +got):\n%s", diff)
	}
}

// keptIDs answers which IMDB id a title goes by from a fixed map.
type keptIDs map[string]string

// KeptID returns the id kept for imdbID, or imdbID itself.
func (k keptIDs) KeptID(imdbID string) string {
	if kept := k[imdbID]; kept != "" {
		return kept
	}
	return imdbID
}

// TestLeftOutID checks an address by an IMDB id the atlas leaves out leads to
// the title's page, and that any other id is taken as given.
func TestLeftOutID(t *testing.T) {
	t.Parallel()
	const leftOut = "tt9999999"
	server := newTestServer(t)
	want := get(t, server.Routes(), "/movie?imdb="+heatIMDB, "Safari").Header().Get("Location")
	if want == "" {
		t.Fatal("the title has no page to lead to")
	}
	server.UseTitleKeeper(keptIDs{leftOut: heatIMDB})
	for _, id := range []string{leftOut, heatIMDB} {
		rec := get(t, server.Routes(), "/movie?imdb="+id, "Safari")
		if got := rec.Header().Get("Location"); rec.Code != http.StatusFound || got != want {
			t.Errorf("%s: %d to %q, want %d to %q", id, rec.Code, got, http.StatusFound, want)
		}
	}
}
