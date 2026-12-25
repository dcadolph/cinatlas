package web

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/throttle"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testCatalog lists fixed places and titles.
type testCatalog struct {
	// built is when the places were pulled.
	built time.Time
	// places are the places listed.
	places []wikidata.Address
	// linked are the titles the places link.
	linked []string
	// titles are the titles listed.
	titles []string
}

// Built returns the fixed time.
func (c testCatalog) Built() time.Time { return c.built }

// CurrentAddresses returns the fixed places.
func (c testCatalog) CurrentAddresses(int) []wikidata.Address { return c.places }

// LinkedTitles returns the fixed linked titles.
func (c testCatalog) LinkedTitles(int, int) []string { return c.linked }

// FamousTitles returns the fixed titles.
func (c testCatalog) FamousTitles(int) []string { return c.titles }

// stepNext builds the filler's next page, and reports false when there is none
// or it was not saved.
func stepNext(t *testing.T, filler *pageFiller) bool {
	t.Helper()
	job, ok := filler.next()
	return ok && filler.step(t.Context(), job)
}

// TestFillerBuildsSavesAndRenews checks pages are built in order, that a
// title that does not belong is passed over, that a crawler is then given the
// saved page with no lookup, and that the oldest page is built again in time.
func TestFillerBuildsSavesAndRenews(t *testing.T) {
	t.Parallel()
	server, asked := newCachedTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	server.pages.now = func() time.Time { return now }
	// Night Shift has no poster, and no title is filed under tt404.
	filler := newPageFiller(server, testCatalog{
		places: austins[:1], titles: []string{"tt7777777", "tt404", heatIMDB},
	})
	var built []bool
	for range 5 {
		built = append(built, stepNext(t, filler))
	}
	if diff := cmp.Diff([]bool{true, false, false, true, false}, built); diff != "" {
		t.Errorf("steps mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"/movie/1-heat", "/place/austin-texas"}, storePaths(server.pages)); diff != "" {
		t.Fatalf("saved pages mismatch (-want +got):\n%s", diff)
	}

	before := asked.Load()
	rec := get(t, server.Routes(), "/movie/1-heat", googlebot)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Where was Heat filmed?") {
		t.Errorf("crawler got %d without the saved page", rec.Code)
	}
	if got := asked.Load(); got != before {
		t.Errorf("sources asked %d times for a saved page, want 0", got-before)
	}

	now = now.Add(fillRenew + time.Minute)
	if err := server.pages.Put("/place/austin-texas", "Q16559", []byte("fresh"), false); err != nil {
		t.Fatal(err)
	}
	if !stepNext(t, filler) {
		t.Error("the page past fillRenew was not built again")
	}
	if page, _ := server.pages.Find(heatIMDB); now.Sub(page.Built) > time.Second {
		t.Errorf("Heat's page was built at %v, want now", page.Built)
	}
	if stepNext(t, filler) {
		t.Error("a page was built with every page fresh")
	}
}

// TestFillerSavesPlacesBare checks a place is saved from what is stored with no
// source asked, that a refusal holds its pictures for the wait it names and
// no longer, and that the whole page then takes the bare one's place.
func TestFillerSavesPlacesBare(t *testing.T) {
	t.Parallel()
	server, asked := newPlaceServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	filler := newPageFiller(server, testCatalog{places: austins[:1]})
	if !stepNext(t, filler) || asked.Load() != 0 {
		t.Fatalf("the place was not saved from what is stored: %d requests", asked.Load())
	}
	if page, ok := server.pages.Find("Q16559"); !ok || !page.Bare {
		t.Fatalf("saved page = %+v, %v, want a bare one", page, ok)
	}

	atlas := server.locator.(posterAtlas)
	refusing := atlas
	refusing.picture = func(context.Context) (*wikidata.Picture, error) {
		return nil, fmt.Errorf("photo: %w", &wikidata.RefusedError{Status: http.StatusTooManyRequests, Wait: time.Hour})
	}
	server.locator = refusing
	if got := filler.pictureTurn(t.Context()); got != time.Hour {
		t.Errorf("rest after a refusal = %v, want the hour asked for", got)
	}
	if body, _ := server.pages.Get("/place/austin-texas"); !strings.Contains(string(body), "Austin, Texas") {
		t.Error("the refusal lost the saved page")
	}

	server.locator = atlas
	if got := filler.pictureTurn(t.Context()); got != fillPicturePause {
		t.Errorf("rest after a place = %v, want %v", got, fillPicturePause)
	}
	page, _ := server.pages.Find("Q16559")
	body, _ := server.pages.Get("/place/austin-texas")
	if page.Bare || !strings.Contains(string(body), "https://img.test/austin.jpg") {
		t.Errorf("page = %+v, want a whole one with its photo", page)
	}
	if got := filler.pictureTurn(t.Context()); got != fillIdle {
		t.Errorf("rest with every place whole = %v, want %v", got, fillIdle)
	}
}

