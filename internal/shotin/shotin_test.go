package shotin

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// testHeader returns a header with Austin and Pinewood Studios.
func testHeader() Header {
	return Header{
		Places: []Place{
			{Item: "Q16559", Name: "Austin", Lat: 30.3, Lon: -97.7, Within: []string{"Q1439", "Q30"}},
			{Item: "Q918673", Name: "Pinewood Studios", Lat: 51.5, Lon: -0.5},
		},
		Sources: []Source{{Place: 0, Category: "Films shot in Austin, Texas"}, {Place: 1, Category: "Films shot at Pinewood Studios"}},
	}
}

// write returns a data file of the header and titles.
func write(t *testing.T, h Header, titles ...Title) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, h, titles); err != nil {
		t.Fatal(err)
	}
	return &b
}

// TestIndex checks a written file answers each title's places and links.
func TestIndex(t *testing.T) {
	t.Parallel()
	x, err := NewIndex(write(t, testHeader(),
		Title{IMDBID: "tt0151804", Name: "Office Space", Sources: []int32{0}},
		Title{IMDBID: "tt0000002", Name: "Both", Sources: []int32{0, 1}},
		Title{IMDBID: "tt10872600", Name: "Long Id", Sources: []int32{1}}))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		In         string
		WantResult []string
	}{{ // Test 0: One category.
		In: "tt0151804", WantResult: []string{"Austin https://en.wikipedia.org/wiki/Category:Films_shot_in_Austin%2C_Texas"},
	}, { // Test 1: Two categories.
		In: "tt0000002", WantResult: []string{
			"Austin https://en.wikipedia.org/wiki/Category:Films_shot_in_Austin%2C_Texas",
			"Pinewood Studios https://en.wikipedia.org/wiki/Category:Films_shot_at_Pinewood_Studios"},
	}, { // Test 2: An id of eight digits.
		In: "tt10872600", WantResult: []string{
			"Pinewood Studios https://en.wikipedia.org/wiki/Category:Films_shot_at_Pinewood_Studios"},
	}, { // Test 3: A title the file does not hold.
		In: "tt0000001",
	}, { // Test 4: Not a title id.
		In: "nm0000001",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, hit := range x.For(test.In) {
				got = append(got, hit.Place.Name+" "+hit.Source.Link())
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestIndexThen checks an earlier name stays with the one title and place it was
// written for.
func TestIndexThen(t *testing.T) {
	t.Parallel()
	x, err := NewIndex(write(t, testHeader(),
		Title{IMDBID: "tt0000001", Name: "Renamed", Sources: []int32{0, 1}, Then: map[int]string{1: "Iver Stages"}},
		Title{IMDBID: "tt0000002", Name: "Not", Sources: []int32{1}}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, id := range []string{"tt0000001", "tt0000002"} {
		for _, hit := range x.For(id) {
			got = append(got, hit.Then)
		}
	}
	if diff := cmp.Diff([]string{"", "Iver Stages", ""}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	_, err = NewIndex(write(t, testHeader(),
		Title{IMDBID: "tt0000001", Name: "Loose", Sources: []int32{0}, Then: map[int]string{1: "Iver Stages"}}))
	if !errors.Is(err, ErrParse) {
		t.Errorf("err = %v, want ErrParse for a name with no source", err)
	}
}

// TestIndexRefuses checks a file that does not hold together is refused.
func TestIndexRefuses(t *testing.T) {
	t.Parallel()
	loose := testHeader()
	loose.Sources[0].Place = 9
	one := Title{IMDBID: "tt0000001", Name: "One", Sources: []int32{0}}
	tests := []struct {
		Header Header
		Titles []Title
	}{ // Test 0: A category with no place.
		{Header: loose},
		// Test 1: A title with no source.
		{Header: testHeader(), Titles: []Title{{IMDBID: "tt0000001", Name: "One"}}},
		// Test 2: A title with a source the file does not list.
		{Header: testHeader(), Titles: []Title{{IMDBID: "tt0000001", Name: "One", Sources: []int32{2}}}},
		// Test 3: A title listed twice.
		{Header: testHeader(), Titles: []Title{one, one}},
		// Test 4: An id that is not a title's.
		{Header: testHeader(), Titles: []Title{{IMDBID: "Q1", Name: "One", Sources: []int32{0}}}},
		// Test 5: Fewer backings than sources.
		{Header: testHeader(), Titles: []Title{{IMDBID: "tt0000001", Name: "One", Sources: []int32{0, 1},
			Backing: []Backing{Silent}}}},
		// Test 6: A backing there is none of.
		{Header: testHeader(), Titles: []Title{{IMDBID: "tt0000001", Name: "One", Sources: []int32{0},
			Backing: []Backing{3}}}},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if _, err := NewIndex(write(t, test.Header, test.Titles...)); !errors.Is(err, ErrParse) {
				t.Errorf("error = %v, want %v", err, ErrParse)
			}
		})
	}
	if _, err := NewIndex(bytes.NewReader([]byte("plain"))); !errors.Is(err, ErrParse) {
		t.Errorf("plain text: error = %v, want %v", err, ErrParse)
	}
}

// TestEmbedded checks the data built into the program parses.
func TestEmbedded(t *testing.T) {
	t.Parallel()
	if _, err := NewIndex(Embedded()); err != nil {
		t.Fatal(err)
	}
}

// TestEmbeddedAustin checks the data holds Austin's best known titles, and
// enough of them that the city's page does not look empty.
func TestEmbeddedAustin(t *testing.T) {
	t.Parallel()
	const austin = "Q16559"
	want := map[string]string{"tt0151804": "Office Space", "tt0106677": "Dazed and Confused",
		"tt0102943": "Slacker", "tt0227538": "Spy Kids"}
	var head Header
	count := 0
	err := Read(Embedded(), func(h Header) error {
		head = h
		return nil
	}, func(title Title) error {
		if slices.ContainsFunc(title.Sources, func(s int32) bool {
			return head.Places[head.Sources[s].Place].Item == austin
		}) {
			count++
			delete(want, title.IMDBID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 0 {
		t.Errorf("Austin lacks %v", want)
	}
	if count < 80 {
		t.Errorf("Austin has %d titles, want at least 80", count)
	}
}

// TestEmbeddedSharedNames checks a category whose place shares its name with
// others sits at the right one.
func TestEmbeddedSharedNames(t *testing.T) {
	t.Parallel()
	var head Header
	if err := Read(Embedded(), func(h Header) error { head = h; return nil }, func(Title) error { return nil }); err != nil {
		t.Fatal(err)
	}
	items := map[string]string{}
	for _, s := range head.Sources {
		items[s.Category] = head.Places[s.Place].Item
	}
	tests := []struct {
		Category   string
		WantResult string
	}{{ // Test 0: The state, not a town in it.
		Category: "Television shows shot in Texas", WantResult: "Q1439",
	}, { // Test 1: The country.
		Category: "Television shows shot in Scotland", WantResult: "Q22",
	}, { // Test 2: The city in Massachusetts.
		Category: "Television shows shot in Boston", WantResult: "Q100",
	}, { // Test 3: The city in Georgia.
		Category: "Television shows shot in Atlanta", WantResult: "Q23556",
	}, { // Test 4: The city in Rajasthan.
		Category: "Films shot in Jaipur", WantResult: "Q66485",
	}, { // Test 5: The city on Kyushu.
		Category: "Films shot in Fukuoka", WantResult: "Q26600",
	}, { // Test 6: The U.S. state, never the country.
		Category: "Television shows shot in Georgia (U.S. state)", WantResult: "Q1428",
	}, { // Test 7: The country, never the U.S. state.
		Category: "Films shot in Georgia (country)", WantResult: "Q230",
	}, { // Test 8: The city in Spain, never Ohio.
		Category: "Films shot in Toledo, Spain", WantResult: "Q5836",
	}, { // Test 9: The city in Karnataka.
		Category: "Films shot in Bijapur", WantResult: "Q3636023",
	}, { // Test 10: The Greek region, placed by hand.
		Category: "Films shot in Epirus", WantResult: "Q180484",
	}, { // Test 11: The Thai province, placed by hand.
		Category: "Films shot in Lamphun", WantResult: "Q240540",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, items[test.Category]); diff != "" {
				t.Errorf("%s place mismatch (-want +got):\n%s", test.Category, diff)
			}
		})
	}
}

// TestIndexBacking checks an index keeps what the article makes of each place.
func TestIndexBacking(t *testing.T) {
	t.Parallel()
	x, err := NewIndex(write(t, testHeader(),
		Title{IMDBID: "tt0000001", Name: "Marked", Sources: []int32{0, 1}, Backing: []Backing{Elsewhere, Silent}},
		Title{IMDBID: "tt0000002", Name: "Plain", Sources: []int32{1}}))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Backing{}
	for _, id := range []string{"tt0000001", "tt0000002"} {
		for _, hit := range x.For(id) {
			got[id+" "+hit.Place.Name] = hit.Backing
		}
	}
	want := map[string]Backing{"tt0000001 Austin": Elsewhere, "tt0000001 Pinewood Studios": Silent,
		"tt0000002 Pinewood Studios": Backed}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}
