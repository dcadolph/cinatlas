package sin

import (
	"fmt"
	"testing"

	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// TestExplicit checks which titles the explicit rule removes: the adult flag,
// an NC-17 or X rating, the opening shelf's bar, and a heat shelf, while
// theme shelves and an R rating alone never do.
func TestExplicit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Themes tmdb.Themes
		ID     int
		Want   bool
	}{{ // Test 0: A film with no heat stays.
		Themes: tmdb.Themes{Keywords: []string{"heist", "police"}, Certification: "R"},
	}, { // Test 1: The adult flag removes a title on its own.
		Themes: tmdb.Themes{Adult: true}, Want: true,
	}, { // Test 2: An NC-17 rating removes a title on its own.
		Themes: tmdb.Themes{Certification: "NC-17"}, Want: true,
	}, { // Test 3: An X rating removes a title on its own.
		Themes: tmdb.Themes{Certification: "X"}, Want: true,
	}, { // Test 4: A strong anchor clears the opening shelf with no vote floor.
		Themes: tmdb.Themes{Keywords: []string{"erotic thriller"}, Votes: 3}, Want: true,
	}, { // Test 5: One mild anchor on a heat shelf's terms clears that shelf.
		Themes: tmdb.Themes{Keywords: []string{"sex scene"}}, Want: true,
	}, { // Test 6: A gay love story stays, since the queer shelf admits on theme.
		Themes: tmdb.Themes{Keywords: []string{"gay relationship", "lgbt", "lesbian relationship"}, Votes: 9000},
	}, { // Test 7: An affair with brief nudity stays below every heat bar.
		Themes: tmdb.Themes{Keywords: []string{"affair", "nudity"}, Votes: 9000},
	}, { // Test 8: A sex comedy tag alone stays.
		Themes: tmdb.Themes{Keywords: []string{"sex comedy", "teenager"}, Votes: 9000},
	}, { // Test 9: The hand list lifts an under-tagged film over the opening bar.
		ID: 152584, Themes: tmdb.Themes{Keywords: []string{"nudity"}}, Want: true,
	}, { // Test 10: The same tags on a film off the hand list stay.
		ID: 1, Themes: tmdb.Themes{Keywords: []string{"nudity"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := Explicit(test.ID, test.Themes); got != test.Want {
				t.Errorf("Explicit = %v, want %v", got, test.Want)
			}
		})
	}
}
