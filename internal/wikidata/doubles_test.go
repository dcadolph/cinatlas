package wikidata

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// row builds one stand-in binding for the tests.
func row(film, imdb, date, links, shot, set, shotCoord, setCoord string) map[string]sparqlValue {
	return map[string]sparqlValue{
		"filmLabel": {Value: film}, "imdb": {Value: imdb}, "date": {Value: date},
		"links": {Value: links}, "shotLabel": {Value: shot}, "setLabel": {Value: set},
		"shotCoord": {Value: shotCoord}, "setCoord": {Value: setCoord},
	}
}

// TestStandsGroups checks that rows fold into one entry per shot and played
// pair, ordered by film count.
func TestStandsGroups(t *testing.T) {
	t.Parallel()
	var r sparqlResponse
	r.Results.Bindings = []map[string]sparqlValue{
		row("Deadpool", "tt1431045", "2016-02-09", "90", "Vancouver", "New York City", "", ""),
		row("Titanic", "tt0120338", "1997-12-19", "180", "Vancouver", "New York City", "", ""),
		row("Fifty Shades of Grey", "tt2322441", "2015-02-11", "70", "Vancouver", "Seattle", "", ""),
	}
	got := r.stands("Vancouver", false, nil)
	if len(got) != 2 {
		t.Fatalf("stands() returned %d pairs, want 2: %+v", len(got), got)
	}
	if got[0].Played != "New York City" || len(got[0].Films) != 2 {
		t.Errorf("first pair = %q with %d films, want New York City with 2",
			got[0].Played, len(got[0].Films))
	}
	if got[1].Played != "Seattle" || len(got[1].Films) != 1 {
		t.Errorf("second pair = %q with %d films, want Seattle with 1",
			got[1].Played, len(got[1].Films))
	}
}

// TestStandsCollapsesVenues checks the other half of that shape: Wikidata pins
// filming at whatever granularity an editor chose, so one film shot across
// several venues inside the searched place must still count once, under the
// place, rather than filing each venue as its own pairing.
func TestStandsCollapsesVenues(t *testing.T) {
	t.Parallel()
	var r sparqlResponse
	for _, spot := range []string{"Strahov Library", "Wenceslas Square", "Danube House"} {
		r.Results.Bindings = append(r.Results.Bindings,
			row("Casino Royale", "tt0381061", "2006-11-14", "120", spot, "Italy", "", ""))
	}
	got := r.stands("Prague", false, nil)
	if len(got) != 1 {
		t.Fatalf("stands() returned %d pairings, want 1: %+v", len(got), got)
	}
	if len(got[0].Films) != 1 {
		t.Errorf("counted the film %d times, want 1", len(got[0].Films))
	}
	if got[0].Shot != "Prague" || got[0].Played != "Italy" {
		t.Errorf("pairing = %q playing %q, want Prague playing Italy", got[0].Shot, got[0].Played)
	}
	if len(got[0].Spots) != 3 {
		t.Errorf("kept %d venue labels, want 3: %v", len(got[0].Spots), got[0].Spots)
	}
}

// TestStandsCountsEachFilmOnce checks the fix for the shape of this data: a
// film recording several filming locations and several settings emits a row
// for every combination, so a naive count reports one film many times.
func TestStandsCountsEachFilmOnce(t *testing.T) {
	t.Parallel()
	var r sparqlResponse
	// The Piano lists four filming pins against the same setting.
	for range 4 {
		r.Results.Bindings = append(r.Results.Bindings,
			row("The Piano", "tt0107822", "1993-05-19", "60", "New Zealand", "Scotland", "", ""))
	}
	got := r.stands("Vancouver", false, nil)
	if len(got) != 1 {
		t.Fatalf("stands() returned %d pairs, want 1", len(got))
	}
	if len(got[0].Films) != 1 {
		t.Errorf("counted the same film %d times, want 1", len(got[0].Films))
	}
}

