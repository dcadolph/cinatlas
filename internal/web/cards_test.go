package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/card"
	"github.com/dcadolph/cinatlas/internal/game"
	"github.com/dcadolph/cinatlas/internal/model"
)

// testPoints puts every place in Austin, or fails.
type testPoints struct {
	// err fails every lookup.
	err error
}

// Point returns Austin's coordinates.
func (p testPoints) Point(context.Context, string) (float64, float64, bool, error) {
	return 30.27, -97.74, p.err == nil, p.err
}

// TestCardPages checks which addresses have a picture and how long each is
// kept.
func TestCardPages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path         string
		Points       testPoints
		Loading      bool
		WantStatus   int
		WantCache    string
		WantLocation string
	}{{ // Test 0: A film.
		Path: "/card/movie/1-heat.png", WantStatus: http.StatusOK, WantCache: staticMaxAge,
	}, { // Test 1: A film under another name leads to its one address.
		Path: "/card/movie/1-cold.png", WantStatus: http.StatusMovedPermanently, WantCache: staticMaxAge,
		WantLocation: "/card/movie/1-heat.png",
	}, { // Test 2: A series.
		Path: "/card/tv/77-night-shift.png", WantStatus: http.StatusOK, WantCache: staticMaxAge,
	}, { // Test 3: No id.
		Path: "/card/movie/heat.png", WantStatus: http.StatusNotFound, WantCache: "no-store",
	}, { // Test 4: Not a picture.
		Path: "/card/movie/1-heat", WantStatus: http.StatusNotFound, WantCache: "no-store",
	}, { // Test 5: A place.
		Path: "/card/place/austin-texas.png", WantStatus: http.StatusOK, WantCache: staticMaxAge,
	}, { // Test 6: A place whose pin could not be found is drawn and not kept.
		Path: "/card/place/austin-texas.png", Points: testPoints{err: errors.New("down")},
		WantStatus: http.StatusOK, WantCache: "no-store",
	}, { // Test 7: An unknown place.
		Path: "/card/place/nowhere.png", WantStatus: http.StatusNotFound, WantCache: "no-store",
	}, { // Test 8: Places still loading.
		Path: "/card/place/austin-texas.png", Loading: true,
		WantStatus: http.StatusServiceUnavailable, WantCache: "no-store",
	}, { // Test 9: The day's game.
		Path: "/card/play/2.png", WantStatus: http.StatusOK, WantCache: staticMaxAge,
	}, { // Test 10: A game no one can play yet.
		Path: "/card/play/9.png", WantStatus: http.StatusNotFound, WantCache: "no-store",
	}, { // Test 11: No game at all.
		Path: "/card/play/0.png", WantStatus: http.StatusNotFound, WantCache: "no-store",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			server.now = func() time.Time { return game.Launch().Add(36 * time.Hour) }
			server.UsePlaceAddresses(testAddresses{loading: test.Loading})
			server.UsePlacePoints(test.Points)
			if err := server.UseCardStore(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			// A link preview takes gzip, and a picture is not worth it.
			req := httptest.NewRequest(http.MethodGet, test.Path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			server.Routes().ServeHTTP(rec, req)
			if rec.Code != test.WantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Cache-Control"); got != test.WantCache {
				t.Errorf("cache = %q, want %q", got, test.WantCache)
			}
			if got := rec.Header().Get("Location"); got != test.WantLocation {
				t.Errorf("location = %q, want %q", got, test.WantLocation)
			}
			if test.WantStatus != http.StatusOK {
				return
			}
			if got := rec.Header().Get("Content-Encoding"); got != "" {
				t.Errorf("picture is encoded as %q", got)
			}
			if _, err := png.Decode(rec.Body); err != nil {
				t.Errorf("not a picture: %v", err)
			}
		})
	}
}

// TestCardTags checks each page names its own picture, at an address robots
// may fetch, and has a Share button for its one address.
func TestCardTags(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	server.now = func() time.Time { return game.Launch().Add(36 * time.Hour) }
	server.UsePlaceAddresses(testAddresses{})
	routes := server.Routes()
	tests := []struct {
		Path         string
		WantContains []string
	}{{ // Test 0: A film.
		Path: "/movie/1-heat", WantContains: []string{
			`<meta property="og:image" content="https://cinatlas.com/card/movie/1-heat.png">`,
			`<meta property="og:title" content="Where was Heat filmed?">`,
			`<meta name="twitter:card" content="summary_large_image">`,
			`data-share="https://cinatlas.com/movie/1-heat"`,
		},
	}, { // Test 1: A place.
		Path: "/place/austin-texas", WantContains: []string{
			`<meta property="og:image" content="https://cinatlas.com/card/place/austin-texas.png">`,
			`data-share="https://cinatlas.com/place/austin-texas"`,
		},
	}, { // Test 2: The game, on the day it is in the eastern United States.
		Path: "/play", WantContains: []string{
			`<meta property="og:image" content="https://cinatlas.com/card/play/2.png">`,
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rec := get(t, routes, test.Path, "Twitterbot/1.0")
			for _, want := range test.WantContains {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("page lacks %s", want)
				}
			}
		})
	}
	if barredPath("/card/movie/1-heat.png") {
		t.Error("robots.txt keeps link previews from the pictures")
	}
}

