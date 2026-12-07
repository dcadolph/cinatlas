package web

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// TestHomeSpots checks that every home globe spot names a place, sits on a
// real coordinate, names at least one film, links its own place page, and
// appears once.
func TestHomeSpots(t *testing.T) {
	t.Parallel()
	spots := homeSpots()
	if len(spots) < 12 {
		t.Fatalf("homeSpots returned %d spots, want at least 12 to fill the globe", len(spots))
	}
	seen := make(map[string]bool)
	south := false
	for _, spot := range spots {
		if strings.TrimSpace(spot.Name) == "" {
			t.Errorf("spot %+v has no name", spot)
		}
		if seen[spot.Name] {
			t.Errorf("spot %q appears twice", spot.Name)
		}
		seen[spot.Name] = true
		if spot.Lat < -90 || spot.Lat > 90 || spot.Lon < -180 || spot.Lon > 180 {
			t.Errorf("spot %q has coordinate %v,%v off the globe", spot.Name, spot.Lat, spot.Lon)
		}
		if spot.Lat < 0 {
			south = true
		}
		if len(spot.Films) == 0 {
			t.Errorf("spot %q names no films", spot.Name)
		}
		u, err := url.Parse(spot.Place)
		if err != nil || u.Path != "/place" || u.Query().Get("q") != spot.Name {
			t.Errorf("spot %q links %q, want its own place page", spot.Name, spot.Place)
		}
	}
	if !south {
		t.Error("no spot lies south of the equator, so half the globe turns past empty")
	}
}

// TestHomePinsJS checks that the inline pin block parses back to the spots.
func TestHomePinsJS(t *testing.T) {
	t.Parallel()
	raw, err := homePinsJS()
	if err != nil {
		t.Fatalf("homePinsJS: %v", err)
	}
	var got []homeSpot
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("home pins do not parse: %v", err)
	}
	if len(got) != len(homeSpots()) {
		t.Errorf("home pins hold %d spots, want %d", len(got), len(homeSpots()))
	}
}