// TestFillerFollowsMovedPlaces checks a place whose address changed is saved
// again at once, and that its old address goes.
func TestFillerFollowsMovedPlaces(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := server.pages.Put("/place/austin-q16559", "Q16559", []byte("old"), false); err != nil {
		t.Fatal(err)
	}
	if !stepNext(t, newPageFiller(server, testCatalog{places: austins[:1]})) {
		t.Fatal("the moved place was not saved")
	}
	if diff := cmp.Diff([]string{"/place/austin-texas"}, storePaths(server.pages)); diff != "" {
		t.Errorf("saved pages mismatch (-want +got):\n%s", diff)
	}
}

// TestFillerRedrawsAfterPull checks a place's saved page is drawn again once
// the places are pulled anew, and only once.
func TestFillerRedrawsAfterPull(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	server.pages.now = func() time.Time { return now }
	filler := newPageFiller(server, testCatalog{places: austins[:1], built: now})
	filler.people = nil
	if !stepNext(t, filler) || stepNext(t, filler) {
		t.Fatal("the place was not saved once")
	}
	now = now.Add(time.Hour)
	filler.catalog = testCatalog{places: austins[:1], built: now.Add(-time.Minute)}
	if !stepNext(t, filler) {
		t.Error("a page older than the places' facts was not drawn again")
	}
	if stepNext(t, filler) {
		t.Error("a page newer than the places' facts was drawn again")
	}
}

// TestPictureWait checks which errors hold the pictures, and for how long.
func TestPictureWait(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         error
		WantResult time.Duration
		WantHeld   bool
	}{{  // Test 0: No error.
	}, { // Test 1: A failure that is not a refusal.
		In: errors.New("broken"),
	}, { // Test 2: A refusal names its wait.
		In: &wikidata.RefusedError{Wait: 2 * time.Hour}, WantResult: 2 * time.Hour, WantHeld: true,
	}, { // Test 3: A refusal of no time still rests.
		In: &wikidata.RefusedError{}, WantResult: fillPicturePause, WantHeld: true,
	}, { // Test 4: A pause already asked for.
		In: &throttle.BusyError{Until: time.Now().Add(time.Hour)}, WantResult: time.Hour, WantHeld: true,
	}, { // Test 5: A full queue.
		In: throttle.ErrBusy, WantResult: fillPictureBusy, WantHeld: true,
	}}
	for testNum, test := range tests {
		got, held := pictureWait(test.In)
		if held != test.WantHeld || got.Round(time.Minute) != test.WantResult.Round(time.Minute) {
			t.Errorf("test %d: pictureWait = %v, %v, want %v, %v", testNum, got, held, test.WantResult, test.WantHeld)
		}
	}
}