// TestTitleCard checks what a title's picture says.
func TestTitleCard(t *testing.T) {
	t.Parallel()
	vancouver := model.Location{Name: "Vancouver", Resolved: true, Latitude: 49.28, Longitude: -123.12}
	canada := model.Location{Name: "Canada", Resolved: true, Wide: true, Latitude: 60, Longitude: -110}
	newYork := model.Location{Name: "New York City", Resolved: true, Latitude: 40.71, Longitude: -74.01}
	paidFor := model.Location{Name: "Germany", Source: "country", Resolved: true, Wide: true, Latitude: 51, Longitude: 10}
	tests := []struct {
		Movie    model.Movie
		WantCard card.Card
	}{{ // Test 0: A stand-in marked to lead.
		Movie: model.Movie{Title: "Elf", Locations: []model.Location{vancouver},
			StandIns: []model.StandIn{{Shot: vancouver, Played: newYork, Leads: true}}},
		WantCard: card.Card{
			Headline: "Elf",
			Detail: []card.Run{{Text: "On screen: "}, {Text: "New York City", Tone: card.Story},
				{Text: ". Really: "}, {Text: "Vancouver", Tone: card.Camera}, {Text: "."}},
			Shot: []card.Point{{Lat: 49.28, Lon: -123.12}}, Played: &card.Point{Lat: 40.71, Lon: -74.01},
		},
	}, { // Test 1: No stand-in. The country is named and gets no pin.
		Movie: model.Movie{Title: "Heat", Locations: []model.Location{canada, vancouver, paidFor}},
		WantCard: card.Card{
			Headline: "Where was Heat filmed?",
			Detail:   []card.Run{{Text: "Vancouver and Canada", Tone: card.Camera}},
			Shot:     []card.Point{{Lat: 49.28, Lon: -123.12}},
		},
	}, { // Test 2: Only a country, which gets no pin either.
		Movie: model.Movie{Title: "Heat", Locations: []model.Location{canada}},
		WantCard: card.Card{
			Headline: "Where was Heat filmed?", Detail: []card.Run{{Text: "Canada", Tone: card.Camera}},
		},
	}, { // Test 3: Nothing but the country that paid.
		Movie:    model.Movie{Title: "Heat", Locations: []model.Location{paidFor}},
		WantCard: card.Card{Headline: "Where was Heat filmed?"},
	}, { // Test 4: Animated.
		Movie: model.Movie{Title: "Heat", Animated: true},
		WantCard: card.Card{
			Headline: "Where was Heat filmed?",
			Detail:   []card.Run{{Text: "It is animated, so it has no filming places."}},
		},
	}, { // Test 5: An unmarked stand-in stays off the picture.
		Movie: model.Movie{Title: "Elf", Locations: []model.Location{vancouver},
			StandIns: []model.StandIn{{Shot: vancouver, Played: newYork}}},
		WantCard: card.Card{Headline: "Where was Elf filmed?",
			Detail: []card.Run{{Text: "Vancouver", Tone: card.Camera}},
			Shot:   []card.Point{{Lat: 49.28, Lon: -123.12}}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantCard, titleCard(&test.Movie)); diff != "" {
				t.Errorf("card mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCardStore checks pictures outlive a restart, half-written ones do not,
// and the oldest go when room runs out.
func TestCardStore(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/"+savedPageTmp+"1", []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := openCardStore(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		if err := store.Put(name, bytes.Repeat([]byte(name), 40)); err != nil {
			t.Fatal(err)
		}
	}
	store, err = openCardStore(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, name := range []string{"a", "b", "c"} {
		_, kept[name] = store.Get(name)
	}
	if diff := cmp.Diff(map[string]bool{"a": false, "b": true, "c": true}, kept); diff != "" {
		t.Errorf("kept mismatch (-want +got):\n%s", diff)
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 2 || store.total != 80 {
		t.Errorf("%d files of %d bytes left, err %v, want 2 of 80", len(left), store.total, err)
	}
}
