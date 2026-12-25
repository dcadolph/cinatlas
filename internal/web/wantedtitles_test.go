package web

import (
	"net/http"
	"testing"
	"time"
)

// TestRefusedTitleIsNext checks a placed title a crawler is refused gets the
// next page, that any other is only counted, and that an old address leads to
// the page saved at the new one.
func TestRefusedTitleIsNext(t *testing.T) {
	t.Parallel()
	const series, other = "tt7777777", "tt9999999"
	server, _ := newCachedTestServer(t)
	server.UseTitlePlacer(testPlacer{})
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := server.tmdb.Learn(t.Context(), series); err != nil {
		t.Fatal(err)
	}
	routes := server.Routes()
	filler := newPageFiller(server, testCatalog{titles: []string{other}, built: time.Now()})
	filler.people = nil
	for _, path := range []string{"/tv/77-night-shift", "/tv/77-night-shift", "/movie/424242-unknown"} {
		if rec := get(t, routes, path, googlebot); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: %d, want 503", path, rec.Code)
		}
	}
	if placed, unplaced, waiting := server.wanted.totals(); placed != 2 || unplaced != 1 || waiting != 1 {
		t.Errorf("totals = %d %d %d, want 2 1 1", placed, unplaced, waiting)
	}
	job, _ := filler.next()
	if job.key != series {
		t.Fatalf("next = %q, want the refused title", job.key)
	}
	if err := server.pages.Put("/tv/77-night-shift", series, []byte("page"), false); err != nil {
		t.Fatal(err)
	}
	if rec := get(t, routes, "/tv/77-night-shift", googlebot); rec.Code != http.StatusOK {
		t.Errorf("a crawler got %d after the page was saved, want 200", rec.Code)
	}
	rec := get(t, routes, "/tv/77-old-name", googlebot)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/tv/77-night-shift" {
		t.Errorf("old address: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	filler.wantedDay, filler.wantedBuilt = time.Now().UTC().Format(time.DateOnly), wantedPerDay
	server.wanted.add([]string{"tt1234567"})
	if job, ok := filler.nextWanted(); ok {
		t.Errorf("nextWanted = %q past the day's limit", job.key)
	}
}
