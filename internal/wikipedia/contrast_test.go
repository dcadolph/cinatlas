package wikipedia

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestContrastFor checks which sentences state that a title was not shot at
// a place, and that a sentence about part of the shoot states nothing.
func TestContrastFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Text         string
		Names        []string
		WantContrast Contrast
	}{{ // Test 0: Filmed in one city, set in another, in one sentence.
		Text:         "Although it was filmed in Chicago, the show is set in New York.",
		Names:        []string{"New York"},
		WantContrast: Contrast{Instead: []string{"Chicago"}},
	}, { // Test 1: Set in one sentence, filmed elsewhere in the next.
		Text:         "The film is set in Paris. It was shot in Budapest over six weeks.",
		Names:        []string{"Paris"},
		WantContrast: Contrast{Instead: []string{"Budapest"}},
	}, { // Test 2: Filmed elsewhere in the sentence before.
		Text:         "Principal photography took place in Toronto. The story takes place in Boston.",
		Names:        []string{"Boston"},
		WantContrast: Contrast{Instead: []string{"Toronto"}},
	}, { // Test 3: A filming sentence two sentences away is too far.
		Text:  "The story is set in Boston. It stars two brothers. It was filmed in Toronto.",
		Names: []string{"Boston"},
	}, { // Test 4: Another place stood in for it.
		Text:         "Toronto stood in for New York.",
		Names:        []string{"New York"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 5: Another place doubled for it, past small words.
		Text:         "Budapest doubled for the streets of Paris.",
		Names:        []string{"Paris"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 6: The second of two places another stood in for.
		Text:         "Montreal stood in for both London and Paris.",
		Names:        []string{"Paris"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 7: The place standing in states nothing against itself.
		Text:  "Montreal stood in for Paris.",
		Names: []string{"Montreal"},
	}, { // Test 8: The place was recreated elsewhere, in a sentence about the shoot.
		Text:         "Victorian London was recreated at Pinewood, where filming took place.",
		Names:        []string{"London"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 9: A recreation in a sentence not about the shoot states nothing.
		Text:  "London was recreated in the novel's sequel.",
		Names: []string{"London"},
	}, { // Test 10: Not filmed there.
		Text:         "Despite its title, the film was not shot in Rome.",
		Names:        []string{"Rome"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 11: Never actually filmed on location there.
		Text:         "The series was never actually filmed on location in Hawaii.",
		Names:        []string{"Hawaii"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 12: A contraction denies it too.
		Text:         "The movie wasn't filmed in the city of Chicago.",
		Names:        []string{"Chicago"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 13: "Not only" adds a place rather than denying one.
		Text:  "The film was not only shot in Rome but also in Naples.",
		Names: []string{"Rome"},
	}, { // Test 14: "Not until" delays the shoot rather than denying it.
		Text:  "It was not until later filmed in Rome.",
		Names: []string{"Rome"},
	}, { // Test 15: Filmed somewhere rather than there.
		Text:         "The film was shot in Toronto rather than in Boston.",
		Names:        []string{"Boston"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 16: "Instead of" with no word of the shoot states nothing.
		Text:  "The writers chose Boston instead of New York.",
		Names: []string{"New York"},
	}, { // Test 17: A set built at the place is no setting.
		Text:  "A set in Paris was used. Filming took place in Prague.",
		Names: []string{"Paris"},
	}, { // Test 18: A month after the filming phrase is no place.
		Text:  "The film is set in Paris. Filming began in March.",
		Names: []string{"Paris"},
	}, { // Test 19: A month passes over to the place after it.
		Text:         "The film is set in Paris. Filming began in March in Prague.",
		Names:        []string{"Paris"},
		WantContrast: Contrast{Instead: []string{"Prague"}},
	}, { // Test 20: A filming place that is part of the claimed name is not elsewhere.
		Text:  "The film is set in New York City. It was filmed in New York.",
		Names: []string{"New York City"},
	}, { // Test 21: A denied filming phrase names nothing elsewhere.
		Text:  "The film is set in Paris. It was not filmed in Prague.",
		Names: []string{"Paris"},
	}, { // Test 22: A name inside a longer word is not the place.
		Text:  "Verona stood in for Romeo's home. The film was not shot in Romeo's town.",
		Names: []string{"Rome"},
	}, { // Test 23: An article silent about the place states nothing.
		Text:  "Filming took place in Toronto.",
		Names: []string{"Boston"},
	}, { // Test 24: Any of the place's names can carry the contrast.
		Text:         "Toronto stood in for the Big Apple.",
		Names:        []string{"New York City", "Big Apple"},
		WantContrast: Contrast{Stated: true},
	}, { // Test 25: A name that is no place is returned for the caller to rule out.
		Text:         "The film is set in Paris. It was shot in CinemaScope.",
		Names:        []string{"Paris"},
		WantContrast: Contrast{Instead: []string{"CinemaScope"}},
	}, { // Test 26: Several stated forms and an elsewhere name come back together.
		Text:         "The film is set in Paris. It was shot in Prague. Prague stood in for Paris.",
		Names:        []string{"Paris"},
		WantContrast: Contrast{Stated: true, Instead: []string{"Prague"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := contrastFor(test.Text, test.Names)
			if diff := cmp.Diff(test.WantContrast, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestContrastForPartial checks that each word limiting a sentence to part of
// the shoot keeps it from stating a contrast, in every form, and in the
// filming sentence beside a setting.
func TestContrastForPartial(t *testing.T) {
	t.Parallel()
	limiters := []string{
		"some", "several", "certain", "a few", "a number of", "part of", "parts of", "partly",
		"partially", "portion of", "portions of", "interior", "interiors", "exterior", "exteriors",
		"pilot", "season", "seasons", "episode", "episodes", "mostly", "primarily", "mainly",
		"largely", "majority", "much of", "most of", "second unit", "additional",
	}
	forms := []string{
		"Toronto stood in for New York in %s scenes.",
		"The %s footage was not shot in New York.",
		"The show is set in New York and %s filming took place in Toronto.",
		"The show is set in New York. The %s filming took place in Toronto.",
	}
	for _, form := range forms {
		if got := contrastFor(fmt.Sprintf(form, "the"), []string{"New York"}); !got.says() {
			t.Errorf("%q with no limiter states nothing, want a contrast", form)
		}
		for _, limiter := range limiters {
			text := fmt.Sprintf(form, limiter)
			if got := contrastFor(text, []string{"New York"}); got.says() {
				t.Errorf("%q states %+v, want nothing", text, got)
			}
		}
	}
}

// TestClaimNames checks the names a claim's place goes by in prose.
func TestClaimNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Claim     Claim
		Aliases   []string
		WantNames []string
	}{{ // Test 0: A label and the same title give one name.
		Claim:     Claim{Place: "Paris", Label: "Paris"},
		WantNames: []string{"Paris"},
	}, { // Test 1: A qualified title adds its short part, and a disambiguator is cut.
		Claim:     Claim{Place: "Durham, North Carolina (city)", Label: "Durham"},
		WantNames: []string{"Durham", "Durham, North Carolina"},
	}, { // Test 2: Aliases come whole, and one with a disambiguator is left out.
		Claim:     Claim{Place: "New York City", Label: "New York City"},
		Aliases:   []string{"Big Apple", "New York (city)", "Gotham, New York"},
		WantNames: []string{"New York City", "Big Apple", "Gotham, New York"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantNames, claimNames(test.Claim, test.Aliases)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
