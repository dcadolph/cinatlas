package wikidata

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestNearby checks a thin place offers the most filmed places around it, and
// never a country, a studio, a hull, or a place inside another it offers.
func TestNearby(t *testing.T) {
	t.Parallel()
	d := coverWorld()
	points := map[string]atlasPoint{
		"Q9999901": {40, -90}, "Q9999902": {40, -90}, "Q9999903": {48.9, 2.4}, "Q90": {48.85, 2.35},
		"Q9999904": {48.89, 2.34}, "Q142": {47, 2}, "Q9999910": {40.5, -90}, "Q9999911": {41, -90},
		"Q9999912": {48, -90}, "Q9999914": {40.1, -90},
	}
	for i := range d.Spots {
		if at, ok := points[d.Spots[i].Within[0]]; ok {
			d.Spots[i].At = &at
		}
	}
	a := NewAtlas(New())
	if got := a.Nearby("Q9999914", 8, 150, 3); got != nil {
		t.Errorf("nearby before a copy loads = %v", got)
	}
	a.swap(d)
	tests := []struct {
		Item       string
		Limit      int
		WantResult []string
	}{{ // Test 0: The county that is mostly its city gives way to the city, and a far town stays out.
		Item: "Q9999914", Limit: 3,
		WantResult: []string{"Big City, United States", "Town 0, United States", "Town 1, United States"},
	}, { // Test 1: The limit holds.
		Item: "Q9999914", Limit: 1, WantResult: []string{"Big City, United States"},
	}, { // Test 2: A spot inside a city is sent to the city, not the studio next door.
		Item: "Q9999904", Limit: 3, WantResult: []string{"Paris, France"},
	}, { // Test 3: A country is near nothing.
		Item: "Q142", Limit: 3,
	}, { // Test 4: Nor is a place with no coordinates.
		Item: "Q9999905", Limit: 3,
	}, { // Test 5: Nor is an unknown one.
		Item: "Q1", Limit: 3,
	}}
	for testNum, test := range tests {
		var got []string
		for _, near := range a.Nearby(test.Item, 8, 150, test.Limit) {
			got = append(got, near.Name)
		}
		if diff := cmp.Diff(test.WantResult, got); diff != "" {
			t.Errorf("test %d: mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestNearbyRegion checks a thin place is not told that the wide region around
// it is some way off.
func TestNearbyRegion(t *testing.T) {
	t.Parallel()
	d := coverWorld()
	points := map[string]atlasPoint{"Q9999910": {40.5, -90}, "Q9999911": {41, -90}, "Q9999914": {40.1, -90}}
	for i := range d.Spots {
		s := &d.Spots[i]
		if at, ok := points[s.Within[0]]; ok {
			s.At = &at
		}
		if s.Within[0] == "Q9999914" {
			s.Within = []string{"Q9999914", "Q9999910", "Q30"}
		}
	}
	d.index()
	a := NewAtlas(New())
	a.swap(d)
	var got []string
	for _, near := range a.Nearby("Q9999914", 8, 150, 3) {
		got = append(got, near.Name)
	}
	if diff := cmp.Diff([]string{"Town 1, United States"}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestSpotPoints checks a refresh keeps where the spots are, and falls back
// to the last copy's points when it pulls none.
func TestSpotPoints(t *testing.T) {
	t.Parallel()
	a := newAtlasWorld(t, filepath.Join(t.TempDir(), "atlas.json.gz"))
	for _, want := range []atlasPoint{{48.858, 2.294}, {1, 2}} {
		if err := a.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(map[string]atlasPoint{"Q1": want}, a.lastPoints()); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
		// The second refresh pulls no points and must keep these.
		a.pull.Transport = withoutPoints{a.pull.Transport}
		for i := range a.data.Spots {
			if a.data.Spots[i].At != nil {
				a.data.Spots[i].At = &atlasPoint{1, 2}
			}
		}
	}
}

// withoutPoints is a transport that fails the pull of the spots' points.
type withoutPoints struct {
	// next answers every other pull.
	next http.RoundTripper
}

// RoundTrip fails a request that asks where the spots are.
func (w withoutPoints) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}
	if strings.Contains(form.Get("query"), "?spot wdt:P625") {
		return nil, errors.New("points refused")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return w.next.RoundTrip(r)
}
