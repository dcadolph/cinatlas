package wikidata

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestHideHomes checks a listed home gives its titles to its town, which keeps
// its own point and region, that a town the atlas lacks takes the home's place,
// that an address nobody checked goes to the town around it or loses its name,
// and that a checked office stays.
func TestHideHomes(t *testing.T) {
	t.Parallel()
	d := &atlasData{
		Spots: []atlasSpot{
			{Label: "New York City", Within: []string{"Q60", "Q30"}, At: &atlasPoint{40.7, -74}, Kind: "city"},
			{Label: "1 Example Court", Within: []string{"Q284013", "Q30", "Q11299", "Q60"}, At: &atlasPoint{40.705, -74.008}},
			{Label: "Example Farmhouse", Within: []string{"Q26622831", "Q145"}, At: &atlasPoint{53.361, -1.85}, Kind: "house"},
			{Label: "7 Example Street", Within: []string{"Q900", "Q30", "Q60"}, At: &atlasPoint{40.71, -74.01}},
			{Label: "9 Example Street", Within: []string{"Q901", "Q30"}, At: &atlasPoint{1, 2}},
			{Label: "28 Liberty Street", Within: []string{"Q1050074", "Q30", "Q60"}, At: &atlasPoint{40.707, -74.008}},
		},
		Films: []atlasFilm{
			{Title: "Both", IMDBID: "tt1", Spots: []int32{0, 1}}, {Title: "Farm", IMDBID: "tt2", Spots: []int32{2}},
			{Title: "Seven", IMDBID: "tt3", Spots: []int32{3}}, {Title: "Nine", IMDBID: "tt4", Spots: []int32{4, 5}},
		},
	}
	d.index()
	for _, s := range d.Spots {
		if slices.Contains([]string{"1 Example Court", "Example Farmhouse", "7 Example Street", "9 Example Street"}, s.Label) {
			t.Errorf("the atlas still names %q", s.Label)
		}
	}
	if diff := cmp.Diff(atlasSpot{Label: "New York City", Within: []string{"Q60", "Q30"}, At: &atlasPoint{40.7, -74}, Kind: "city"}, d.Spots[0]); diff != "" {
		t.Errorf("city mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(atlasSpot{Label: "Edale", Within: []string{"Q796625", "Q145"}, At: &atlasPoint{53.366, -1.816}, Kind: "town"}, d.Spots[2]); diff != "" {
		t.Errorf("new town mismatch (-want +got):\n%s", diff)
	}
	if s := d.Spots[4]; s.Label != "" || s.At != nil {
		t.Errorf("an address in no known town kept its name or point: %+v", s)
	}
	if got := d.Spots[5].Label; got != "28 Liberty Street" {
		t.Errorf("a checked office became %q", got)
	}
	var titles []string
	for _, f := range d.filmsAt([]string{"Q60"}) {
		titles = append(titles, f.Title)
	}
	if diff := cmp.Diff([]string{"Both", "Seven", "Nine"}, titles); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	for _, f := range d.Films[:1] {
		if diff := cmp.Diff([]int32{0}, f.Spots); diff != "" {
			t.Errorf("%s: spots mismatch (-want +got):\n%s", f.Title, diff)
		}
	}
}
