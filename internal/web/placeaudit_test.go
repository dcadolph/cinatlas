package web

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// fakeAudit lists every pin's own films at its place, except that Lisbon
// lists only its first film and Rome's lookup fails.
type fakeAudit struct{}

// FilmsAt answers from the home pool.
func (fakeAudit) FilmsAt(_ context.Context, place string) ([]wikidata.Film, error) {
	if place == "Rome" {
		return nil, fmt.Errorf("lookup failed")
	}
	for _, spot := range homePool() {
		if spot.Name != place {
			continue
		}
		films := spot.Films
		if place == "Lisbon" {
			films = films[:1]
		}
		var out []wikidata.Film
		for _, f := range films {
			out = append(out, wikidata.Film{Title: f})
		}
		return out, nil
	}
	return nil, nil
}

// DroppedAt counts one set-only title everywhere.
func (fakeAudit) DroppedAt(context.Context, string) (map[string]int, error) {
	return map[string]int{wikidata.DropSet: 1}, nil
}

// TestAuditPlaces checks that a pin film its place page no longer lists is
// hidden, that the others stay, and that a place whose lookup fails keeps
// the gaps it had.
func TestAuditPlaces(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.pinGaps.set(map[string]map[string]bool{"Rome": {titleKey("Ben-Hur"): true}})
	s.UsePlaceAudit(fakeAudit{})
	s.auditPlaces(t.Context())
	tests := []struct {
		Spot string
		Film string
		Want bool
	}{
		{Spot: "Lisbon", Film: "The Ninth Gate", Want: true},
		{Spot: "Lisbon", Film: "On Her Majesty's Secret Service", Want: false},
		{Spot: "Rome", Film: "Ben-Hur", Want: true},
		{Spot: "Rome", Film: "Roman Holiday", Want: false},
		{Spot: "Vienna", Film: "The Third Man", Want: false},
	}
	for _, test := range tests {
		if got := s.pinGaps.hidden(test.Spot, test.Film); got != test.Want {
			t.Errorf("hidden(%q, %q) = %v, want %v", test.Spot, test.Film, got, test.Want)
		}
	}
	for _, spot := range buildHomePins(time.Now(), s.pinGaps).Spots {
		if spot.Name != "Lisbon" {
			continue
		}
		if diff := cmp.Diff([]string{"On Her Majesty's Secret Service"}, spot.Films); diff != "" {
			t.Errorf("Lisbon pin mismatch (-want +got):\n%s", diff)
		}
	}
}

// TestTitleKey checks titles written differently by two sources match.
func TestTitleKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		A, B string
		Want bool
	}{
		{A: "Mission: Impossible - Ghost Protocol", B: "Mission: Impossible – Ghost Protocol", Want: true},
		{A: "Amélie", B: "amélie", Want: true},
		{A: "Heat", B: "Heat 2", Want: false},
	}
	for _, test := range tests {
		if got := titleKey(test.A) == titleKey(test.B); got != test.Want {
			t.Errorf("%q vs %q: match %v, want %v", test.A, test.B, got, test.Want)
		}
	}
}

// TestWithoutGaps checks a pin loses hidden films and drops when none are
// left, and that no gaps hide nothing.
func TestWithoutGaps(t *testing.T) {
	t.Parallel()
	pool := []homeSpot{
		{Name: "A", Films: []string{"One", "Two"}, Released: []string{"2001-01-01", "2002-01-01"}},
		{Name: "B", Films: []string{"Three"}, Released: []string{"2003-01-01"}},
	}
	gaps := &pinGaps{}
	gaps.set(map[string]map[string]bool{"A": {"one": true}, "B": {"three": true}})
	got := withoutGaps(pool, gaps)
	want := []homeSpot{{Name: "A", Films: []string{"Two"}, Released: []string{"2002-01-01"}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(pool, withoutGaps(pool, nil)); diff != "" {
		t.Errorf("nil gaps changed the pool (-want +got):\n%s", diff)
	}
}
