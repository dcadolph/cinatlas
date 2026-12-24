package wikidata

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestPlacesOf checks which of a title's places a person's page is given.
func TestPlacesOf(t *testing.T) {
	t.Parallel()
	const uk, england, london = "Q145", "Q21", "Q84"
	spots := []atlasSpot{
		{Label: "London", Within: []string{london, england, uk}, Kind: cityKind},
		{Label: "Studio", Within: []string{"Q900001", london, england, uk}, Kind: "studio"},
		{Label: "United Kingdom", Within: []string{uk}, Kind: countryKind},
		{Label: "Europe", Within: []string{"Q46"}},
		{Label: "", Within: []string{"Q900002", uk}},
		{Label: "One", Within: []string{"Q900003", "Q900004", uk}},
		{Label: "Two", Within: []string{"Q900004", "Q900003", uk}},
	}
	films := []atlasFilm{
		{Title: "Both", IMDBID: "tt0000001", Spots: []int32{0, 1}},
		{Title: "City", IMDBID: "tt0000002", Spots: []int32{0}},
		{Title: "Country", IMDBID: "tt0000003", Spots: []int32{2, 3, 4}},
		{Title: "Confirmed country", IMDBID: "tt0000004", Spots: []int32{2}},
		{Title: "Doubtful", IMDBID: "tt0000005", Spots: []int32{0, 1}},
		{Title: "Loop", IMDBID: "tt0000006", Spots: []int32{5, 6}},
	}
	a := NewAtlas(New(), WithConfirmedPairs([]ConfirmedPair{{IMDBID: "tt0000004", Place: uk}}))
	if _, ready := a.PlacesOf("tt0000001"); ready {
		t.Error("ready with no copy loaded")
	}
	data := &atlasData{Films: films, Spots: spots,
		Unconfirmed: []atlasDrop{{IMDBID: "tt0000005", Spot: 1, Why: DropCategory}}}
	data.index()
	a.swap(data)
	tests := []struct {
		IDs          []string
		WantSmallest []string
		WantOthers   []string
	}{
		{IDs: []string{"tt0000001"}, WantSmallest: []string{"Q900001"}, WantOthers: []string{london}}, // Test 0: The studio stands for its city.
		{IDs: []string{"tt0000002"}, WantSmallest: []string{london}},                                  // Test 1: The city alone.
		{IDs: []string{"tt0000003"}},                                                                    // Test 2: A country, a continent, and no name.
		{IDs: []string{"tt0000004"}, WantSmallest: []string{uk}},                                        // Test 3: A country confirmed by hand.
		{IDs: []string{"tt0000005"}, WantSmallest: []string{london}},                                    // Test 4: A doubtful studio is not there.
		{IDs: []string{"tt0000006"}, WantSmallest: []string{"Q900003", "Q900004"}},                      // Test 5: Each inside the other.
		{IDs: []string{"tt0000002", "tt0000006"}, WantSmallest: []string{london, "Q900003", "Q900004"}}, // Test 6: Two titles as one.
		{IDs: []string{"tt0000009"}},                                                                    // Test 7: No such title.
	}
	for testNum, test := range tests {
		places, ready := a.PlacesOf(test.IDs...)
		if !ready {
			t.Fatalf("test %d: not ready", testNum)
		}
		var smallest, others []string
		for _, p := range places {
			if p.Smallest {
				smallest = append(smallest, p.Item)
			} else {
				others = append(others, p.Item)
			}
			if p.Country != uk {
				t.Errorf("test %d: %s is in %q, want %s", testNum, p.Name, p.Country, uk)
			}
		}
		if diff := cmp.Diff(test.WantSmallest, smallest, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d smallest mismatch (-want +got):\n%s", testNum, diff)
		}
		if diff := cmp.Diff(test.WantOthers, others, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d others mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}
