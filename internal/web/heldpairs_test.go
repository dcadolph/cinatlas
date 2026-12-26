package web

import "testing"

// TestHeldPairsOffPins checks no home pin names a title for a place it is held at.
func TestHeldPairsOffPins(t *testing.T) {
	t.Parallel()
	if len(HeldPairs()) == 0 {
		t.Fatal("no held pairs")
	}
	held := map[string][]string{"San Francisco": {"The Matrix"}, "Edinburgh": {"Avengers: Endgame"}, "Kraków": {"The Grand Budapest Hotel"},
		"Buenos Aires": {"Children of Men"}, "Madrid": {"The Good, the Bad and the Ugly"}}
	for _, spot := range homePool() {
		for _, film := range spot.Films {
			for _, title := range held[spot.Name] {
				if film == title {
					t.Errorf("the pin at %s names %s", spot.Name, film)
				}
			}
		}
	}
}
