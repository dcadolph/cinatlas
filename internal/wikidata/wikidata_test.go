package wikidata

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestResolve checks grouped mapping of filming, setting, and country rows,
// article extraction, and the unresolved-name fallback link.
func TestResolve(t *testing.T) {
	t.Parallel()
	// Resolve asks more than once at a time, so the handler guards what it
	// records.
	var (
		mu               sync.Mutex
		gotUA, gotFormat string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotUA = r.Header.Get("User-Agent")
		gotFormat = r.URL.Query().Get("format")
		mu.Unlock()
		_, _ = w.Write([]byte(`{"results":{"bindings":[` +
			`{"kind":{"value":"filming"},"placeLabel":{"value":"Los Angeles"},` +
			`"place":{"value":"http://www.wikidata.org/entity/Q65"},"coord":{"value":"Point(-118.2437 34.0522)"},` +
			`"article":{"value":"https://en.wikipedia.org/wiki/Heat_(1995_film)"}},` +
			`{"kind":{"value":"filming"},"placeLabel":{"value":"Chicago"},` +
			`"article":{"value":"https://en.wikipedia.org/wiki/Heat_(1995_film)"}},` +
			`{"kind":{"value":"filming"},"placeLabel":{"value":"California"},` +
			`"coord":{"value":"Point(-119.5 37.2)"},"scale":{"value":"wide"},` +
			`"article":{"value":"https://en.wikipedia.org/wiki/Heat_(1995_film)"}},` +
			`{"kind":{"value":"setting"},"placeLabel":{"value":"Los Angeles"},` +
			`"coord":{"value":"Point(-118.2437 34.0522)"},` +
			`"article":{"value":"https://en.wikipedia.org/wiki/Heat_(1995_film)"}},` +
			`{"kind":{"value":"country"},"placeLabel":{"value":"United States"},` +
			`"mixed":{"value":"true"},"coord":{"value":"Point(-98.5 39.8)"},` +
			`"article":{"value":"https://en.wikipedia.org/wiki/Heat_(1995_film)"}}]}}`))
	}))
	t.Cleanup(srv.Close)

	c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
	got, err := c.Resolve(context.Background(), "tt0113277")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	losAngeles := model.ResolvedLocation("Los Angeles", "wikidata", 34.0522, -118.2437)
	losAngeles.Item = "Q65"
	want := &Result{
		Filming: []model.Location{
			losAngeles,
			model.UnresolvedLocation("Chicago", "wikidata"),
			wideLocation("California", "wikidata", 37.2, -119.5),
		},
		SetIn: []model.Location{
			model.ResolvedLocation("Los Angeles", "wikidata", 34.0522, -118.2437),
		},
		Countries: []model.Location{
			model.ResolvedLocation("United States", "country", 39.8, -98.5),
		},
		Mixed:        true,
		ArticleTitle: "Heat_(1995_film)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve\n got %+v\nwant %+v", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotUA == "" {
		t.Error("Resolve sent no User-Agent header")
	}
	if gotFormat != "json" {
		t.Errorf("format = %q, want json", gotFormat)
	}
}

// TestResolveEmptyID checks that a blank id makes no request and returns empty facts.
func TestResolveEmptyID(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("Resolve made a request for a blank id")
	}))
	t.Cleanup(srv.Close)
	got, err := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client())).
		Resolve(context.Background(), "  ")
	if err != nil {
		t.Fatalf("Resolve(blank): %v", err)
	}
	if !reflect.DeepEqual(got, &Result{}) {
		t.Errorf("Resolve(blank) = %+v, want empty result", got)
	}
}

