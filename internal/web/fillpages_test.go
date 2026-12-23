package web

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testCatalog lists fixed places and titles.
type testCatalog struct {
	// places are the places listed.
	places []wikidata.Address
	// titles are the titles listed.
	titles []string
}

// CurrentAddresses returns the fixed places.
func (c testCatalog) CurrentAddresses(int) []wikidata.Address { return c.places }

// FamousTitles returns the fixed titles.
func (c testCatalog) FamousTitles(int) []string { return c.titles }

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
		built = append(built, filler.step(t.Context()))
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
	if err := server.pages.Put("/place/austin-texas", "Q16559", []byte("fresh")); err != nil {
		t.Fatal(err)
	}
	if !filler.step(t.Context()) {
		t.Error("the page past fillRenew was not built again")
	}
	if page, _ := server.pages.Find(heatIMDB); now.Sub(page.Built) > time.Second {
		t.Errorf("Heat's page was built at %v, want now", page.Built)
	}
	if filler.step(t.Context()) {
		t.Error("a page was built with every page fresh")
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
	if filler.step(t.Context()) {
		t.Error("a place with no page was saved")
	}
	if job, ok := filler.next(); !ok || job.key != heatIMDB {
		t.Errorf("next = %+v, %v, want the title after the failure", job, ok)
	}
	if !filler.step(t.Context()) {
		t.Fatal("the title was not saved")
	}
	server.explicitHand = map[string]bool{heatIMDB: true}
	now = now.Add(fillRenew + time.Minute)
	if filler.step(t.Context()) || len(server.pages.All()) != 0 {
		t.Errorf("pages = %v, want none once the title is explicit", storePaths(server.pages))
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
	if err := server.pages.Put("/movie/1-heat", heatIMDB, []byte("heat")); err != nil {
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
