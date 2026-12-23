package wikidata

import (
	"context"
	"path/filepath"
	"testing"
)

// TestBetterKind checks a place that holds others beats a single thing, and
// that the order of an answer never decides.
func TestBetterKind(t *testing.T) {
	t.Parallel()
	tests := []struct {
		A, B, Want string
	}{
		{A: "", B: "ship", Want: "ship"},             // Test 0: The first word.
		{A: "bay", B: "city", Want: "city"},          // Test 1: A port city is a city.
		{A: "region", B: "country", Want: "country"}, // Test 2: The more telling of two.
		{A: "building", B: "ship", Want: "ship"},     // Test 3: Building says least.
		{A: "park", B: "castle", Want: "castle"},     // Test 4: Two things.
		{A: "town", B: "town", Want: "town"},         // Test 5: The same.
	}
	for testNum, test := range tests {
		if got := betterKind(test.A, test.B); got != test.Want {
			t.Errorf("test %d: betterKind(%q, %q) = %q, want %q", testNum, test.A, test.B, got, test.Want)
		}
		if got := betterKind(test.B, test.A); got != test.Want {
			t.Errorf("test %d turned round: got %q, want %q", testNum, got, test.Want)
		}
	}
}

// TestKinds checks words from the embedded table, with a castle and a national
// park as single things, though Wikidata files both under regions.
func TestKinds(t *testing.T) {
	t.Parallel()
	for item, want := range map[string]string{"Q6256": "country", "Q515": "city", "Q23413": "castle", "Q46169": "park",
		"Q1002812": "borough", "Q162620": "province", "Q35657": "state", "Q21583365": "municipality"} {
		if got := kinds()[item]; got != want {
			t.Errorf("kinds()[%s] = %q, want %q", item, got, want)
		}
	}
	if !oneThing("ship") || oneThing("island") || oneThing("") {
		t.Error("a ship is one thing, and an island or an unknown kind is not")
	}
}

// TestSpotKinds checks a refresh keeps what each spot is, and falls back to
// the last copy when it pulls none.
func TestSpotKinds(t *testing.T) {
	t.Parallel()
	a := newAtlasWorld(t, filepath.Join(t.TempDir(), "atlas.json.gz"))
	if err := a.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := a.lastKinds(); len(got) != 1 || got["Q2"] != "city" {
		t.Errorf("kinds = %v, want Q2 a city", got)
	}
}