// TestStandsSkipsIncomplete checks that rows missing an identifier, a label, or
// naming the same place on both sides are dropped rather than reported.
func TestStandsSkipsIncomplete(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name string
		Row  map[string]sparqlValue
	}{{ // Test 0: A film shot where it is set is not a stand-in.
		Name: "same place", Row: row("Heat", "tt0113277", "", "10", "Los Angeles", "Los Angeles", "", ""),
	}, { // Test 1: No IMDB id means nothing to link or dedupe on.
		Name: "no imdb", Row: row("Heat", "", "", "10", "Vancouver", "Seattle", "", ""),
	}, { // Test 2: No title is not printable.
		Name: "no title", Row: row("", "tt0113277", "", "10", "Vancouver", "Seattle", "", ""),
	}, { // Test 3: No filming label leaves the pair half known.
		Name: "no shot", Row: row("Heat", "tt0113277", "", "10", "", "Seattle", "", ""),
	}, { // Test 4: No setting label leaves the pair half known.
		Name: "no set", Row: row("Heat", "tt0113277", "", "10", "Vancouver", "", "", ""),
	}, { // Test 5: A setting recorded as unknown comes back as an address.
		Name: "unknown set", Row: row("Heat", "tt0113277", "", "10", "Vancouver",
			"http://www.wikidata.org/.well-known/genid/44ce16334a67e39a", "", ""),
	}, { // Test 6: A title that is only an item id is not printable.
		Name: "bare title", Row: row("Q2201", "tt1250777", "", "10", "Vancouver", "Seattle", "", ""),
	}, { // Test 7: A place that is only an item id leaves the pair half known.
		Name: "bare set", Row: row("Heat", "tt0113277", "", "10", "Vancouver", "Q999", "", ""),
	}, { // Test 8: An adult title is on no pairing.
		Name: "adult", Row: row("Pirates", "tt0477457", "2005", "10", "Vancouver", "Seattle", "", ""),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			var r sparqlResponse
			r.Results.Bindings = []map[string]sparqlValue{test.Row}
			if got := r.stands("Vancouver", false, nil); len(got) != 0 {
				t.Errorf("stands() kept %+v, want it dropped", got)
			}
		})
	}
}

// TestStandsDistance checks that a pair carries the distance between its two
// places, and stays at zero when either side has no coordinates.
func TestStandsDistance(t *testing.T) {
	t.Parallel()
	var r sparqlResponse
	r.Results.Bindings = []map[string]sparqlValue{
		row("Titanic", "tt0120338", "", "180", "Vancouver", "New York City",
			"Point(-123.1207 49.2827)", "Point(-74.0060 40.7128)"),
		row("Heat", "tt0113277", "", "10", "Vancouver", "Seattle", "Point(-123.1207 49.2827)", ""),
	}
	got := r.stands("Vancouver", false, nil)
	var withCoords, without float64
	for _, s := range got {
		if s.Played == "New York City" {
			withCoords = s.KM
		} else {
			without = s.KM
		}
	}
	if math.Abs(withCoords-3904) > 40 {
		t.Errorf("Vancouver to New York = %.0f km, want about 3904", withCoords)
	}
	if without != 0 {
		t.Errorf("distance without coordinates = %v, want 0", without)
	}
}

// TestDoublesQueryDirection checks that the query binds the filming side by
// default and the setting side in reverse, and that the bound side is written
// before the film pattern, which is what keeps a busy place from timing out.
func TestDoublesQueryDirection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name      string
		Reverse   bool
		WantAt    string
		WantLimit string
	}{{ // Test 0: Forward binds the place to where the camera was.
		Name: "forward", Reverse: false, WantAt: "?shot wdt:P131* ?target .",
		WantLimit: fmt.Sprintf("LIMIT %d", maxDoublesRows),
	}, { // Test 1: Reverse binds the place to where the story is set, and reads
		// further down the list.
		Name: "reverse", Reverse: true, WantAt: "?set wdt:P131* ?target .",
		WantLimit: fmt.Sprintf("LIMIT %d", maxReverseRows),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			q := doublesQuery([]string{"Q24639"}, test.Reverse)
			bound := strings.Index(q, test.WantAt)
			if bound < 0 {
				t.Fatalf("query does not bind %q:\n%s", test.WantAt, q)
			}
			film := strings.Index(q, "?film wdt:P915")
			if film < 0 || bound > film {
				t.Errorf("bound side must precede the film pattern, got bind at %d and film at %d",
					bound, film)
			}
			if !strings.Contains(q, "FILTER(?shot != ?set)") {
				t.Error("query does not exclude films shot where they are set")
			}
			if !strings.Contains(q, "wd:Q24639") {
				t.Error("query does not carry the candidate place id")
			}
			if !strings.Contains(q, test.WantLimit) {
				t.Errorf("query does not end with %q", test.WantLimit)
			}
		})
	}
}

