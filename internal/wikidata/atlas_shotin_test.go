package wikidata

import (
	"bytes"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/shotin"
)

// TestAddShotIn checks what a title's category adds to the atlas: a new
// place, a new title, and proof for a doubtful place, but nothing for an
// animated title, a wrong pair, or a place around one already known.
func TestAddShotIn(t *testing.T) {
	t.Parallel()
	head := shotin.Header{
		Places: []shotin.Place{
			{Item: "Q34", Name: "Albuquerque", Within: []string{"Q1558", "Q30"}},
			{Item: "Q220", Name: "Rome"}, {Item: "Q51", Name: "Antarctica"},
			{Item: "Q16559", Name: "Austin", Within: []string{"Q1439", "Q30"}, Kinds: []string{"Q486972", "Q515"}},
			{Item: "Q30", Name: "United States"},
		},
		Sources: []shotin.Source{{Place: 0, Category: "a"}, {Place: 1, Category: "b"}, {Place: 2, Category: "c"},
			{Place: 3, Category: "d"}, {Place: 4, Category: "e"}},
	}
	var file bytes.Buffer
	err := shotin.Write(&file, head, []shotin.Title{
		{IMDBID: "tt0475293", Name: "HSM", Sources: []int32{0, 3}},
		{IMDBID: "tt7777777", Name: "Set Only", Sources: []int32{1}},
		{IMDBID: "tt0366548", Name: "Happy Feet", Sources: []int32{2}},
		{IMDBID: "tt0113277", Name: "Heat", Sources: []int32{4}},
		{IMDBID: "tt0151804", Name: "Office Space", Year: 1999, Links: 7, Sources: []int32{3}},
	})
	if err != nil {
		t.Fatal(err)
	}
	drops := map[string]string{
		"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated, "Q77|Q220": DropSet,
	}
	a := NewAtlas(New(), WithShotIn(func() io.Reader { return bytes.NewReader(file.Bytes()) }),
		WithWrongPairs([]WrongPair{{IMDBID: "tt0475293", Place: "Q16559"}}))
	p := dropWorld(t)
	tally, err := a.addShotIn(p, drops)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.spotKinds["Q16559"]; got != "city" {
		t.Errorf("Austin is a %q, want city", got)
	}
	want := shotInTally{pairs: 2, known: 3, confirmed: 3, animated: 1}
	if diff := cmp.Diff(want, tally, cmp.AllowUnexported(shotInTally{})); diff != "" {
		t.Errorf("tally mismatch (-want +got):\n%s", diff)
	}
	data := assembleAtlas(time.Unix(0, 0), p, drops, a.wrong, nil)
	data.index()
	tests := []struct {
		Item string
		Want []Film
	}{{ // Test 0: A wrong pair keeps High School Musical out of Austin.
		Item: "Q16559", Want: []Film{{Title: "Office Space", Year: 1999, IMDBID: "tt0151804", Place: "Austin"}},
	}, { // Test 1: The category settles the doubt.
		Item: "Q34", Want: []Film{{Title: "High School Musical", IMDBID: "tt0475293", Place: "Albuquerque"}},
	}, { // Test 2: So does Rome's.
		Item: "Q220", Want: []Film{{Title: "Set Only", IMDBID: "tt7777777", Place: "Rome"}},
	}, { // Test 3: An animated title stays out.
		Item: "Q51",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, data.filmsAt([]string{test.Item}), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
	if len(data.Unconfirmed) != 0 {
		t.Errorf("unconfirmed = %v, want none", data.Unconfirmed)
	}
}

// TestAddShotInDoubts checks a place only a category records is kept in doubt:
// one the article is silent on counts for the place, one it contradicts does
// not, and neither shows near a point. A category the article contradicts
// settles no doubt, and a confirmed pair has none.
func TestAddShotInDoubts(t *testing.T) {
	t.Parallel()
	head := shotin.Header{
		Places: []shotin.Place{
			{Item: "Q9999801", Name: "Town", Lat: 30, Lon: -97, Within: []string{"Q9999802"}},
			{Item: "Q220", Name: "Rome", Lat: 41, Lon: 12},
		},
		Sources: []shotin.Source{{Place: 0, Category: "a"}, {Place: 1, Category: "b"}, {Place: 0, Category: "c"}},
	}
	silent, elsewhere := []shotin.Backing{shotin.Silent}, []shotin.Backing{shotin.Elsewhere}
	var file bytes.Buffer
	err := shotin.Write(&file, head, []shotin.Title{
		{IMDBID: "tt9000001", Name: "Backed", Links: 9, Sources: []int32{0}},
		{IMDBID: "tt9000002", Name: "Silent", Links: 8, Sources: []int32{0}, Backing: silent},
		{IMDBID: "tt9000003", Name: "Elsewhere", Links: 7, Sources: []int32{0, 1},
			Backing: []shotin.Backing{shotin.Elsewhere, shotin.Backed}},
		{IMDBID: "tt9000004", Name: "Read", Links: 6, Sources: []int32{0}, Backing: silent},
		{IMDBID: "tt9000005", Name: "Twice", Links: 5, Sources: []int32{0, 2},
			Backing: []shotin.Backing{shotin.Silent, shotin.Backed}},
		{IMDBID: "tt7777777", Name: "Set Only", Sources: []int32{1}, Backing: elsewhere},
	})
	if err != nil {
		t.Fatal(err)
	}
	drops := map[string]string{"Q77|Q220": DropSet}
	a := NewAtlas(New(), WithShotIn(func() io.Reader { return bytes.NewReader(file.Bytes()) }))
	p := dropWorld(t)
	if _, err := a.addShotIn(p, drops); err != nil {
		t.Fatal(err)
	}
	data := assembleAtlas(time.Unix(0, 0), p, drops, nil, map[string][]string{"tt9000004": {"Q9999802"}})
	data.index()
	a.swap(data)
	want := []Film{
		{Title: "Backed", IMDBID: "tt9000001", Place: "Town"},
		{Title: "Silent", IMDBID: "tt9000002", Place: "Town", Unconfirmed: true, Why: DropCategory, Item: "Q9999801"},
		{Title: "Elsewhere", IMDBID: "tt9000003", Place: "Town", Unconfirmed: true, Why: DropElsewhere, Item: "Q9999801"},
		{Title: "Read", IMDBID: "tt9000004", Place: "Town"},
		{Title: "Twice", IMDBID: "tt9000005", Place: "Town"},
	}
	for _, item := range []string{"Q9999801", "Q9999802"} {
		if diff := cmp.Diff(want, data.filmsAt([]string{item})); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", item, diff)
		}
	}
	if addr := data.addresses.all[data.addresses.byItem["Q9999801"]]; addr.Films != 4 {
		t.Errorf("the town counts %d titles, want 4", addr.Films)
	}
	if diff := cmp.Diff([]string{"Rome"}, a.UnconfirmedFor("tt7777777")); diff != "" {
		t.Errorf("set only mismatch (-want +got):\n%s", diff)
	}
	if got := a.UnconfirmedFor("tt9000002"); got != nil {
		t.Errorf("UnconfirmedFor(tt9000002) = %v, want none, since it is not the story's place", got)
	}
	if got := a.Around(30, -97, 5); len(got) != 3 {
		t.Errorf("near the town = %v, want the 3 confirmed titles", got)
	}
}
