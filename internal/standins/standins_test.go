package standins

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// testData returns two titles and the places they need.
func testData() Data {
	return Data{
		Places: []Place{
			{Item: "Q172", Name: "Toronto", Aliases: []string{"Hogtown"}, Lat: 43.7, Lon: -79.4, Within: []string{"Q1904"}},
			{Item: "Q1904", Name: "Ontario"},
			{Item: "Q60", Name: "New York City", Aliases: []string{"New York", "NYC"}, Lat: 40.7, Lon: -74},
			{Item: "Q1297", Name: "Chicago", Lat: 41.9, Lon: -87.6},
		},
		Entries: []Entry{
			{IMDBID: "tt2", TMDBID: 2, Title: "Small", Votes: 5, Shot: "Q172", Story: "Q60", Article: "b"},
			{IMDBID: "tt1", TMDBID: 1, Title: "Big", Votes: 900, Shot: "Q172", Story: "Q1297", Article: "a"},
		},
	}
}

// titles names each pair by its title.
func titles(pairs []Pair) []string {
	var out []string
	for _, p := range pairs {
		out = append(out, p.Title)
	}
	return out
}

// TestSetLookups checks the lookups by title, by name, and by either place.
func TestSetLookups(t *testing.T) {
	t.Parallel()
	set, err := New(testData())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Name      string
		WantItems []string
		WantShot  []string
		WantStory []string
	}{{ // Test 0: A filming place, most voted title first.
		Name: "toronto", WantItems: []string{"Q172"}, WantShot: []string{"Big", "Small"},
	}, { // Test 1: A holder answers for the places inside it.
		Name: "Ontario", WantItems: []string{"Q1904"}, WantShot: []string{"Big", "Small"},
	}, { // Test 2: An alias of a story place.
		Name: "New York", WantItems: []string{"Q60"}, WantStory: []string{"Small"},
	}, { // Test 3: A place the data does not know.
		Name: "Venice",
	}, { // Test 4: No name at all.
		Name: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			items := set.Find(test.Name)
			got := [][]string{items, titles(set.ShotAt(items...)), titles(set.StoryAt(items...))}
			want := [][]string{test.WantItems, test.WantShot, test.WantStory}
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
	pairs := set.For("tt2")
	if len(pairs) != 1 || pairs[0].StoryPlace.Name != "New York City" || pairs[0].KM < 500 || pairs[0].KM > 600 {
		t.Errorf("For(tt2) = %+v", pairs)
	}
	if got := set.For("tt9"); len(got) != 0 {
		t.Errorf("For(tt9) = %+v, want none", got)
	}
}

// TestParse checks that data that does not hold together is refused.
func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Raw  string
		Want error
	}{{ // Test 0: Empty data.
		Raw: `{"places": [], "entries": []}`,
	}, { // Test 1: Not JSON.
		Raw: `places`, Want: ErrParse,
	}, { // Test 2: An unknown key.
		Raw: `{"place": []}`, Want: ErrParse,
	}, { // Test 3: A place listed twice.
		Raw: `{"places": [{"item": "Q1", "name": "A"}, {"item": "Q1", "name": "B"}]}`, Want: ErrParse,
	}, { // Test 4: An entry whose story place is missing.
		Raw: `{"places": [{"item": "Q1", "name": "A", "lat": 1}],
			"entries": [{"imdb": "tt1", "tmdb": 1, "title": "T", "shot": "Q1", "story": "Q2", "article": "a"}]}`,
		Want: ErrParse,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if _, err := Parse([]byte(test.Raw)); !errors.Is(err, test.Want) {
				t.Errorf("Parse error = %v, want %v", err, test.Want)
			}
		})
	}
}

// TestEncode checks that encoded data reads back whole and in a fixed order.
func TestEncode(t *testing.T) {
	t.Parallel()
	raw, err := Encode(testData())
	if err != nil {
		t.Fatal(err)
	}
	set, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(set.All()); got != 2 {
		t.Errorf("read back %d pairs, want 2", got)
	}
	data := testData()
	data.Entries[0], data.Entries[1] = data.Entries[1], data.Entries[0]
	again, err := Encode(data)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(raw), string(again)); diff != "" {
		t.Errorf("order of the input shows (-want +got):\n%s", diff)
	}
}

// TestDefault checks that the embedded data parses, and that no place in it
// plays a place it holds, sits in, or lies within 50 km of.
func TestDefault(t *testing.T) {
	t.Parallel()
	set, err := Parse(embedded)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range set.All() {
		if p.KM < 50 || p.ShotPlace.in([]string{p.Story}) || p.StoryPlace.in([]string{p.Shot}) {
			t.Errorf("%s: %s and %s are one place, %.0f km apart", p.Title, p.ShotPlace.Name, p.StoryPlace.Name, p.KM)
		}
	}
}