// TestHaversine checks the distance helper against known separations and on
// input it cannot read.
func TestHaversine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name   string
		A, B   string
		WantKM float64
		Tol    float64
	}{{ // Test 0: Vancouver to New York, a well-known stand-in pair.
		Name: "vancouver to new york", A: "Point(-123.1207 49.2827)", B: "Point(-74.0060 40.7128)",
		WantKM: 3904, Tol: 40,
	}, { // Test 1: The same point is no distance at all.
		Name: "same point", A: "Point(-123.1207 49.2827)", B: "Point(-123.1207 49.2827)",
		WantKM: 0, Tol: 0.001,
	}, { // Test 2: Unparsable input yields zero rather than a wrong number.
		Name: "bad input", A: "not a point", B: "Point(-74.0060 40.7128)", WantKM: 0, Tol: 0.001,
	}, { // Test 3: An empty side yields zero.
		Name: "empty", A: "", B: "", WantKM: 0, Tol: 0.001,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			got := haversine(test.A, test.B)
			if math.Abs(got-test.WantKM) > test.Tol {
				t.Errorf("haversine = %.1f, want %.1f within %.3f", got, test.WantKM, test.Tol)
			}
		})
	}
}

// containmentServers starts fake entity and query services for Toronto. The
// query service answers the holder, nesting, and stand-in queries by shape,
// and fails the holder query when failHolders is set.
func containmentServers(t *testing.T, failHolders bool) *HTTPClient {
	t.Helper()
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"search":[{"id":"Q172"}]}`))
	}))
	t.Cleanup(entity.Close)
	const wd = "http://www.wikidata.org/entity/"
	stand := func(film, imdb, shot, shotLabel, set, setLabel string) string {
		return `{"film":{"value":"` + wd + imdb + `"},` +
			`"filmLabel":{"value":"` + film + `"},"imdb":{"value":"` + imdb + `"},` +
			`"links":{"value":"10"},"shot":{"value":"` + wd + shot + `"},` +
			`"shotLabel":{"value":"` + shotLabel + `"},"set":{"value":"` + wd + set + `"},` +
			`"setLabel":{"value":"` + setLabel + `"}}`
	}
	sparql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, "(wdt:P131|wdt:P17)+"):
			if failHolders {
				http.Error(w, "down", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"results":{"bindings":[` +
				`{"anc":{"value":"` + wd + `Q1904"}},{"anc":{"value":"` + wd + `Q16"}}]}}`))
		case strings.Contains(q, "?x wdt:P131+"):
			_, _ = w.Write([]byte(`{"results":{"bindings":[` +
				`{"x":{"value":"` + wd + `Q1"},"anc":{"value":"` + wd + `Q172"},"kind":{"value":"admin"}},` +
				`{"x":{"value":"` + wd + `Q60"},"anc":{"value":"` + wd + `Q1384"},"kind":{"value":"admin"}}]}}`))
		case strings.Contains(q, "VALUES ?film"):
			setIn := func(imdb, set string) string {
				return `{"film":{"value":"` + wd + imdb + `"},"set":{"value":"` + wd + set + `"}}`
			}
			_, _ = w.Write([]byte(`{"results":{"bindings":[` +
				setIn("tt1250777", "Q60") + `,` + setIn("tt0120903", "Q16") + `,` +
				setIn("tt0094889", "Q1") + `,` + setIn("tt0299658", "Q172") + `]}}`))
		default:
			_, _ = w.Write([]byte(`{"results":{"bindings":[` +
				stand("Kick-Ass", "tt1250777", "Q172", "Toronto", "Q60", "New York City") + `,` +
				stand("X-Men", "tt0120903", "Q172", "Toronto", "Q16", "Canada") + `,` +
				stand("Cocktail", "tt0094889", "Q172", "Toronto", "Q1", "Casa Loma") + `,` +
				stand("Chicago", "tt0299658", "Q2", "Elgin Theatre", "Q172", "Toronto") + `]}}`))
		}
	}))
	t.Cleanup(sparql.Close)
	return New(WithEndpoint(sparql.URL), WithEntityEndpoint(entity.URL), WithHTTPClient(sparql.Client()))
}

