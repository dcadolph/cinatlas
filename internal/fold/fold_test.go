package fold

import (
	"fmt"
	"strings"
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

// TestSlug checks names become short plain addresses.
func TestSlug(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In, WantResult string
	}{
		{In: "V for Vendetta", WantResult: "v-for-vendetta"},                                                // Test 0: Plain words.
		{In: "Amélie: Montmartre's", WantResult: "amelie-montmartres"},                                      // Test 1: Accents and marks.
		{In: "千と千尋の神隠し"},                                                                                    // Test 2: No plain letters.
		{In: "北京 2008", WantResult: "2008"},                                                                 // Test 3: Some plain letters.
		{In: strings.Repeat("word ", 40), WantResult: strings.TrimSuffix(strings.Repeat("word-", 16), "-")}, // Test 4: Long.
	}
	for testNum, test := range tests {
		if got := Slug(test.In); got != test.WantResult {
			t.Errorf("test %d: Slug(%q) = %q, want %q", testNum, test.In, got, test.WantResult)
		}
	}
}
