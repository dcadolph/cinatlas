package wikidata

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// testPlace describes one place for a stand-in query fixture.
type testPlace struct {
	// Kind is filming or setting.
	Kind string
	// ID is the item id.
	ID string
	// Name is the label.
	Name string
	// Lat is the latitude, ignored when NoCoord is set.
	Lat float64
	// Lon is the longitude, ignored when NoCoord is set.
	Lon float64
	// NoCoord leaves the place without coordinates.
	NoCoord bool
	// Region is the region class the place belongs to, empty for none.
	Region string
	// Town marks the place a human settlement.
	Town bool
	// Admin lists the places that hold this one administratively.
	Admin []string
	// Country lists the place's countries.
	Country []string
}

// standInRows builds the bindings a stand-in query returns for the places,
// one row per ancestor the way the query's optional union produces them.
func standInRows(places ...testPlace) sparqlResponse {
	const entity = "http://www.wikidata.org/entity/"
	var r sparqlResponse
	for _, p := range places {
		base := map[string]sparqlValue{
			"kind": {Value: p.Kind}, "place": {Value: entity + p.ID}, "placeLabel": {Value: p.Name},
		}
		if !p.NoCoord {
			base["coord"] = sparqlValue{Value: fmt.Sprintf("Point(%g %g)", p.Lon, p.Lat)}
		}
		if p.Region != "" {
			base["region"] = sparqlValue{Value: entity + p.Region}
		}
		base["town"] = sparqlValue{Value: fmt.Sprint(p.Town)}
		emit := func(anc, kind string) {
			row := make(map[string]sparqlValue, len(base)+2)
			for k, v := range base {
				row[k] = v
			}
			if anc != "" {
				row["anc"] = sparqlValue{Value: entity + anc}
				row["ancKind"] = sparqlValue{Value: kind}
			}
			r.Results.Bindings = append(r.Results.Bindings, row)
		}
		emit("", "")
		for _, anc := range p.Admin {
			emit(anc, "admin")
		}
		for _, anc := range p.Country {
			emit(anc, "country")
		}
	}
	return r
}

// Fixture places, with real coordinates.
var (
	boston   = testPlace{Kind: "setting", ID: "Q100", Name: "Boston", Lat: 42.36, Lon: -71.06, Admin: []string{"Q771"}, Country: []string{"Q30"}}
	cambMA   = testPlace{Kind: "setting", ID: "Q49111", Name: "Cambridge", Lat: 42.37, Lon: -71.11, Admin: []string{"Q771"}, Country: []string{"Q30"}}
	massSet  = testPlace{Kind: "setting", ID: "Q771", Name: "Massachusetts", Lat: 42.3, Lon: -71.8, Region: qUSState, Country: []string{"Q30"}}
	tokyoSet = testPlace{Kind: "setting", ID: "Q1490", Name: "Tokyo", Lat: 35.68, Lon: 139.69, Country: []string{"Q17"}}
	usaSet   = testPlace{Kind: "setting", ID: "Q30", Name: "United States", Lat: 39.8, Lon: -98.6, Region: qCountry}
	toronto  = testPlace{Kind: "filming", ID: "Q172", Name: "Toronto", Lat: 43.65, Lon: -79.38, Admin: []string{"Q1904"}, Country: []string{"Q16"}}
	uoft     = testPlace{Kind: "filming", ID: "Q180865", Name: "University of Toronto", Lat: 43.66, Lon: -79.40, Admin: []string{"Q172", "Q1904"}, Country: []string{"Q16"}}
	bostonSh = testPlace{Kind: "filming", ID: "Q100", Name: "Boston", Lat: 42.36, Lon: -71.06, Admin: []string{"Q771"}, Country: []string{"Q30"}}
	quincy   = testPlace{Kind: "filming", ID: "Q49195", Name: "Quincy", Lat: 42.25, Lon: -71.00, Admin: []string{"Q771"}, Country: []string{"Q30"}}
	ontario  = testPlace{Kind: "filming", ID: "Q1904", Name: "Ontario", Lat: 50, Lon: -85, Region: qFirstLevel, Country: []string{"Q16"}}
	canada   = testPlace{Kind: "filming", ID: "Q16", Name: "Canada", Lat: 56, Lon: -96, Region: qSovereignState}
	losAng   = testPlace{Kind: "filming", ID: "Q65", Name: "Los Angeles", Lat: 34.05, Lon: -118.24, Admin: []string{"Q99"}, Country: []string{"Q30"}}
)

