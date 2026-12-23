package wikidata

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// newPlaceWorld returns an atlas over fake endpoints where Lagos names a
// city in Nigeria, one in Portugal, and a film, Paris names a city in France
// and one in the United States, and Solo names one filmed place and one
// unfilmed one. Crowded finds only places with no films. It counts the fact lookups made.
func newPlaceWorld(t *testing.T, opts ...AtlasOption) (*Atlas, *atlasData, *atomic.Int32) {
	t.Helper()
	names := map[string]string{
		"Lagos": `[{"id":"Q8673","match":{"text":"Lagos"}},{"id":"Q193008","match":{"text":"Lagos"}},` +
			`{"id":"Q555","match":{"text":"Lagos"}}]`,
		"Lagos, Portugal": `[{"id":"Q4","match":{"text":"Lagos Portugal Tours"}}]`,
		"Paris":           `[{"id":"Q90","match":{"text":"Paris"}},{"id":"Q830149","match":{"text":"Paris"}}]`,
		"Crowded":         `[{"id":"Q70","match":{"text":"Crowded"}},{"id":"Q71","match":{"text":"Crowded"}}]`,
		"Solo":            `[{"id":"Q7","match":{"text":"Solo"}},{"id":"Q8","match":{"text":"Solo"}}]`,
	}
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		found, ok := names[r.URL.Query().Get("search")]
		if !ok {
			found = `[]`
		}
		_, _ = w.Write([]byte(`{"search":` + found + `}`))
	}))
	t.Cleanup(entity.Close)
	facts := map[string]string{
		"Q8673":   `"links":{"value":"150"},"itemLabel":{"value":"Lagos"},"countryLabel":{"value":"Nigeria"}`,
		"Q193008": `"links":{"value":"40"},"itemLabel":{"value":"Lagos"},"countryLabel":{"value":"Portugal"}`,
		"Q90":     `"links":{"value":"300"},"itemLabel":{"value":"Paris"},"countryLabel":{"value":"France"}`,
		"Q830149": `"links":{"value":"30"},"itemLabel":{"value":"Paris"},` +
			`"countryLabel":{"value":"United States"},"parentLabel":{"value":"Lamar County"}`,
	}
	lookups := &atomic.Int32{}
	sparql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		query := r.FormValue("query")
		var rows []string
		for id, fact := range facts {
			if strings.Contains(query, "wd:"+id+" ") {
				rows = append(rows, `{"item":{"value":"`+entityPrefix+id+`"},`+fact+`}`)
			}
		}
		_, _ = w.Write([]byte(`{"results":{"bindings":[` + strings.Join(rows, ",") + `]}}`))
	}))
	t.Cleanup(sparql.Close)
	client := New(WithEndpoint(sparql.URL), WithEntityEndpoint(entity.URL), WithHTTPClient(entity.Client()))
	data := &atlasData{places: map[string][]atlasHit{
		"Q8673": {{}}, "Q193008": {{}}, "Q90": {{}}, "Q830149": {{}}, "Q7": {{}},
	}}
	return NewAtlas(client, opts...), data, lookups
}

