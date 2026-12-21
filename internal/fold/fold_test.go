package fold

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestName checks names fold to lowercase words free of accents, the okina,
// and apostrophes.
func TestName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: Case and spacing.
		In: "  Blake   LIVELY ", WantResult: "blake lively",
	}, { // Test 1: Accents drop.
		In: "Penélope Cruz", WantResult: "penelope cruz",
	}, { // Test 2: Hyphens and periods read as spaces.
		In: "Jean-Claude Van Damme Jr.", WantResult: "jean claude van damme jr",
	}, { // Test 3: Empty stays empty.
		In: "", WantResult: "",
	}, { // Test 4: The okina and an apostrophe drop without a break.
		In: "Kauaʻi and Kaua'i", WantResult: "kauai and kauai",
	}, { // Test 5: Málaga and Tozeur fold to their plain spellings.
		In: "Málaga, Tozeur", WantResult: "malaga tozeur",
	}, { // Test 6: Zürich folds to Zurich.
		In: "Zürich", WantResult: "zurich",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, Name(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
