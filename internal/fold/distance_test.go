package fold

import (
	"fmt"
	"testing"
)

// TestDistance checks the edit distance of alike, empty, and accented words.
func TestDistance(t *testing.T) {
	t.Parallel()
	tests := []struct {
		A, B string
		Want int
	}{
		{A: "", B: "", Want: 0},                    // Test 0: Nothing to change.
		{A: "", B: "rome", Want: 4},                // Test 1: Every letter added.
		{A: "vancover", B: "vancouver", Want: 1},   // Test 2: One letter missing.
		{A: "edinburugh", B: "edinburgh", Want: 1}, // Test 3: One letter too many.
		{A: "reykjavik", B: "reykjavík", Want: 1},  // Test 4: An accent is one letter.
		{A: "paris", B: "tokyo", Want: 5},          // Test 5: Nothing shared in place.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := Distance(test.A, test.B); got != test.Want {
				t.Errorf("Distance(%q, %q) = %d, want %d", test.A, test.B, got, test.Want)
			}
		})
	}
}