// TestFillerOrderAndPace checks places go before titles and linked titles
// before famous ones, and that the filler slows for people but not crawlers.
func TestFillerOrderAndPace(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	filler := newPageFiller(server, testCatalog{
		places: austins[:1], linked: []string{"tt7777777", heatIMDB}, titles: []string{"tt404"},
	})
	var order []string
	for {
		job, ok := filler.next()
		if !ok {
			break
		}
		order = append(order, job.key)
		filler.failed.Put(job.key, struct{}{})
	}
	if diff := cmp.Diff([]string{"Q16559", "tt7777777", heatIMDB, "tt404"}, order); diff != "" {
		t.Errorf("order mismatch (-want +got):\n%s", diff)
	}

	site := server.NoteVisits(http.NotFoundHandler())
	get(t, site, "/", googlebot)
	get(t, site, "/robots.txt", "Safari")
	if server.visited() {
		t.Error("a crawler or a robots.txt fetch counts as a visit")
	}
	filler = newPageFiller(server, testCatalog{linked: []string{heatIMDB}})
	if got := filler.drawTurn(t.Context()); got != fillTitlePause {
		t.Errorf("rest after a title = %v, want %v", got, fillTitlePause)
	}
	get(t, site, "/", "Safari")
	server.pages.Remove(heatIMDB)
	if got := filler.drawTurn(t.Context()); got != fillTitleBusy {
		t.Errorf("rest with people on the site = %v, want %v", got, fillTitleBusy)
	}
}

// TestFillerWaitsForMemory checks no page is built while memory is short.
func TestFillerWaitsForMemory(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	filler := newPageFiller(server, testCatalog{})
	for spare, want := range map[int64]bool{fillSpare - 1: false, fillSpare: true} {
		ctx, cancel := context.WithCancel(t.Context())
		filler.spare = func() (int64, bool) {
			if spare < fillSpare {
				cancel()
			}
			return spare, true
		}
		took := false
		filler.loop(ctx, func(context.Context) time.Duration {
			took = true
			cancel()
			return time.Hour
		})
		if took != want {
			t.Errorf("with %d bytes spare a turn was taken: %v, want %v", spare, took, want)
		}
	}
}

// TestFillerLeavesFailuresAlone checks a page that fails is tried once and
// then passed over, and that a title that stops belonging loses its page.
func TestFillerLeavesFailuresAlone(t *testing.T) {
	t.Parallel()
	server, _ := newCachedTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	server.pages.now = func() time.Time { return now }
	atlantis := wikidata.Address{Item: "Q0", Name: "Atlantis", Slug: "atlantis", Films: 9}
	filler := newPageFiller(server, testCatalog{places: []wikidata.Address{atlantis}, titles: []string{heatIMDB}})
	if stepNext(t, filler) {
		t.Error("a place with no page was saved")
	}
	if job, ok := filler.next(); !ok || job.key != heatIMDB {
		t.Errorf("next = %+v, %v, want the title after the failure", job, ok)
	}
	if !stepNext(t, filler) {
		t.Fatal("the title was not saved")
	}
	server.explicitHand = map[string]bool{heatIMDB: true}
	now = now.Add(fillRenew + time.Minute)
	if stepNext(t, filler) || len(server.pages.All()) != 0 {
		t.Errorf("pages = %v, want none once the title is explicit", storePaths(server.pages))
	}
}

// tmdbAnswering returns base with every lookup by IMDB id answered by answer.
func tmdbAnswering(answer func() (*http.Response, error)) func(http.RoundTripper) http.RoundTripper {
	return func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasPrefix(r.URL.Path, "/find/") {
				return answer()
			}
			return base.RoundTrip(r)
		})
	}
}

