package standins

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// TestDoubles checks pairs group by both places, the best known first.
func TestDoubles(t *testing.T) {
	t.Parallel()
	data := testData()
	data.Entries = append(data.Entries, Entry{IMDBID: "tt3", TMDBID: 3, Title: "Tiny", Shot: "Q172", Story: "Q1297"})
	set, err := New(data)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Name       string
		Reverse    bool
		WantResult []string
		WantCount  int
	}{{ // Test 0: What Ontario has pretended to be.
		Name: "Ontario", WantResult: []string{"Toronto as Chicago 2", "Toronto as New York City 1"}, WantCount: 3,
	}, { // Test 1: What has pretended to be New York.
		Name: "nyc", Reverse: true, WantResult: []string{"Toronto as New York City 1"}, WantCount: 1,
	}, { // Test 2: A place the data does not know.
		Name: "Venice",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, d := range set.Doubles(test.Name, test.Reverse) {
				got = append(got, fmt.Sprintf("%s as %s %d", d.Shot.Name, d.Story.Name, len(d.Titles)))
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if n := set.Count(test.Name, test.Reverse); n != test.WantCount {
				t.Errorf("Count = %d, want %d", n, test.WantCount)
			}
		})
	}
}

// TestGreat checks the best known stand-ins come first and no place or lead
// title crowds the list.
func TestGreat(t *testing.T) {
	t.Parallel()
	got := Default().Great(12)
	if len(got) != 12 {
		t.Fatalf("got %d stand-ins, want 12", len(got))
	}
	shot, story, led := map[string]int{}, map[string]int{}, map[string]int{}
	for i, d := range got {
		shot[d.Shot.Item]++
		story[d.Story.Item]++
		led[d.Titles[0].IMDBID]++
		if shot[d.Shot.Item] > greatPerPlace || story[d.Story.Item] > greatPerPlace || led[d.Titles[0].IMDBID] > 1 {
			t.Errorf("%s as %s crowds the list", d.Shot.Name, d.Story.Name)
		}
		if i > 0 && d.weight() > got[i-1].weight() {
			t.Errorf("%s as %s is out of order", d.Shot.Name, d.Story.Name)
		}
	}
}

// TestUnproven checks a recorded film leaves only when its proven pair says
// the same thing.
func TestUnproven(t *testing.T) {
	t.Parallel()
	set, err := New(testData())
	if err != nil {
		t.Fatal(err)
	}
	stands := []wikidata.Stand{
		{Shot: "Toronto", Played: "Chicago", Films: []wikidata.Film{{Title: "Big", IMDBID: "tt1"}, {Title: "Else", IMDBID: "tt8"}}},
		{Shot: "Toronto", Played: "New York", Films: []wikidata.Film{{Title: "Small", IMDBID: "tt2"}}},
		{Shot: "Toronto", Played: "Boston", Films: []wikidata.Film{{Title: "Big", IMDBID: "tt1"}}},
	}
	got := set.Unproven(stands, "Toronto", false)
	want := []wikidata.Stand{
		{Shot: "Toronto", Played: "Chicago", Films: []wikidata.Film{{Title: "Else", IMDBID: "tt8"}}}, stands[2],
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if len(stands[0].Films) != 2 {
		t.Error("the input changed")
	}
}

// TestAttach checks a title gets its proven stand-ins, and its filming places
// gain only a stand-in's place they lack.
func TestAttach(t *testing.T) {
	t.Parallel()
	set, err := New(testData())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		IMDBID     string
		In         []model.Location
		WantPlaces []string
		WantStands int
	}{{ // Test 0: The place is there under another name.
		IMDBID: "tt1", In: []model.Location{model.ResolvedLocation("Hogtown", "wikidata", 43, -79)},
		WantPlaces: []string{"Hogtown true"}, WantStands: 1,
	}, { // Test 1: The place is missing.
		IMDBID: "tt1", In: []model.Location{model.ResolvedLocation("Ottawa", "wikidata", 45, -75)},
		WantPlaces: []string{"Ottawa true", "Toronto true"}, WantStands: 1,
	}, { // Test 2: The place is there with no coordinates, so it gains them.
		IMDBID: "tt1", In: []model.Location{model.UnresolvedLocation("Toronto", "wikidata")},
		WantPlaces: []string{"Toronto true"}, WantStands: 1,
	}, { // Test 3: Nothing proven leaves the places alone.
		IMDBID: "tt9", In: []model.Location{model.UnresolvedLocation("Toronto", "wikidata")},
		WantPlaces: []string{"Toronto false"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			movie := &model.Movie{IMDBID: test.IMDBID, Locations: test.In}
			before := test.In[0]
			set.Attach(movie)
			var got []string
			for _, loc := range movie.Locations {
				got = append(got, fmt.Sprintf("%s %v", loc.Name, loc.Resolved))
			}
			if diff := cmp.Diff(test.WantPlaces, got); diff != "" {
				t.Errorf("places mismatch (-want +got):\n%s", diff)
			}
			if len(movie.StandIns) != test.WantStands {
				t.Errorf("%d stand-ins, want %d", len(movie.StandIns), test.WantStands)
			}
			if diff := cmp.Diff(before, test.In[0]); diff != "" {
				t.Errorf("the input changed (-want +got):\n%s", diff)
			}
		})
	}
}
