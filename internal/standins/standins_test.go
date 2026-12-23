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
// plays a place it holds, sits in, or lies within handKM of.
func TestDefault(t *testing.T) {
	t.Parallel()
	// handKM is lower than the 50 km the gatherer asks of pairs nobody has read.
	// The limit catches two names for one area, and a person reading the
	// article's sentence already rules that out. Every embedded pair is read.
	const handKM = 30
	set, err := Parse(embedded)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range set.All() {
		if p.KM < handKM || p.ShotPlace.in([]string{p.Story}) || p.StoryPlace.in([]string{p.Shot}) {
			t.Errorf("%s: %s and %s are one place, %.0f km apart", p.Title, p.ShotPlace.Name, p.StoryPlace.Name, p.KM)
		}
	}
}

// TestStoryName checks that a made-up place shows its own name and leaves the
// real place around it as it was.
func TestStoryName(t *testing.T) {
	t.Parallel()
	set, err := New(Data{
		Places: []Place{{Item: "Q34404", Name: "New Orleans", Lat: 29.95, Lon: -90.07},
			{Item: "Q99", Name: "California", Lat: 37, Lon: -120}, {Item: "Q65", Name: "Los Angeles", Lat: 34, Lon: -118}},
		Entries: []Entry{
			{IMDBID: "tt1", TMDBID: 1, Title: "Hero", Shot: "Q34404", Story: "Q99", StoryName: "Coast City (fictional)"},
			{IMDBID: "tt2", TMDBID: 2, Title: "Plain", Shot: "Q34404", Story: "Q99"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"tt1": "Coast City (fictional)", "tt2": "California"} {
		if got := set.For(id); len(got) != 1 || got[0].StoryPlace.Name != want {
			t.Errorf("For(%s) = %+v, want the story at %s", id, got, want)
		}
	}
}

// TestDefaultLeads checks which of the embedded pairs sum their title up: a
// main setting does, a single scene does not, and no title has two.
func TestDefaultLeads(t *testing.T) {
	t.Parallel()
	set, err := Parse(embedded)
	if err != nil {
		t.Fatal(err)
	}
	leads := map[string]int{}
	for _, p := range set.All() {
		if p.Leads {
			leads[p.IMDBID]++
		}
	}
	for id, n := range leads {
		if n > 1 {
			t.Errorf("%s has %d leading pairs, want at most one", id, n)
		}
	}
	for id, want := range map[string]int{
		"tt0467406": 1, // Juno, Vancouver as Minnesota.
		"tt0468569": 0, // The Dark Knight, one scene at sea.
		"tt0087843": 0, // Once Upon a Time in America, one building.
		"tt0105112": 0, // Patriot Games, one house.
	} {
		if leads[id] != want {
			t.Errorf("%s has %d leading pairs, want %d", id, leads[id], want)
		}
	}
}

// TestOnePlace checks a stand-in filed under the second record of a place
// moves to the record that stays, which answers to both names.
func TestOnePlace(t *testing.T) {
	t.Parallel()
	gone := Place{Item: "Q24075247", Name: "Pinewood Atlanta Studios", Lat: 33.47, Lon: -84.51}
	stays := Place{Item: "Q101546977", Name: "Trilith Studios", Lat: 33.47, Lon: -84.51}
	for testNum, places := range [][]Place{{gone, stays}, {gone}} { // Test 0: Both records. Test 1: Only the one that goes.
		data := testData()
		data.Places = append(data.Places, places...)
		data.Entries = []Entry{{IMDBID: "tt3", TMDBID: 3, Title: "Moved", Shot: "Q24075247", Story: "Q60", Article: "c"}}
		if len(places) == 2 {
			data.Entries = append(data.Entries, Entry{IMDBID: "tt3", TMDBID: 3, Title: "Moved", Shot: "Q101546977", Story: "Q60", Article: "c"})
		}
		set, err := New(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Trilith Studios", "Pinewood Atlanta Studios"} {
			pairs := set.ShotAt(set.Find(name)...)
			if len(pairs) != 1 || pairs[0].ShotPlace.Name != "Trilith Studios" {
				t.Errorf("test %d: %s lists %+v, want one stand-in at Trilith Studios", testNum, name, pairs)
			}
		}
	}
}