// TestFillerRestsAfterFailures checks a title TMDB lacks costs the normal rest
// and is then known to be missing, and that every other failure costs the long
// rest and is tried again after fillRetry.
func TestFillerRestsAfterFailures(t *testing.T) {
	t.Parallel()
	reply := func(status int, body string) func() (*http.Response, error) {
		return func() (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
	}
	tests := []struct {
		Name     string
		Answer   func() (*http.Response, error)
		WantRest time.Duration
		// WantLeft is how long the title is left alone, for a failure.
		WantLeft time.Duration
		// WantLacks reports whether the title is then known to be missing.
		WantLacks bool
	}{{ // Test 0: TMDB finds nothing under the id.
		Name: "none", Answer: reply(http.StatusOK, `{"movie_results":[],"tv_results":[]}`),
		WantRest: fillTitleBusy, WantLacks: true,
	}, { // Test 1: TMDB answers 404.
		Name: "404", Answer: reply(http.StatusNotFound, `{}`), WantRest: fillTitleBusy, WantLacks: true,
	}, { // Test 2: The lookup times out.
		Name: "timeout", Answer: func() (*http.Response, error) { return nil, context.DeadlineExceeded },
		WantRest: fillTitleFail, WantLeft: fillRetry,
	}, { // Test 3: TMDB is asked too often.
		Name: "429", Answer: reply(http.StatusTooManyRequests, `{}`), WantRest: fillTitleFail, WantLeft: fillRetry,
	}, { // Test 4: TMDB is down.
		Name: "503", Answer: reply(http.StatusServiceUnavailable, `{}`), WantRest: fillTitleFail, WantLeft: fillRetry,
	}, { // Test 5: The key is refused.
		Name: "401", Answer: reply(http.StatusUnauthorized, `{}`), WantRest: fillTitleFail, WantLeft: fillRetry,
	}, { // Test 6: The answer cannot be read.
		Name: "unreadable", Answer: reply(http.StatusOK, `<html>`), WantRest: fillTitleFail, WantLeft: fillRetry,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("%d_%s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			server := newTestServerOver(t, tmdbAnswering(test.Answer))
			if err := server.UsePageStore(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			server.lastVisit.Store(server.now().Unix())
			filler := newPageFiller(server, testCatalog{titles: []string{"tt404"}})
			start := time.Now()
			now := start
			clock := func() time.Time { return now }
			filler.failed.now, filler.skipped.now = clock, clock
			if got := filler.drawTurn(t.Context()); got != test.WantRest {
				t.Errorf("rest = %v, want %v", got, test.WantRest)
			}
			if got := server.tmdb.Lacks("tt404"); got != test.WantLacks {
				t.Errorf("Lacks = %v, want %v", got, test.WantLacks)
			}
			if test.WantLacks {
				if job, ok := filler.next(); ok {
					t.Errorf("next = %+v for a missing title, want none", job)
				}
				return
			}
			now = start.Add(test.WantLeft - time.Minute)
			if job, ok := filler.next(); ok {
				t.Errorf("next = %+v before %v, want none", job, test.WantLeft)
			}
			now = start.Add(test.WantLeft + time.Minute)
			if _, ok := filler.next(); !ok {
				t.Errorf("the title is not tried again after %v", test.WantLeft)
			}
		})
	}
}

// TestFillerDoubtsMissingRuns checks a long run of titles TMDB says it lacks
// is treated as trouble at TMDB, and that one title it knows ends the run.
func TestFillerDoubtsMissingRuns(t *testing.T) {
	t.Parallel()
	server, _ := newCachedTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	const run = 10
	var lacking []string
	for i := range run + 1 {
		lacking = append(lacking, fmt.Sprintf("tt404%02d", i))
	}
	filler := newPageFiller(server, testCatalog{titles: append(slices.Clone(lacking), heatIMDB, "tt40499")})
	for i, key := range lacking {
		want := fillTitlePause
		if i+1 >= run {
			want = fillTitleFail
		}
		if got := filler.drawTurn(t.Context()); got != want {
			t.Errorf("rest after %s = %v, want %v", key, got, want)
		}
	}
	for _, key := range lacking {
		_, failed := filler.failed.Get(key)
		if lacks := server.tmdb.Lacks(key); lacks || !failed {
			t.Errorf("%s lacking = %v, failed = %v, want only failed", key, lacks, failed)
		}
	}
	if got := filler.drawTurn(t.Context()); got != fillTitlePause || len(filler.missing) != 0 {
		t.Errorf("rest = %v with %d missing after a known title, want %v and none", got, len(filler.missing), fillTitlePause)
	}
	if got := filler.drawTurn(t.Context()); got != fillTitlePause {
		t.Errorf("rest after a new run starts = %v, want %v", got, fillTitlePause)
	}
	if !server.tmdb.Lacks("tt40499") {
		t.Error("the first title of a new run is not left alone")
	}
}

// TestMissingTitleLosesPage checks a title TMDB no longer has loses its saved
// page and its line in the sitemap once TMDB knows another title, and that its
// address answers 404 to people and crawlers.
func TestMissingTitleLosesPage(t *testing.T) {
	t.Parallel()
	server, _ := newCachedTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	const gone, path = "tt40400", "/movie/404-gone"
	if err := server.pages.Put(path, gone, []byte("page"), false); err != nil {
		t.Fatal(err)
	}
	filler := newPageFiller(server, testCatalog{})
	filler.step(t.Context(), fillJob{key: gone})
	if _, ok := server.pages.Find(gone); !ok {
		t.Error("the page went before TMDB was known to answer")
	}
	filler.step(t.Context(), fillJob{key: heatIMDB})
	routes := server.Routes()
	if body := get(t, routes, "/sitemap.xml", "Safari").Body.String(); strings.Contains(body, path) || !strings.Contains(body, "/movie/1-heat") {
		t.Errorf("the sitemap still lists %s, or lacks Heat", path)
	}
	for _, agent := range []string{"Safari", googlebot} {
		if rec := get(t, routes, "/movie?imdb="+gone, agent); rec.Code != http.StatusNotFound {
			t.Errorf("status for %s = %d, want 404", agent, rec.Code)
		}
	}
}

// TestSitemap checks the sitemap lists the main and saved pages with the day
// each was built, never After dark, and that numbered files exist only as far
// as the addresses go.
func TestSitemap(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	server.pages.now = func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }
	if err := server.pages.Put("/movie/1-heat", heatIMDB, []byte("heat"), false); err != nil {
		t.Fatal(err)
	}
	routes := server.Routes()
	rec := get(t, routes, "/sitemap.xml", googlebot)
	var got urlSet
	if err := xml.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("sitemap does not parse: %v", err)
	}
	want := []sitemapEntry{
		{Loc: "https://cinatlas.com/"}, {Loc: "https://cinatlas.com/play"}, {Loc: "https://cinatlas.com/place"},
		{Loc: "https://cinatlas.com/near"}, {Loc: "https://cinatlas.com/doubles"}, {Loc: "https://cinatlas.com/person"},
		{Loc: "https://cinatlas.com/movie/1-heat", LastMod: "2026-12-22"},
	}
	if diff := cmp.Diff(want, got.URLs); diff != "" {
		t.Errorf("sitemap mismatch (-want +got):\n%s", diff)
	}
	for _, path := range mainPages {
		if rec := get(t, routes, path, googlebot); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d for a crawler, want 200", path, rec.Code)
		}
	}
	for path, want := range map[string]int{
		"/sitemap/1.xml": http.StatusOK, "/sitemap/2.xml": http.StatusNotFound, "/sitemap/0.xml": http.StatusNotFound,
		"/sitemap/1": http.StatusNotFound, "/sitemap/x.xml": http.StatusNotFound,
	} {
		if rec := get(t, routes, path, "Safari"); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}

