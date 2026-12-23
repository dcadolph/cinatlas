package web

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testNear is a NearFinder with titles at set distances from anywhere.
type testNear struct {
	// loading leaves it without coordinates.
	loading bool
	// km are the titles' distances.
	km []float64
	// asked records the points asked about.
	asked *[][2]float64
}

// PointsKnown reports whether it is loaded.
func (n testNear) PointsKnown() bool { return !n.loading }

// Around returns the titles within km.
func (n testNear) Around(lat, lon, km float64) []wikidata.NearFilm {
	if n.asked != nil {
		*n.asked = append(*n.asked, [2]float64{lat, lon})
	}
	var out []wikidata.NearFilm
	for i, away := range n.km {
		id := "tt0000000"
		if i == 0 {
			id = heatIMDB
		}
		if away <= km {
			out = append(out, wikidata.NearFilm{KM: away, Film: wikidata.Film{Title: "Unknown", IMDBID: id, Place: "Old Mill"}})
		}
	}
	return out
}

// PlacesAround returns Austin.
func (n testNear) PlacesAround(float64, float64, float64, int, int) []wikidata.NearPlace {
	return []wikidata.NearPlace{{Address: austins[0], KM: 12}}
}

// Landmark knows a city, a state with a page, a state without one, and a name
// whose lookup fails.
func (n testNear) Landmark(_ context.Context, name string) (wikidata.Landmark, bool, error) {
	switch name {
	case "Austin":
		return wikidata.Landmark{Name: "Austin, Texas", Lat: 30.27, Lon: -97.74}, true, nil
	case "Texas":
		return wikidata.Landmark{Name: "Texas", Path: "/place/texas", Wide: true}, true, nil
	case "Nowhereland":
		return wikidata.Landmark{Name: "Nowhereland", Wide: true}, true, nil
	case "Broken":
		return wikidata.Landmark{}, false, errors.New("refused")
	}
	return wikidata.Landmark{}, false, nil
}

// TestNearCity checks what a typed city, a state, an unknown name, and a
// failed lookup each answer.
func TestNearCity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name         string
		Query        string
		WantLocation string
		Want         []string
		WantNone     []string
		KM           []float64
		WantStatus   int
		Loading      bool
	}{{ // Test 0: Enough titles close by.
		Name: "close", Query: "?q=Austin", KM: []float64{0, 3, 4, 5, 49, 80}, WantStatus: http.StatusOK,
		Want: []string{"Shot near Austin, Texas", "5 movies and series shot within 50 km.", `href="/movie/1-heat"`,
			`<span class="shelf-sub">Old Mill</span>`, "Old Mill, 49\u00a0km away", `href="/place/austin-texas"`, "30 titles, 12\u00a0km away"},
		WantNone: []string{"80\u00a0km", "looked further"},
	}, { // Test 1: Too few within 50 km.
		Name: "wider", Query: "?q=Austin", KM: []float64{3, 60, 70, 80, 90, 200}, WantStatus: http.StatusOK,
		Want:     []string{"5 movies and series shot within 100 km. Only 1 is within 50 km, so we looked further."},
		WantNone: []string{"200\u00a0km away"},
	}, { // Test 2: Too few within 100 km, and none within 50.
		Name: "widest", Query: "?q=Austin", KM: []float64{200}, WantStatus: http.StatusOK,
		Want: []string{"1 movie or series shot within 250 km. None are within 50 km, so we looked further."},
	}, { // Test 3: Nothing at all.
		Name: "nothing", Query: "?q=Austin", WantStatus: http.StatusOK,
		Want: []string{"Nothing on record within 250 km."},
	}, { // Test 4: More than the page shows.
		Name: "many", Query: "?q=Austin", KM: make([]float64, 30), WantStatus: http.StatusOK,
		Want: []string{"30 movies and series shot within 50 km. These are the 24 best known."},
	}, { // Test 5: A state leads to its page.
		Name: "state", Query: "?q=Texas", WantStatus: http.StatusFound, WantLocation: "/place/texas",
	}, { // Test 6: A state with no page asks for a city.
		Name: "bare state", Query: "?q=Nowhereland", WantStatus: http.StatusNotFound,
		Want: []string{"Nowhereland covers too much ground to be near."},
	}, { // Test 7: An unknown name.
		Name: "unknown", Query: "?q=Zzz", WantStatus: http.StatusNotFound, Want: []string{"We could not find &#34;Zzz&#34;"},
	}, { // Test 8: A failed lookup.
		Name: "failed", Query: "?q=Broken", WantStatus: http.StatusBadGateway, Want: []string{"did not come back"},
	}, { // Test 9: No coordinates yet.
		Name: "loading", Query: "?q=Austin", Loading: true, WantStatus: http.StatusServiceUnavailable,
		Want: []string{"still loading"},
	}, { // Test 10: The bare page needs none.
		Name: "bare", Loading: true, WantStatus: http.StatusOK,
		Want:     []string{`id="near-own" hidden`, "We never store or log it."},
		WantNone: []string{"still loading", "Shot near Austin"},
	}}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.UseNear(testNear{loading: test.Loading, km: test.KM})
			rec := httptest.NewRecorder()
			s.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/near"+test.Query, nil))
			if rec.Code != test.WantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Location"); got != test.WantLocation {
				t.Errorf("location = %q, want %q", got, test.WantLocation)
			}
			for _, want := range test.Want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("body lacks %q", want)
				}
			}
			for _, none := range test.WantNone {
				if strings.Contains(rec.Body.String(), none) {
					t.Errorf("body has %q", none)
				}
			}
		})
	}
}

// TestNearHere checks a visitor's own spot is rounded, kept out of caches and
// the log, and answered with rough distances, and that a bad one is refused.
func TestNearHere(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	var logged bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var asked [][2]float64
	s.UseNear(testNear{km: []float64{2, 9, 9, 9, 9}, asked: &asked})
	post := func(lat, lon string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/near/here",
			strings.NewReader(url.Values{"lat": {lat}, "lon": {lon}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.Routes().ServeHTTP(rec, r)
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("cache = %q, want no-store", got)
		}
		return rec
	}

	rec := post("30.26789", "-97.74321")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(asked) != 1 || asked[0] != [2]float64{30.3, -97.7} {
		t.Errorf("asked about %v, want the rounded point", asked)
	}
	body := rec.Body.String()
	for _, want := range []string{"Shot near you", "Old Mill, within 10\u00a0km", "Old Mill, about 9\u00a0km away"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q", want)
		}
	}
	if strings.Contains(body, "<html") {
		t.Error("the answer is a whole page, want a piece of one")
	}
	if strings.Contains(logged.String(), "30.") || strings.Contains(logged.String(), "97.") {
		t.Errorf("the location was logged: %s", logged.String())
	}
	for _, bad := range [][2]string{{"", ""}, {"91", "0"}, {"0", "181"}, {"NaN", "0"}, {"0", "Inf"}, {"x", "0"}} {
		if rec := post(bad[0], bad[1]); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: status = %d, want 400", bad, rec.Code)
		}
	}
	s.UseNear(testNear{loading: true})
	if rec := post("30", "-97"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("loading: status = %d, want 503", rec.Code)
	}
}