// TestDoublesDropsNested checks that a pair is dropped when its far side holds
// the searched place, sits inside it, or is the place itself.
func TestDoublesDropsNested(t *testing.T) {
	t.Parallel()
	got, err := containmentServers(t, false).Doubles(context.Background(), "Toronto", false)
	if err != nil {
		t.Fatalf("Doubles: %v", err)
	}
	if len(got) != 1 || got[0].Played != "New York City" || len(got[0].Films) != 1 ||
		got[0].Films[0].Title != "Kick-Ass" {
		t.Errorf("Doubles() = %+v, want only Toronto playing New York City in Kick-Ass", got)
	}
}

// TestDoublesHolderError checks that a failed holder lookup fails the call
// rather than reporting pairs it could not check.
func TestDoublesHolderError(t *testing.T) {
	t.Parallel()
	if _, err := containmentServers(t, true).Doubles(context.Background(), "Toronto", false); err == nil {
		t.Error("Doubles() error = nil, want the holder lookup failure")
	}
}

// TestStandsDrop checks that rows whose far side is listed in drop are skipped,
// reading the setting by default and the filming place in reverse.
func TestStandsDrop(t *testing.T) {
	t.Parallel()
	const wd = "http://www.wikidata.org/entity/"
	keep := row("Heat", "tt0113277", "", "10", "Vancouver", "Seattle", "", "")
	keep["shot"], keep["set"] = sparqlValue{Value: wd + "Q24639"}, sparqlValue{Value: wd + "Q5083"}
	gone := row("Deadpool", "tt1431045", "", "10", "Vancouver", "Canada", "", "")
	gone["shot"], gone["set"] = sparqlValue{Value: wd + "Q24639"}, sparqlValue{Value: wd + "Q16"}
	var r sparqlResponse
	r.Results.Bindings = []map[string]sparqlValue{keep, gone}
	got := r.stands("Vancouver", false, map[string]bool{"Q16": true})
	if len(got) != 1 || got[0].Played != "Seattle" {
		t.Errorf("stands() = %+v, want only Seattle", got)
	}
	if rev := r.stands("Vancouver", true, map[string]bool{"Q24639": true}); len(rev) != 0 {
		t.Errorf("reverse stands() = %+v, want none once the filming side is dropped", rev)
	}
}

