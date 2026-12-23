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
		{In: "V for Vendetta", WantResult: "v-for-vendetta"},           // Test 0: Plain words.
		{In: "Amélie: Montmartre's", WantResult: "amelie-montmartres"}, // Test 1: Accents and marks.
		{In: "千と千尋の神隠し"},                                               // Test 2: No plain letters.
		{In: "北京 2008", WantResult: "2008"},                            // Test 3: Some plain letters.
		{In: "Gdańsk, Poland", WantResult: "gdansk-poland"},
		{In: "Český Krumlov", WantResult: "cesky-krumlov"},
		{In: "Đà Nẵng", WantResult: "da-nang"},       // Vietnamese, two marks on one letter.
		{In: "Diyarbakır", WantResult: "diyarbakir"}, // Turkish, a letter with no dot.
		{In: "İstanbul Şişli", WantResult: "istanbul-sisli"},
		{In: "Târgu Mureș", WantResult: "targu-mures"},
		{In: "Þingvellir Ærø Œuvre Straße Łódź Ǿ", WantResult: "thingvellir-aero-oeuvre-strasse-lodz-o"},
		{In: "Gdan\u0301sk", WantResult: "gdansk"},                                                          // An accent sent apart from its letter.
		{In: strings.Repeat("word ", 40), WantResult: strings.TrimSuffix(strings.Repeat("word-", 16), "-")}, // Test 4: Long.
	}
	for testNum, test := range tests {
		if got := Slug(test.In); got != test.WantResult {
			t.Errorf("test %d: Slug(%q) = %q, want %q", testNum, test.In, got, test.WantResult)
		}
	}
}

// TestFirstSlug checks the addresses names had before are still known.
func TestFirstSlug(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Gdańsk, Poland": "gda-sk-poland", "Český Krumlov": "esky-krumlov", "Łódź": "lod", "Zürich": "zurich", "Kaua'i": "kauai",
	} {
		if got := FirstSlug(in); got != want {
			t.Errorf("FirstSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNameOtherScripts checks letters of other scripts keep their own marks.
func TestNameOtherScripts(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"千と千尋の神隠し", "서울", "がぎぐ"} {
		if got := Name(name); got != name {
			t.Errorf("Name(%q) = %q, want it as it is", name, got)
		}
	}
}
