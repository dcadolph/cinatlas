package gather

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/shotin"
)

// TestSeveral checks which articles are about more than one title.
func TestSeveral(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Page, Text string
		WantResult bool
	}{
		{Page: "List of films shot in Malta", WantResult: true},                                              // Test 0: A list.
		{Page: "Heimat (film series)", WantResult: true},                                                     // Test 1: By its name.
		{Page: "The Librarian", Text: "The Librarian is an American film series.", WantResult: true},         // Test 2: By its opening.
		{Page: "Halloween H20", Text: "Halloween H20 is a 1998 American film in the Halloween film series."}, // Test 3: One of a run.
		{Page: "Mercury", Text: "Mercury may refer to:", WantResult: true},                                   // Test 4: Many meanings.
		{Page: "Monk (TV series)", Text: "Monk is an American television series."},                           // Test 5: A series is one title.
	}
	for testNum, test := range tests {
		if got := several(test.Page, test.Text); got != test.WantResult {
			t.Errorf("test %d: several(%q) = %v, want %v", testNum, test.Page, got, test.WantResult)
		}
	}
}

// TestPack checks an article's text survives being kept.
func TestPack(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", "Shot in Jacó."} {
		packed, err := pack(text)
		if err != nil {
			t.Fatal(err)
		}
		got, err := article{Text: packed}.text()
		if err != nil || got != text {
			t.Errorf("text = %q, %v, want %q", got, err, text)
		}
	}
	if _, err := (article{Text: []byte("plain")}).text(); err == nil {
		t.Error("a text that was never packed was read")
	}
}

// TestBackings checks which of a title's categories stay, and what its
// article makes of each.
func TestBackings(t *testing.T) {
	t.Parallel()
	places := map[string]place{"Q142": {}, "Q90": {Within: []string{"Q142"}}, "Q23482": {Within: []string{"Q142"}}, "Q902": {}}
	categories := map[string]category{"France": {Place: "Q142"}, "Paris": {Place: "Q90"},
		"Marseille": {Place: "Q23482"}, "Bangladesh": {Place: "Q902"}}
	tests := []struct {
		In, Backed  []string
		Renamed     string
		WantResult  []string
		WantBacking []shotin.Backing
	}{{ // Test 0: The smaller place wins when both are backed.
		In: []string{"France", "Paris"}, Backed: []string{"France", "Paris"},
		WantResult: []string{"Paris"}, WantBacking: []shotin.Backing{shotin.Backed},
	}, { // Test 1: The smaller place wins when neither is.
		In: []string{"France", "Paris"}, WantResult: []string{"Paris"}, WantBacking: []shotin.Backing{shotin.Silent},
	}, { // Test 2: A backed country stays beside an unbacked city, which it does not contradict.
		In: []string{"France", "Paris"}, Backed: []string{"France"},
		WantResult: []string{"France", "Paris"}, WantBacking: []shotin.Backing{shotin.Backed, shotin.Silent},
	}, { // Test 3: Another place backed instead.
		In: []string{"Bangladesh", "Paris"}, Backed: []string{"Paris"},
		WantResult: []string{"Bangladesh", "Paris"}, WantBacking: []shotin.Backing{shotin.Elsewhere, shotin.Backed},
	}, { // Test 4: Two cities of one country, one backed.
		In: []string{"Marseille", "Paris"}, Backed: []string{"Marseille"},
		WantResult: []string{"Marseille", "Paris"}, WantBacking: []shotin.Backing{shotin.Backed, shotin.Elsewhere},
	}, { // Test 5: A place backed only by another name says nothing against the rest.
		In: []string{"Bangladesh", "Paris"}, Backed: []string{"Paris"}, Renamed: "Paris",
		WantResult: []string{"Bangladesh", "Paris"}, WantBacking: []shotin.Backing{shotin.Silent, shotin.Backed},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			backed := map[string]bool{}
			for _, name := range test.Backed {
				backed[name] = true
			}
			got := specific(test.In, backed, categories, places)
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("categories mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantBacking, backingsOf(got, backed, map[string]bool{test.Renamed: true}, categories, places)); diff != "" {
				t.Errorf("backings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
