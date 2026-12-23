package game

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestPoints checks a round's points at the distances the rules name.
func TestPoints(t *testing.T) {
	t.Parallel()
	tests := []struct {
		KM         float64
		WantPoints int
	}{{ // Test 0: A perfect guess.
		KM: 0, WantPoints: 1000,
	}, { // Test 1: The edge of full marks.
		KM: 50, WantPoints: 1000,
	}, { // Test 2: One fade past it.
		KM: 2050, WantPoints: 368,
	}, { // Test 3: The far side of the world.
		KM: 20_000, WantPoints: 0,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := Points(test.KM); got != test.WantPoints {
				t.Errorf("Points(%v) = %d, want %d", test.KM, got, test.WantPoints)
			}
		})
	}
}

// TestNearest checks that a film with two places is scored on the closer.
func TestNearest(t *testing.T) {
	t.Parallel()
	toronto, prague := Spot{Name: "Toronto", Lat: 43.65, Lon: -79.38}, Spot{Name: "Prague", Lat: 50.09, Lon: 14.42}
	got, km := Nearest(Spot{Lat: 52.52, Lon: 13.40}, []Spot{toronto, prague})
	if got != prague || km < 270 || km > 290 {
		t.Errorf("Nearest = %v at %.0f km, want Prague at about 280", got, km)
	}
}

// TestShareText checks the shape of shared text to the letter.
func TestShareText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Day      int
		Points   []int
		WantText string
	}{{ // Test 0: Every color.
		Day: 12, Points: []int{1000, 940, 800, 500, 100},
		WantText: "Cinatlas 12 · 3,340 / 5,000\n🟩🟩🟨🟧🟥\ncinatlas.com/play",
	}, { // Test 1: The edges between colors, and a zero after the comma.
		Day: 1, Points: []int{900, 899, 600, 300, 299},
		WantText: "Cinatlas 1 · 2,998 / 5,000\n🟩🟨🟨🟧🟥\ncinatlas.com/play",
	}, { // Test 2: A score under a thousand.
		Day: 3, Points: []int{5, 0, 0, 0, 0},
		WantText: "Cinatlas 3 · 5 / 5,000\n🟥🟥🟥🟥🟥\ncinatlas.com/play",
	}, { // Test 3: Zeros after the comma are kept.
		Day: 4, Points: []int{1000, 5, 0, 0, 0},
		WantText: "Cinatlas 4 · 1,005 / 5,000\n🟩🟥🟥🟥🟥\ncinatlas.com/play",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantText, ShareText(test.Day, test.Points)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
