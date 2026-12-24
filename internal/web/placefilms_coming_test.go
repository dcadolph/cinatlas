package web

import (
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestComing checks which titles read as not out yet.
func TestComing(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		Movie model.Movie
		Want  bool
	}{
		{Movie: model.Movie{Year: 2026, ReleaseDate: "2026-12-24"}, Want: false}, // Test 0: Out today.
		{Movie: model.Movie{Year: 2026, ReleaseDate: "2026-12-25"}, Want: true},  // Test 1: Out tomorrow.
		{Movie: model.Movie{Year: 2027}, Want: true},                             // Test 2: A later year alone.
		{Movie: model.Movie{Year: 2026}, Want: false},                            // Test 3: This year alone.
		{Movie: model.Movie{}, Want: false},                                      // Test 4: No date.
	}
	for testNum, test := range tests {
		if got := coming(test.Movie, now); got != test.Want {
			t.Errorf("test %d: coming = %v, want %v", testNum, got, test.Want)
		}
	}
	if got := yearOf(model.Movie{Year: 2999}); got != "Coming 2999" {
		t.Errorf("yearOf a later title = %q", got)
	}
	if got := yearOf(model.Movie{Year: 1995, ReleaseDate: "1995-12-15"}); got != "1995" {
		t.Errorf("yearOf an old title = %q", got)
	}
}
