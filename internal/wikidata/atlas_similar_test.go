package wikidata

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestSimilar checks a misspelled place finds the closest spelling, and a
// short or distant name finds nothing.
func TestSimilar(t *testing.T) {
	t.Parallel()
	book := addressBook{byLabel: map[string][]int32{}}
	for i, p := range []struct {
		label, name string
		films       int
	}{
		{"vancouver", "Vancouver, British Columbia", 500}, {"pittsburgh", "Pittsburgh, Pennsylvania", 90},
		{"vancouver", "Vancouver, Washington", 3}, {"bari", "Bari, Italy", 2}, {"pittsburg", "Pittsburg, Kansas", 1},
	} {
		book.all = append(book.all, Address{Name: p.name, Films: p.films})
		book.byLabel[p.label] = append(book.byLabel[p.label], int32(i))
	}
	tests := []struct {
		Name       string
		AtLeast    int
		WantResult []string
	}{
		{Name: "Vancover", WantResult: []string{"Vancouver, British Columbia", "Vancouver, Washington"}}, // Test 0: One letter off.
		{Name: "Vancover", AtLeast: 8, WantResult: []string{"Vancouver, British Columbia"}},              // Test 1: Only places with enough films.
		{Name: "Pitsburg", WantResult: []string{"Pittsburg, Kansas"}},                                    // Test 2: The closest spelling hides the next.
		{Name: "Pittsburg, Pennsylvania", WantResult: []string{"Pittsburgh, Pennsylvania"}},              // Test 3: A region is held against regions.
		{Name: "Bar"},         // Test 4: Too short to tell.
		{Name: "Barry"},       // Test 5: Two letters off a short name.
		{Name: "Vladivostok"}, // Test 6: Nothing alike.
	}
	for testNum, test := range tests {
		var got []string
		for _, addr := range book.similar(test.Name, test.AtLeast, 3) {
			got = append(got, addr.Name)
		}
		if diff := cmp.Diff(test.WantResult, got); diff != "" {
			t.Errorf("test %d: similar(%q) (-want +got):\n%s", testNum, test.Name, diff)
		}
	}
	if got := NewAtlas(New()).Similar("Vancover", 0, 3); got != nil {
		t.Errorf("similar before a copy loads = %v", got)
	}
}
