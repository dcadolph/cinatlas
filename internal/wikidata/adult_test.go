package wikidata

import (
	"context"
	"errors"
	"path/filepath"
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

// TestCheckNew checks a new title is asked about once, an adult one and one
// that cannot be answered for stay out, the listed titles and malformed ids
// are never asked about, and a run of failures ends the asking.
func TestCheckNew(t *testing.T) {
	t.Parallel()
	const listed, malformed = "tt0944947", "tt13443470/episodes/?season=2"
	if !wasChecked(listed) || wasChecked("tt99000001") {
		t.Fatal("checked.bin does not tell a listed title from a new one")
	}
	const clean, adult, missing, broken = "tt99000001", "tt99000002", "tt99000003", "tt99000004"
	asked := map[string]int{}
	down := false
	finder := AdultFinderFunc(func(_ context.Context, id string) (bool, bool, error) {
		asked[id]++
		if down || id == broken {
			return false, false, errors.New("down")
		}
		return id == adult, id != missing, nil
	})
	a := NewAtlas(New(), WithAdultFinder(finder, filepath.Join(t.TempDir(), "adult.json")))
	check := func(ids ...string) []string {
		data := &atlasData{}
		for _, id := range ids {
			data.Films = append(data.Films, atlasFilm{IMDBID: id})
		}
		a.checkNew(t.Context(), data)
		var kept []string
		for _, f := range data.Films {
			kept = append(kept, f.IMDBID)
		}
		return kept
	}
	for range 2 {
		got := check(listed, malformed, clean, adult, missing, broken)
		if diff := cmp.Diff([]string{listed, malformed, clean, missing}, got); diff != "" {
			t.Errorf("kept titles mismatch (-want +got):\n%s", diff)
		}
	}
	if diff := cmp.Diff(map[string]int{clean: 1, adult: 1, missing: 2, broken: 2}, asked); diff != "" {
		t.Errorf("asked mismatch (-want +got):\n%s", diff)
	}

	down = true
	clear(asked)
	fresh := []string{clean, "tt99000011", "tt99000012", "tt99000013", "tt99000014", "tt99000015", "tt99000016"}
	if diff := cmp.Diff([]string{clean}, check(fresh...)); diff != "" {
		t.Errorf("kept titles while down mismatch (-want +got):\n%s", diff)
	}
	if len(asked) != adultFailures {
		t.Errorf("asked %d times while down, want %d", len(asked), adultFailures)
	}
}