// TestChoosePlace checks a name resolves to one place, with its namesakes,
// that a qualifier picks a namesake, and that the includes list adds places.
func TestChoosePlace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Place         string
		WantItems     []string
		WantNamesakes []Namesake
		WantLookups   int32
	}{{ // Test 0: The better known Lagos wins, and the other is a namesake.
		Place: "Lagos", WantItems: []string{"Q8673", "Q1"},
		WantNamesakes: []Namesake{{Name: "Lagos, Portugal"}}, WantLookups: 1,
	}, { // Test 1: A qualifier picks the namesake.
		Place: "Lagos, Portugal", WantItems: []string{"Q193008"}, WantLookups: 1,
	}, { // Test 2: A namesake in another country is qualified by its country.
		Place: "Paris", WantItems: []string{"Q90"},
		WantNamesakes: []Namesake{{Name: "Paris, United States"}}, WantLookups: 1,
	}, { // Test 3: An item id names itself.
		Place: "Q193008", WantItems: []string{"Q193008"},
	}, { // Test 4: One filmed place needs no lookup.
		Place: "Solo", WantItems: []string{"Q7"},
	}, { // Test 5: A name matching nothing resolves to nothing.
		Place: "Nowhere",
	}, { // Test 6: An include written with an okina matches a plain search.
		Place: "Kauai", WantItems: []string{"Q201026"},
	}, { // Test 7: An include written with an accent matches a plain search.
		Place: "Malaga", WantItems: []string{"Q8851"},
	}, { // Test 8: A plain include matches a search with an accent.
		Place: "Tozéur", WantItems: []string{"Q504661"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			a, data, lookups := newPlaceWorld(t, WithIncludes(map[string][]string{
				" lagos ": {"Q1"}, "Kauaʻi": {"Q201026"}, "Málaga": {"Q8851"}, "Tozeur": {"Q504661"},
			}))
			for range 2 {
				got, err := a.choosePlace(t.Context(), data, test.Place)
				if err != nil {
					t.Fatalf("choosePlace(%q): %v", test.Place, err)
				}
				if diff := cmp.Diff(test.WantItems, got.items, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("items mismatch (-want +got):\n%s", diff)
				}
				if diff := cmp.Diff(test.WantNamesakes, got.namesakes, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("namesakes mismatch (-want +got):\n%s", diff)
				}
			}
			if n := lookups.Load(); n != test.WantLookups {
				t.Errorf("made %d fact lookups over two asks, want %d", n, test.WantLookups)
			}
		})
	}
}

// TestHubsFor checks a place takes in a hub named for it that stands
// outside it, and not a namesake's hub or one already inside it.
func TestHubsFor(t *testing.T) {
	t.Parallel()
	data := &atlasData{Spots: []atlasSpot{
		{Label: "Marseille", Within: []string{"Q23482", "Q3240", "Q142"}},
		{Label: "Marseille Provence Airport", Within: []string{"Q1", "Q2", "Q3240", "Q142"}},
		{Label: "Marseille Saint-Charles station", Within: []string{"Q5", "Q23482", "Q3240", "Q142"}},
		{Label: "Lagos", Within: []string{"Q193008", "Q4", "Q45"}},
		{Label: "Lagos Airport", Within: []string{"Q3", "Q8673", "Q1033"}},
		{Label: "Marseille Street", Within: []string{"Q6", "Q3240", "Q142"}},
	}}
	tests := []struct {
		Item       string
		WantResult []string
	}{{ // Test 0: The airport outside Marseille counts, the station inside it
		// is already on its page, and a street is no hub.
		Item: "Q23482", WantResult: []string{"Q1"},
	}, { // Test 1: Another country's Lagos Airport is not Lagos, Portugal's.
		Item: "Q193008", WantResult: nil,
	}, { // Test 2: A place with no spot of its own takes in nothing.
		Item: "Q999", WantResult: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, data.hubsFor(test.Item), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCutQualifier checks a name splits at its last comma.
func TestCutQualifier(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In            string
		WantHead      string
		WantQualifier string
		WantOK        bool
	}{{ // Test 0: A place and its country.
		In: "Lagos, Portugal", WantHead: "Lagos", WantQualifier: "Portugal", WantOK: true,
	}, { // Test 1: The last comma splits.
		In: "Washington, D.C., United States", WantHead: "Washington, D.C.", WantQualifier: "United States",
		WantOK: true,
	}, { // Test 2: No comma.
		In: "Lagos",
	}, { // Test 3: Nothing after the comma.
		In: "Lagos, ",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			head, qualifier, ok := cutQualifier(test.In)
			if head != test.WantHead || qualifier != test.WantQualifier || ok != test.WantOK {
				t.Errorf("got %q, %q, %v, want %q, %q, %v", head, qualifier, ok,
					test.WantHead, test.WantQualifier, test.WantOK)
			}
		})
	}
}