// TestFilmsAt checks the reverse lookup: entity fan-out, film rows mapped
// newest first, and duplicate IMDB ids collapsed.
func TestFilmsAt(t *testing.T) {
	t.Parallel()
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("action") != "wbsearchentities" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"search":[{"id":"Q485716"},{"id":"Q99999"}]}`))
	}))
	t.Cleanup(entity.Close)
	sparql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":{"bindings":[` +
			`{"filmLabel":{"value":"Heat"},"imdb":{"value":"tt0113277"},` +
			`"date":{"value":"1995-12-15T00:00:00Z"},"placeLabel":{"value":"Los Angeles"}},` +
			`{"filmLabel":{"value":"Heat"},"imdb":{"value":"tt0113277"},` +
			`"date":{"value":"1995-12-01T00:00:00Z"},"placeLabel":{"value":"Los Angeles"}},` +
			`{"filmLabel":{"value":"Collateral"},"imdb":{"value":"tt0369339"},` +
			`"placeLabel":{"value":"Los Angeles"}}]}}`))
	}))
	t.Cleanup(sparql.Close)

	c := New(WithEndpoint(sparql.URL), WithEntityEndpoint(entity.URL), WithHTTPClient(sparql.Client()))
	got, err := c.FilmsAt(context.Background(), "Los Angeles")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}
	want := []Film{
		{Title: "Heat", Year: 1995, IMDBID: "tt0113277", Place: "Los Angeles"},
		{Title: "Collateral", IMDBID: "tt0369339", Place: "Los Angeles"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("FilmsAt\n got %+v\nwant %+v", got, want)
	}
}

// TestFilmsAtEmptyPlace checks that a blank place makes no request.
func TestFilmsAtEmptyPlace(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("request made for a blank place")
	}))
	t.Cleanup(srv.Close)
	c := New(WithEndpoint(srv.URL), WithEntityEndpoint(srv.URL), WithHTTPClient(srv.Client()))
	got, err := c.FilmsAt(context.Background(), " ")
	if err != nil || got != nil {
		t.Errorf("FilmsAt(blank) = %v, %v, want nil, nil", got, err)
	}
}

// TestParsePoint checks WKT point parsing across valid and malformed inputs.
func TestParsePoint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In      string
		WantLat float64
		WantLon float64
		WantOK  bool
	}{{ // Test 0: Standard point, longitude first.
		In: "Point(-118.2437 34.0522)", WantLat: 34.0522, WantLon: -118.2437, WantOK: true,
	}, { // Test 1: Too many components.
		In: "Point(1 2 3)", WantOK: false,
	}, { // Test 2: Not a point at all.
		In: "somewhere", WantOK: false,
	}, { // Test 3: Empty string.
		In: "", WantOK: false,
	}, { // Test 4: Non-numeric components.
		In: "Point(east north)", WantOK: false,
	}}
	for testNum, test := range tests {
		t.Run("parse", func(t *testing.T) {
			t.Parallel()
			lat, lon, ok := ParsePoint(test.In)
			if ok != test.WantOK || (ok && (lat != test.WantLat || lon != test.WantLon)) {
				t.Errorf("test %d: ParsePoint(%q) = %v,%v,%v, want %v,%v,%v",
					testNum, test.In, lat, lon, ok, test.WantLat, test.WantLon, test.WantOK)
			}
		})
	}
}

// TestBareID checks which labels are only a Wikidata item id.
func TestBareID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult bool
	}{{ // Test 0: An item id is bare.
		In: "Q2201", WantResult: true,
	}, { // Test 1: A real title is not.
		In: "Kick-Ass", WantResult: false,
	}, { // Test 2: A title starting with Q and digits is not.
		In: "Q3 Report", WantResult: false,
	}, { // Test 3: A lone Q is not.
		In: "Q", WantResult: false,
	}, { // Test 4: An empty label is not.
		In: "", WantResult: false,
	}, { // Test 5: A lowercase q is not.
		In: "q12", WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := bareID(test.In); got != test.WantResult {
				t.Errorf("bareID(%q) = %v, want %v", test.In, got, test.WantResult)
			}
		})
	}
}