// TestSitemapSplits checks every address lands in exactly one file and no
// file is over its size.
func TestSitemapSplits(t *testing.T) {
	t.Parallel()
	for count, wantFiles := range map[int]int{1: 1, sitemapSize: 1, sitemapSize + 1: 2, 3 * sitemapSize: 3} {
		entries := make([]sitemapEntry, count)
		for i := range entries {
			entries[i].Loc = fmt.Sprint(i)
		}
		if got := sitemapParts(count); got != wantFiles {
			t.Errorf("sitemapParts(%d) = %d, want %d", count, got, wantFiles)
		}
		var joined []sitemapEntry
		for n := 1; n <= wantFiles; n++ {
			part := sitemapPart(entries, n)
			if len(part) == 0 || len(part) > sitemapSize {
				t.Errorf("file %d of %d addresses holds %d", n, count, len(part))
			}
			joined = append(joined, part...)
		}
		if !slices.Equal(entries, joined) {
			t.Errorf("the files of %d addresses do not join to the whole", count)
		}
	}
}

// TestAgainTurnNumbers checks a refresh asks about the titles whose TMDB number
// is not known, and not about those whose number is.
func TestAgainTurnNumbers(t *testing.T) {
	t.Parallel()
	server, _ := newCachedTestServer(t)
	const known, fresh = "tt0120338", "tt7777777"
	built := time.Unix(1_800_000_000, 0)
	filler := newPageFiller(server, testCatalog{built: built, titles: []string{known, fresh}})
	filler.againTurn(t.Context())
	if slices.Contains(filler.again, known) || filler.again[len(filler.again)-1] != fresh {
		t.Fatalf("%d titles to ask about, want %s last and no %s", len(filler.again), fresh, known)
	}
	filler.again = []string{fresh}
	filler.againTurn(t.Context())
	if got := server.tmdb.TitlesNumbered(model.MediaTV, 77); !slices.Contains(got, fresh) {
		t.Errorf("series 77 is %v, want %s", got, fresh)
	}
}