// standInPair is the comparable core of a stand-in.
type standInPair struct {
	// Shot is the shooting place name.
	Shot string
	// Played is the played place name.
	Played string
}

// TestStandIns checks which shoots count as standing in for the story's place.
func TestStandIns(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Places     []testPlace
		WantPairs  []standInPair
		WantMinKM  float64
		WantMaxKM  float64
		WantLatest string
	}{{ // Test 0: A shoot far from the one setting played it.
		Places:    []testPlace{boston, toronto},
		WantPairs: []standInPair{{Shot: "Toronto", Played: "Boston"}},
		WantMinKM: 650, WantMaxKM: 720,
	}, { // Test 1: A shoot at the setting itself plays itself.
		Places: []testPlace{boston, bostonSh},
	}, { // Test 2: A shoot within the same city's reach plays itself.
		Places: []testPlace{boston, quincy},
	}, { // Test 3: Settings in two regions cannot say which one the shoot played.
		Places: []testPlace{boston, tokyoSet, toronto},
	}, { // Test 4: A shoot recorded only as a state or a country stands in for nothing.
		Places: []testPlace{boston, ontario, canada},
	}, { // Test 5: The more precise of two nested shoots is kept.
		Places:    []testPlace{boston, toronto, uoft},
		WantPairs: []standInPair{{Shot: "University of Toronto", Played: "Boston"}},
		WantMinKM: 650, WantMaxKM: 720,
	}, { // Test 6: A whole country is never the place played.
		Places: []testPlace{usaSet, toronto},
	}, { // Test 7: A state around the city is broad, so the city is the place played.
		Places:    []testPlace{massSet, boston, toronto},
		WantPairs: []standInPair{{Shot: "Toronto", Played: "Boston"}},
		WantMinKM: 650, WantMaxKM: 720,
	}, { // Test 8: A shoot inside a country the story names is explained by it.
		Places:    []testPlace{usaSet, boston, losAng, toronto},
		WantPairs: []standInPair{{Shot: "Toronto", Played: "Boston"}},
		WantMinKM: 650, WantMaxKM: 720,
	}, { // Test 9: Two settings in one region meet at one place.
		Places:    []testPlace{boston, cambMA, toronto},
		WantPairs: []standInPair{{Shot: "Toronto", Played: "Boston"}},
		WantMinKM: 650, WantMaxKM: 720,
	}, { // Test 10: A setting without coordinates leaves the region unknown.
		Places: []testPlace{boston, {Kind: "setting", ID: "Q9", Name: "Gotham", NoCoord: true}, toronto},
	}, { // Test 11: No settings at all means nothing was played.
		Places: []testPlace{toronto},
	}, { // Test 12: Farthest stand-ins come first.
		Places: []testPlace{boston, toronto, losAng},
		WantPairs: []standInPair{
			{Shot: "Los Angeles", Played: "Boston"}, {Shot: "Toronto", Played: "Boston"},
		},
		WantMinKM: 650, WantMaxKM: 4200,
	}, { // Test 13: A shoot at any one of the settings plays itself, so only Prague stands in.
		Places: []testPlace{
			{Kind: "setting", ID: "Q90", Name: "Paris", Lat: 48.86, Lon: 2.35, Country: []string{"Q142"}},
			{Kind: "setting", ID: "Q621", Name: "Versailles", Lat: 48.80, Lon: 2.13, Country: []string{"Q142"}},
			{Kind: "filming", ID: "Q621", Name: "Versailles", Lat: 48.80, Lon: 2.13, Country: []string{"Q142"}},
			{Kind: "filming", ID: "Q1085", Name: "Prague", Lat: 50.09, Lon: 14.42, Country: []string{"Q213"}},
		},
		WantPairs: []standInPair{{Shot: "Prague", Played: "Paris"}},
		WantMinKM: 850, WantMaxKM: 900,
	}, { // Test 14: A setting beyond the same city's reach still plays itself.
		Places: []testPlace{
			{Kind: "setting", ID: "Q90", Name: "Paris", Lat: 48.86, Lon: 2.35, Country: []string{"Q142"}},
			{Kind: "setting", ID: "Q41876", Name: "Reims", Lat: 49.26, Lon: 4.03, Country: []string{"Q142"}},
			{Kind: "filming", ID: "Q41876", Name: "Reims", Lat: 49.26, Lon: 4.03, Country: []string{"Q142"}},
			{Kind: "filming", ID: "Q1085", Name: "Prague", Lat: 50.09, Lon: 14.42, Country: []string{"Q213"}},
		},
		WantPairs: []standInPair{{Shot: "Prague", Played: "Paris"}},
		WantMinKM: 850, WantMaxKM: 900,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := standInRows(test.Places...).standIns()
			pairs := make([]standInPair, 0, len(got))
			for _, s := range got {
				pairs = append(pairs, standInPair{Shot: s.Shot.Name, Played: s.Played.Name})
				if s.KM < test.WantMinKM || s.KM > test.WantMaxKM {
					t.Errorf("%s to %s is %.0f km, want %.0f to %.0f", s.Shot.Name, s.Played.Name,
						s.KM, test.WantMinKM, test.WantMaxKM)
				}
				if !s.Shot.Resolved || !s.Played.Resolved || s.Shot.MapsURL == "" {
					t.Errorf("stand-in %+v lacks resolved places", s)
				}
			}
			if diff := cmp.Diff(test.WantPairs, pairs, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("stand-ins mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestResolveKeepsPlacesWhenStandInsFail checks that a failed stand-in lookup
// leaves the title's places intact.
func TestResolveKeepsPlacesWhenStandInsFail(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("query"), "?region") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"results":{"bindings":[` +
			`{"kind":{"value":"filming"},"placeLabel":{"value":"Toronto"},` +
			`"coord":{"value":"Point(-79.38 43.65)"}}]}}`))
	}))
	t.Cleanup(srv.Close)
	got, err := New(WithEndpoint(srv.URL)).Resolve(t.Context(), "tt0119217")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(got.Filming) != 1 || got.Filming[0].Name != "Toronto" {
		t.Errorf("Filming = %+v, want Toronto", got.Filming)
	}
	if len(got.StandIns) != 0 {
		t.Errorf("StandIns = %+v, want none after a failed lookup", got.StandIns)
	}
}

// TestStandInsNearby checks that each stand-in names the title's other
// settings in the played place's region, nearest first.
func TestStandInsNearby(t *testing.T) {
	t.Parallel()
	paris := testPlace{Kind: "setting", ID: "Q90", Name: "Paris", Lat: 48.86, Lon: 2.35, Country: []string{"Q142"}}
	versailles := testPlace{Kind: "setting", ID: "Q621", Name: "Versailles", Lat: 48.80, Lon: 2.13,
		Country: []string{"Q142"}}
	reims := testPlace{Kind: "setting", ID: "Q41876", Name: "Reims", Lat: 49.26, Lon: 4.03, Country: []string{"Q142"}}
	prague := testPlace{Kind: "filming", ID: "Q1085", Name: "Prague", Lat: 50.09, Lon: 14.42, Country: []string{"Q213"}}
	tests := []struct {
		Places     []testPlace
		WantNearby []string
	}{{ // Test 0: One setting has nothing nearby.
		Places: []testPlace{paris, prague},
	}, { // Test 1: Two settings name the other one.
		Places: []testPlace{paris, versailles, prague}, WantNearby: []string{"Versailles"},
	}, { // Test 2: Three settings name the other two, nearest to the played place first.
		Places: []testPlace{reims, paris, versailles, prague}, WantNearby: []string{"Versailles", "Reims"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := standInRows(test.Places...).standIns()
			if len(got) != 1 || got[0].Shot.Name != "Prague" || got[0].Played.Name != "Paris" {
				t.Fatalf("stand-ins = %+v, want Prague playing Paris", got)
			}
			if diff := cmp.Diff(test.WantNearby, got[0].Nearby, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("nearby mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestStandInsLead checks that a city leads the stand-in over a state beside
// it, that a city and region at once counts as a city, that an all-state
// title keeps its pick, and that a shoot inside any setting never stands in.
func TestStandInsLead(t *testing.T) {
	t.Parallel()
	nyc := testPlace{Kind: "setting", ID: "Q60", Name: "New York City", Lat: 40.71, Lon: -74.01, Town: true,
		Admin: []string{"Q1384"}, Country: []string{"Q30"}}
	newJersey := testPlace{Kind: "setting", ID: "Q1408", Name: "New Jersey", Lat: 40.19, Lon: -74.67,
		Region: qUSState, Country: []string{"Q30"}}
	delaware := testPlace{Kind: "setting", ID: "Q1393", Name: "Delaware", Lat: 38.99, Lon: -75.51,
		Region: qUSState, Country: []string{"Q30"}}
	philly := testPlace{Kind: "setting", ID: "Q1345", Name: "Philadelphia", Lat: 39.95, Lon: -75.17, Town: true,
		Region: qSecondLevel, Admin: []string{"Q1400"}, Country: []string{"Q30"}}
	baltimore := testPlace{Kind: "setting", ID: "Q5092", Name: "Baltimore", Lat: 39.29, Lon: -76.61, Town: true,
		Admin: []string{"Q1391"}, Country: []string{"Q30"}}
	brandenburg := testPlace{Kind: "setting", ID: "Q1208", Name: "Brandenburg", Lat: 52.36, Lon: 13.01,
		Region: qFirstLevel, Country: []string{"Q183"}}
	berlin := testPlace{Kind: "setting", ID: "Q64", Name: "Berlin", Lat: 52.52, Lon: 13.40, Town: true,
		Region: qFirstLevel, Country: []string{"Q183"}}
	losAngeles := testPlace{Kind: "filming", ID: "Q65", Name: "Los Angeles", Lat: 34.05, Lon: -118.24, Town: true,
		Admin: []string{"Q99"}, Country: []string{"Q30"}}
	hoboken := testPlace{Kind: "filming", ID: "Q138311", Name: "Hoboken", Lat: 40.74, Lon: -74.03, Town: true,
		Admin: []string{"Q1408"}, Country: []string{"Q30"}}
	prague := testPlace{Kind: "filming", ID: "Q1085", Name: "Prague", Lat: 50.09, Lon: 14.42, Town: true,
		Country: []string{"Q213"}}
	tests := []struct {
		Places     []testPlace
		WantShots  []string
		WantPlayed string
		WantStory  string
	}{{ // Test 0: The city leads over the state listed ahead of it.
		Places:     []testPlace{newJersey, nyc, losAngeles},
		WantShots:  []string{"Los Angeles"},
		WantPlayed: "New York City", WantStory: "New York City and New Jersey",
	}, { // Test 1: Two cities keep today's pick.
		Places:     []testPlace{philly, baltimore, losAngeles},
		WantShots:  []string{"Los Angeles"},
		WantPlayed: "Philadelphia", WantStory: "Philadelphia and Baltimore",
	}, { // Test 2: Two states keep today's pick.
		Places:     []testPlace{newJersey, delaware, losAngeles},
		WantShots:  []string{"Los Angeles"},
		WantPlayed: "New Jersey", WantStory: "New Jersey and Delaware",
	}, { // Test 3: Berlin, a city and a state at once, leads the state around it.
		Places:     []testPlace{brandenburg, berlin, prague},
		WantShots:  []string{"Prague"},
		WantPlayed: "Berlin", WantStory: "Berlin and Brandenburg",
	}, { // Test 4: A New Jersey shoot never stands in for a title set there.
		Places:     []testPlace{newJersey, nyc, losAngeles, hoboken},
		WantShots:  []string{"Los Angeles"},
		WantPlayed: "New York City", WantStory: "New York City and New Jersey",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := standInRows(test.Places...).standIns()
			var shots []string
			for _, st := range got {
				shots = append(shots, st.Shot.Name)
				if st.Played.Name != test.WantPlayed || st.Story() != test.WantStory {
					t.Errorf("%s played %q as %q, want %q as %q", st.Shot.Name, st.Played.Name, st.Story(),
						test.WantPlayed, test.WantStory)
				}
			}
			if diff := cmp.Diff(test.WantShots, shots, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("shots mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