// TestGenuine checks the film's own evidence: a pairing stands only when the
// shoot is not one of the film's settings playing itself and the film's
// settings all lie in one region.
func TestGenuine(t *testing.T) {
	t.Parallel()
	const (
		wd       = "http://www.wikidata.org/entity/"
		nyc      = "Point(-74.0060 40.7128)"
		jersey   = "Point(-74.0776 40.7282)"
		la       = "Point(-118.2437 34.0522)"
		toronto  = "Point(-79.3832 43.6532)"
		sicily   = "Point(14.0154 37.5999)"
		brooklyn = "Point(-73.9442 40.6782)"
	)
	ev := evidence{
		settings: map[string][]setting{
			"F1": {{id: "Q60", coord: nyc}},
			"F2": {{id: "Q60", coord: nyc}, {id: "Q65", coord: la}},
			"F3": {{id: "Q60", coord: nyc}, {id: "Q172", coord: toronto}},
			"F4": {{id: "Q60", coord: nyc}, {id: "Q1408", coord: jersey}},
			"F5": {{id: "Q60", coord: nyc}, {id: "Q30"}},
			"F6": {{id: "Q60", coord: nyc}, {id: "Q999"}},
			"F7": {{id: "Q60", coord: nyc}},
		},
		admin:   map[string]map[string]bool{"Q18419": {"Q60": true}},
		country: map[string]map[string]bool{"Q60": {"Q30": true}},
	}
	tests := []struct {
		Name       string
		Film       string
		Shot       string
		ShotCoord  string
		WantResult bool
	}{{ // Test 0: A film set only in New York and shot in Toronto is a stand-in.
		Name: "single setting", Film: "F1", Shot: "Q172", ShotCoord: toronto, WantResult: true,
	}, { // Test 1: Settings on two coasts cannot say which one Sicily played.
		Name: "two regions", Film: "F2", Shot: "Q1460", ShotCoord: sicily, WantResult: false,
	}, { // Test 2: A shoot at one of the film's own settings plays itself.
		Name: "plays itself", Film: "F3", Shot: "Q172", ShotCoord: toronto, WantResult: false,
	}, { // Test 3: New York and Jersey City are one region.
		Name: "one region", Film: "F4", Shot: "Q172", ShotCoord: toronto, WantResult: true,
	}, { // Test 4: A country holding the city setting is broad and set aside.
		Name: "broad country", Film: "F5", Shot: "Q172", ShotCoord: toronto, WantResult: true,
	}, { // Test 5: A second setting without coordinates leaves the shoot ambiguous.
		Name: "unlocated second", Film: "F6", Shot: "Q172", ShotCoord: toronto, WantResult: false,
	}, { // Test 6: A shoot inside the setting plays itself.
		Name: "inside setting", Film: "F7", Shot: "Q18419", ShotCoord: brooklyn, WantResult: false,
	}, { // Test 7: A film with no recorded settings cannot vouch for any pairing.
		Name: "no settings", Film: "F0", Shot: "Q172", ShotCoord: toronto, WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			var r sparqlResponse
			r.Results.Bindings = []map[string]sparqlValue{{
				"film": {Value: wd + test.Film}, "shot": {Value: wd + test.Shot},
				"set": {Value: wd + "Q60"}, "shotCoord": {Value: test.ShotCoord},
			}}
			if got := len(r.genuine(ev).Results.Bindings) == 1; got != test.WantResult {
				t.Errorf("genuine kept the pairing = %v, want %v", got, test.WantResult)
			}
		})
	}
}

// TestSamePlace checks that a name shared by places far apart answers for the
// best known alone, together with what holds it, sits inside it, or lies beside it.
func TestSamePlace(t *testing.T) {
	t.Parallel()
	const wd = "http://www.wikidata.org/entity/"
	row := func(id, links, coord, holder string) string {
		return `{"x":{"value":"` + wd + id + `"},"links":{"value":"` + links + `"},` +
			`"coord":{"value":"` + coord + `"},"holder":{"value":"` + holder + `"}}`
	}
	tests := []struct {
		Rows    []string
		IDs     []string
		WantIDs []string
	}{{ // Test 0: Venice, Los Angeles is not Venice, Italy.
		IDs: []string{"Q773853", "Q641"}, WantIDs: []string{"Q641"},
		Rows: []string{row("Q773853", "40", "Point(-118.46 33.99)", ""), row("Q641", "250", "Point(12.33 45.44)", "")},
	}, { // Test 1: The state around New York City stays.
		IDs: []string{"Q60", "Q1384"}, WantIDs: []string{"Q60", "Q1384"},
		Rows: []string{row("Q60", "300", "Point(-74 40.7)", wd+"Q1384"), row("Q1384", "240", "Point(-75 43)", "")},
	}, { // Test 2: A second item for the same spot stays.
		IDs: []string{"Q1", "Q2"}, WantIDs: []string{"Q1", "Q2"},
		Rows: []string{row("Q1", "9", "Point(10 50)", ""), row("Q2", "3", "Point(10.1 50)", "")},
	}, { // Test 3: One candidate needs no lookup.
		IDs: []string{"Q641"}, WantIDs: []string{"Q641"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			sparql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"results":{"bindings":[` + strings.Join(test.Rows, ",") + `]}}`))
			}))
			t.Cleanup(sparql.Close)
			got, err := New(WithEndpoint(sparql.URL), WithHTTPClient(sparql.Client())).samePlace(t.Context(), test.IDs)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(test.WantIDs, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