// TestFillerSavesPeople checks people come after places and before titles, that
// they wait for the places, that their pages are drawn again after a refresh,
// and that the sitemap leaves them out while crawlers are kept from them.
func TestFillerSavesPeople(t *testing.T) {
	t.Parallel()
	server, _ := newCachedTestServer(t)
	server.UsePlaceAddresses(testAddresses{})
	server.UseTitlePlacer(testPlacer{})
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	server.pages.now = func() time.Time { return now }
	const clint = "/people/190-clint-eastwood"
	filler := newPageFiller(server, testCatalog{titles: []string{heatIMDB}})
	filler.people = []listedPerson{{ID: 190, Name: "Clint Eastwood"}}
	if job, _ := filler.next(); job.key != heatIMDB {
		t.Errorf("next = %+v before the places load, want the title", job)
	}
	filler.catalog = testCatalog{places: austins[:1], titles: []string{heatIMDB}, built: now}
	var order []string
	for range 3 {
		job, _ := filler.next()
		order = append(order, job.key)
		if !filler.step(t.Context(), job) {
			t.Fatalf("%s was not saved", job.key)
		}
	}
	if diff := cmp.Diff([]string{"Q16559", "person/190", heatIMDB}, order); diff != "" {
		t.Errorf("order mismatch (-want +got):\n%s", diff)
	}
	if body, ok := server.pages.Get(clint); !ok || !strings.Contains(string(body), "Filming locations of their films and series") {
		t.Errorf("no page saved at %s", clint)
	}
	if body := get(t, server.Routes(), "/sitemap.xml", "Safari").Body.String(); !strings.Contains(body, siteURL+clint+"</loc>") {
		t.Errorf("the sitemap does not list %s", clint)
	}
	for path, want := range map[string]int{clint: http.StatusOK, "/people/suggest": http.StatusForbidden} {
		if got := get(t, server.Routes(), path, googlebot).Code; got != want {
			t.Errorf("a crawler gets %d at %s, want %d", got, path, want)
		}
	}
	now = now.Add(time.Hour)
	filler.catalog = testCatalog{titles: []string{heatIMDB}, built: now.Add(-time.Minute)}
	if got := filler.drawTurn(t.Context()); got != fillTitlePause {
		t.Errorf("rest after a person = %v, want %v", got, fillTitlePause)
	}
	if page, _ := server.pages.Find("person/190"); !page.Built.Equal(now) {
		t.Errorf("the person's page was built at %v, want again after the refresh", page.Built)
	}
	if job, ok := filler.next(); ok {
		t.Errorf("next = %+v with every page fresh, want none", job)
	}
}

// TestFillerSaveOutOfTime checks a page drawn after its time ran out is not
// kept, since what it lacks may only not have been asked for.
func TestFillerSaveOutOfTime(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	filler := newPageFiller(server, testCatalog{places: austins[:1]})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := filler.save(ctx, "Q16559", "/place/austin-texas", true); !errors.Is(err, context.Canceled) {
		t.Errorf("save = %v, want the ended context", err)
	}
	if _, ok := server.pages.Find("Q16559"); ok {
		t.Error("a page drawn out of time was kept")
	}
}
