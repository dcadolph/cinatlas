package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testDirectory is a PlaceDirectory with one card and one country.
type testDirectory struct {
	// loading empties it.
	loading bool
}

// Covers returns Austin's card.
func (d testDirectory) Covers(int) []wikidata.PlaceCover {
	if d.loading {
		return nil
	}
	return []wikidata.PlaceCover{{Address: austins[0], Titles: []wikidata.Film{{Title: "Heat", IMDBID: heatIMDB}}}}
}

// Directory returns the United States with Austin in it.
func (d testDirectory) Directory(int) []wikidata.ContinentPlaces {
	if d.loading {
		return nil
	}
	return []wikidata.ContinentPlaces{{Name: "North America", Countries: []wikidata.CountryPlaces{{
		Name:    "United States",
		Country: wikidata.Address{Item: "Q30", Name: "United States", Slug: "united-states", Films: 900},
		Places:  austins[:1],
	}}}}
}

// pictureAtlas answers place pictures over another locator.
type pictureAtlas struct {
	locate.Atlas
	// picture answers each lookup.
	picture func() (*wikidata.Picture, error)
}

// Picture answers from the function.
func (p pictureAtlas) Picture(context.Context, string) (*wikidata.Picture, error) {
	return p.picture()
}

// TestPlacesPage checks the Places page opens with cards and the list, stays
// out of caches while either is missing, and keeps a photo through a failure.
func TestPlacesPage(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	photo := &wikidata.Picture{URL: "https://img.test/thumb/a/1600px-a.jpg", Page: "https://img.test/a", Artist: "Someone"}
	var fail error
	s.locator = pictureAtlas{Atlas: s.locator, picture: func() (*wikidata.Picture, error) {
		if fail != nil {
			return nil, fail
		}
		return photo, nil
	}}
	get := func() (string, string) {
		rec := httptest.NewRecorder()
		s.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/place", nil))
		return rec.Body.String(), rec.Header().Get("Cache-Control")
	}

	s.UsePlaceDirectory(testDirectory{loading: true})
	if s.buildPlaceCards(t.Context()) {
		t.Error("a build with no places loaded reports done")
	}
	if body, cache := get(); cache != "no-store" || !strings.Contains(body, `action="/place"`) {
		t.Errorf("loading page: cache %q", cache)
	}

	s.UsePlaceDirectory(testDirectory{})
	for _, fail = range []error{nil, errors.New("refused")} {
		if !s.buildPlaceCards(t.Context()) {
			t.Fatal("build reports no places")
		}
		body, cache := get()
		if cache == "no-store" {
			t.Error("a whole page is kept out of caches")
		}
		for _, want := range []string{
			`href="/place/austin-texas"`, "30 titles, one of them Heat", "/500px-a.jpg", "by Someone",
			"<h3>North America</h3>", "All of United States",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("fail = %v: page lacks %q", fail, want)
			}
		}
	}
}
