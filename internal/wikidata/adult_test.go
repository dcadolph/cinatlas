package wikidata

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestIndexDropsAdult checks that an adult title is on no place's list and in
// none of its counts, while the other titles there keep their order and
// their doubts.
func TestIndexDropsAdult(t *testing.T) {
	t.Parallel()
	const adult = "tt0477457"
	if !adultTitles()[adult] {
		t.Fatalf("adult.txt does not list %s", adult)
	}
	d := &atlasData{
		Films: []atlasFilm{
			{Title: "First", IMDBID: "tt0000001", Spots: []int32{0}},
			{Title: "Adult", IMDBID: adult, Spots: []int32{0}},
			{Title: "Last", IMDBID: "tt0000002", Spots: []int32{0}},
		},
		Spots: []atlasSpot{{Label: "Bounty II", Within: []string{"Q1"}}},
		Unconfirmed: []atlasDrop{
			{IMDBID: adult, Spot: 0, Why: DropElsewhere},
			{IMDBID: "tt0000002", Spot: 0, Why: DropSet},
		},
	}
	d.index()
	want := []Film{
		{Title: "First", IMDBID: "tt0000001", Place: "Bounty II"},
		{Title: "Last", IMDBID: "tt0000002", Place: "Bounty II", Unconfirmed: true, Why: DropSet, Item: "Q1"},
	}
	if diff := cmp.Diff(want, d.filmsAt([]string{"Q1"})); diff != "" {
		t.Errorf("filmsAt mismatch (-want +got):\n%s", diff)
	}
	if d.spotFilms[0] != 2 {
		t.Errorf("spotFilms = %d, want 2", d.spotFilms[0])
	}
	if d.uncounted["Q1"] != 0 {
		t.Errorf("uncounted = %d, want 0", d.uncounted["Q1"])
	}
}
