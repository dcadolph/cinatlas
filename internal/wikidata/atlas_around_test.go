package wikidata

import (
	"context"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestAround checks a point finds the titles shot near it, each at its
// nearest place, and none for a country's middle, a county's, or a place that
// may only be the setting.
func TestAround(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Town", Within: []string{"Q9999801", "Q30"}, At: &atlasPoint{30, -97}},
		{Label: "Next Town", Within: []string{"Q9999802", "Q30"}, At: &atlasPoint{30.2, -97}},
		{Label: "Far Town", Within: []string{"Q9999803", "Q30"}, At: &atlasPoint{35, -97}},
		{Label: "Dry County", Within: []string{"Q9999804", "Q30"}, At: &atlasPoint{30, -97}},
		{Label: "United States", Within: []string{"Q30"}, At: &atlasPoint{30, -97}},
		{Label: "Lost Town", Within: []string{"Q9999805", "Q30"}},
	}, Films: []atlasFilm{
		{Title: "Both", IMDBID: "tt1", Spots: []int32{1, 0}},
		{Title: "Far", IMDBID: "tt2", Spots: []int32{2}},
		{Title: "Wide", IMDBID: "tt3", Spots: []int32{3, 4, 5}},
		{Title: "Setting", IMDBID: "tt4", Spots: []int32{0}},
		{Title: "Next", Year: 1999, IMDBID: "tt5", Spots: []int32{1}},
	}, Unconfirmed: []atlasDrop{{IMDBID: "tt4", Spot: 0, Why: DropSet}}}
	d.index()
	a := NewAtlas(New())
	if a.Around(30, -97, 50) != nil || a.PlacesAround(30, -97, 50, 1, 3) != nil {
		t.Error("a point has neighbors before a copy loads")
	}
	if a.PointsKnown() {
		t.Error("points are known before a copy loads")
	}
	a.swap(&atlasData{Spots: []atlasSpot{{Label: "Town", Within: []string{"Q9999801"}}}})
	if a.PointsKnown() {
		t.Error("points are known in a copy that has none")
	}
	a.swap(d)
	if !a.PointsKnown() {
		t.Error("points are not known in a copy that has them")
	}
	got := a.Around(30, -97, 50)
	for i := range got {
		got[i].KM = float64(int(got[i].KM))
	}
	want := []NearFilm{
		{Film: Film{Title: "Both", IMDBID: "tt1", Place: "Town"}},
		{Film: Film{Title: "Next", Year: 1999, IMDBID: "tt5", Place: "Next Town"}, KM: 22},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	for id, want := range map[string]int{"tt1": 2, "tt3": 1, "tt4": 0, "tt9": 0} {
		if n, known := a.PrecisePlaces(id); n != want || !known {
			t.Errorf("PrecisePlaces(%s) = %d, %v, want %d", id, n, known, want)
		}
	}
	if _, known := NewAtlas(New()).PrecisePlaces("tt1"); known {
		t.Error("precise places are known before a copy loads")
	}
	if got := a.Around(-60, 10, 250); got != nil {
		t.Errorf("an empty sea has %v", got)
	}
	var places []string
	for _, p := range a.PlacesAround(30, -97, 50, 1, 3) {
		places = append(places, p.Name)
	}
	slices.Sort(places)
	if diff := cmp.Diff([]string{"Next Town, United States", "Town, United States"}, places); diff != "" {
		t.Errorf("places mismatch (-want +got):\n%s", diff)
	}
}

// TestLandmark checks a name leads to where its place is, that a country is
// marked wide, and that an unknown name leads nowhere.
func TestLandmark(t *testing.T) {
	t.Parallel()
	a := newAtlasWorld(t, "")
	if _, ok, err := a.Landmark(context.Background(), "Paris"); ok || err != nil {
		t.Errorf("before a copy loads: %v, %v", ok, err)
	}
	if err := a.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Name     string
		WantOK   bool
		WantWide bool
	}{
		{Name: "France", WantOK: true, WantWide: true}, // Test 0: A country is found, and wide.
		{Name: "Nowhere"}, // Test 1: An unknown name is not found.
		{Name: " "},       // Test 2: Nor is a blank one.
	}
	for testNum, test := range tests {
		got, ok, err := a.Landmark(context.Background(), test.Name)
		if err != nil || ok != test.WantOK || got.Wide != test.WantWide {
			t.Errorf("test %d: got %+v, %v, %v", testNum, got, ok, err)
		}
	}
}
