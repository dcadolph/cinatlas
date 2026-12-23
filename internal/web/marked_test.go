package web

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestMarkedTitle checks a place only a category records is listed last and
// counted, and is never in the verdict, the description, the link picture, or
// the page's facts.
func TestMarkedTitle(t *testing.T) {
	t.Parallel()
	marked := model.ResolvedLocation("Dhaka", "wikipedia category", 23.8, 90.4)
	marked.CategoryOnly = true
	both := &model.Movie{Title: "Jaat", Year: 2025,
		Locations: []model.Location{marked, model.ResolvedLocation("Mumbai", "wikidata", 19, 72.8)}}
	alone := &model.Movie{Title: "Jaat", Year: 2025, Locations: []model.Location{marked}}
	if got := leadFirst(both); got[0].Name != "Mumbai" {
		t.Errorf("first place = %s, want Mumbai", got[0].Name)
	}
	if diff := cmp.Diff(verdict{Shot: "Mumbai"}, titleVerdict(both)); diff != "" {
		t.Errorf("verdict mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(verdict{}, titleVerdict(alone)); diff != "" {
		t.Errorf("lone verdict mismatch (-want +got):\n%s", diff)
	}
	want := "Where Jaat (2025) was filmed, by Wikipedia's categories alone."
	if got := titleDescription(alone); got != want {
		t.Errorf("description = %q, want %q", got, want)
	}
	if got := titleCard(both).Shot; len(got) != 1 {
		t.Errorf("the picture pins %d places, want 1", len(got))
	}
	if got := titleCard(alone); len(got.Shot) != 0 || len(got.Detail) != 0 {
		t.Errorf("the picture says %+v of a place only a category records", got)
	}
	if got := placeNames(both.Locations); len(got) != 1 {
		t.Errorf("facts name %v, want only Mumbai", got)
	}
	if got := titleCoverage(both).Line; !strings.Contains(got, "Only a Wikipedia category records 1 of them.") {
		t.Errorf("coverage = %q, want the marked place counted", got)
	}
}

// TestPlaceCoverageUnread checks the titles left out of a place's number are
// said to be there.
func TestPlaceCoverageUnread(t *testing.T) {
	t.Parallel()
	want := "80 movies and series with recorded filming places here. 7 more, listed last, wait for a check: " +
		"a Wikipedia category puts them here and their articles name other places."
	if got := placeCoverage(80, 7, 0).Line; got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

// TestMarkedCard checks a marked title's card on a place page and in the
// films answer links its category, and a plain one does not.
func TestMarkedCard(t *testing.T) {
	t.Parallel()
	const link = "https://en.wikipedia.org/wiki/Category:Films_shot_in_Dhaka"
	s := newTestServer(t)
	marked := model.Movie{TMDBID: 1, Title: "Marked", CategoryURL: link}
	plain := model.Movie{TMDBID: 2, Title: "Plain"}
	var page bytes.Buffer
	data := pageData{Place: &placeView{Name: "Dhaka", Path: "/place/dhaka"}, PlaceMovies: []model.Movie{plain, marked}}
	if err := s.tmpl.ExecuteTemplate(&page, "index.html", data); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(page.String(), "Wikipedia category only"); got != 1 {
		t.Errorf("the page marks %d titles, want 1", got)
	}
	if !strings.Contains(page.String(), link) {
		t.Error("the mark does not link the category")
	}
	if toPlaceFilm(marked).Category != link || toPlaceFilm(plain).Category != "" {
		t.Error("the films answer does not carry the mark")
	}
}