// TestFilmsFoldsEpisodes checks that episodes collapse into one entry for their
// series and that a re-released film keeps its first year.
func TestFilmsFoldsEpisodes(t *testing.T) {
	t.Parallel()
	episode := func(title, imdb string) map[string]sparqlValue {
		return map[string]sparqlValue{
			"filmLabel": {Value: title}, "imdb": {Value: imdb}, "placeLabel": {Value: "Dubrovnik"},
			"seriesLabel": {Value: "Game of Thrones"}, "seriesImdb": {Value: "tt0944947"},
			"seriesStart": {Value: "2011-04-17T00:00:00Z"},
		}
	}
	film := func(date string) map[string]sparqlValue {
		return map[string]sparqlValue{
			"filmLabel": {Value: "Interstellar"}, "imdb": {Value: "tt0816692"},
			"date": {Value: date}, "placeLabel": {Value: "Iceland"},
		}
	}
	var r sparqlResponse
	r.Results.Bindings = []map[string]sparqlValue{
		episode("The North Remembers", "tt1971833"),
		film("2025-01-10T00:00:00Z"),
		episode("Garden of Bones", "tt2069318"),
		film("2014-11-07T00:00:00Z"),
	}
	want := []Film{
		{Title: "Game of Thrones", Year: 2011, IMDBID: "tt0944947", Place: "Dubrovnik"},
		{Title: "Interstellar", Year: 2014, IMDBID: "tt0816692", Place: "Iceland"},
	}
	if got := r.films(); !reflect.DeepEqual(got, want) {
		t.Errorf("films()\n got %+v\nwant %+v", got, want)
	}
}

// wideLocation returns a resolved location marked as a region-sized place.
func wideLocation(name, source string, lat, lon float64) model.Location {
	loc := model.ResolvedLocation(name, source, lat, lon)
	loc.Wide = true
	return loc
}

func TestPlaceQuerySelectsScale(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want string
	}{{ // Test 0: The scale variable is selected, or Wikidata leaves it out of every row.
		Want: "?scale ?mixed WHERE",
	}, { // Test 1: The scale is bound from the wide place classes.
		Want: `BIND("wide" AS ?scale)`,
	}, { // Test 2: The place is selected, so its item id comes back.
		Want: "?kind ?place ?placeLabel",
	}}
	query := placeQuery("tt0050083")
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(query, test.Want) {
				t.Errorf("placeQuery lacks %q", test.Want)
			}
		})
	}
}

// TestSearchEntities checks that a candidate found only through a longer
// name is left out, that exact labels and aliases stay, that candidates with
// no match text stay, that a plain name matches its spelling with an okina or
// an accent, and that a search with no exact match keeps its first.
func TestSearchEntities(t *testing.T) {
	t.Parallel()
	answers := map[string]string{
		"Tunis": `[{"id":"Q948","match":{"type":"label","text":"Tunisia"}},` +
			`{"id":"Q3572","match":{"type":"label","text":"Tunis"}},` +
			`{"id":"Q328109","match":{"type":"label","text":"Tunis Governorate"}}]`,
		"rome": `[{"id":"Q220","match":{"type":"label","text":"Rome"}},` +
			`{"id":"Q17167","match":{"type":"alias","text":"Rome"}}]`,
		"Plain": `[{"id":"Q1"},{"id":"Q2"}]`,
		"Kauai": `[{"id":"Q201026","match":{"type":"label","text":"Kauaʻi"}},` +
			`{"id":"Q111517","match":{"type":"label","text":"Kauai County"}},` +
			`{"id":"Q136893681","match":{"type":"label","text":"Kauai"}}]`,
		"Malaga":    `[{"id":"Q8851","match":{"type":"label","text":"Málaga"}}]`,
		"Mispelled": `[{"id":"Q5","match":{"type":"label","text":"Misspelled"}},{"id":"Q6","match":{"type":"label","text":"Other"}}]`,
	}
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"search":` + answers[r.URL.Query().Get("search")] + `}`))
	}))
	t.Cleanup(entity.Close)
	c := New(WithEntityEndpoint(entity.URL), WithHTTPClient(entity.Client()))
	tests := []struct {
		Name    string
		WantIDs []string
	}{
		{Name: "Tunis", WantIDs: []string{"Q3572"}},
		{Name: "rome", WantIDs: []string{"Q220", "Q17167"}},
		{Name: "Plain", WantIDs: []string{"Q1", "Q2"}},
		{Name: "Kauai", WantIDs: []string{"Q201026", "Q136893681"}},
		{Name: "Malaga", WantIDs: []string{"Q8851"}},
		{Name: "Mispelled", WantIDs: []string{"Q5"}},
	}
	for _, test := range tests {
		got, err := c.searchEntities(t.Context(), test.Name)
		if err != nil {
			t.Fatalf("%s: %v", test.Name, err)
		}
		if diff := cmp.Diff(test.WantIDs, got); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", test.Name, diff)
		}
	}
}
