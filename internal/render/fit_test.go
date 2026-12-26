package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/fitfind"
	"github.com/dcadolph/cinatlas/internal/model"
)

// TestFit checks the fit listing output, the ownership mark, unverified notes, and
// the empty case.
func TestFit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantContains []string
		Found        fitfind.Found
	}{{ // Test 0: A full listing shows count, cert, ownership, and unverified notes.
		Found: fitfind.Found{Fits: []fitfind.Result{{
			Movie:            model.Movie{Title: "Paddington", Year: 2014, Certification: "PG"},
			SubscriptionHits: 1,
		}}, Unchecked: []fitfind.Result{{
			Movie:      model.Movie{Title: "Unrated"},
			Unverified: []string{"No rating on record"},
		}}, Excluded: 3},
		WantContains: []string{
			"1 films fit everyone (3 excluded):",
			"Paddington (2014) [PG] ✓ on your services",
			"1 not checked:\n  Unrated\n    No rating on record",
		},
	}, { // Test 1: No results prints the empty message.
		Found:        fitfind.Found{Excluded: 5},
		WantContains: []string{"Nothing passed every constraint."},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf strings.Builder
			if err := Fit(&buf, test.Found); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, want := range test.WantContains {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("output missing %q:\n%s", want, buf.String())
				}
			}
		})
	}
}
