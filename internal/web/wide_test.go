package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

// TestWideOnly checks which places stand in for a list and map, and how the
// line about them opens.
func TestWideOnly(t *testing.T) {
	t.Parallel()
	usa := model.Location{Name: "United States", Item: "Q30", Wide: true}
	canada := model.Location{Name: "Canada", Wide: true}
	georgia := model.Location{Name: "Georgia", Item: "Q1428", Wide: true}
	paid := model.Location{Name: "Germany", Source: "country", Wide: true}
	tests := []struct {
		Places     []model.Location
		WantResult widePlaces
		WantLead   string
	}{{ // Test 0: One country.
		Places: []model.Location{usa}, WantResult: widePlaces{usa}, WantLead: "Only the country is recorded:",
	}, { // Test 1: Two countries, one known only by name.
		Places: []model.Location{usa, canada}, WantResult: widePlaces{usa, canada},
		WantLead: "Only the countries are recorded:",
	}, { // Test 2: The state that shares a country's name.
		Places: []model.Location{georgia}, WantResult: widePlaces{georgia}, WantLead: "Only a wide area is recorded:",
	}, { // Test 3: A state and a country.
		Places: []model.Location{georgia, usa}, WantResult: widePlaces{georgia, usa},
		WantLead: "Only wide areas are recorded:",
	}, { // Test 4: A town beside a country.
		Places: []model.Location{usa, {Name: "Austin"}},
	}, { // Test 5: Only the country that paid.
		Places: []model.Location{paid},
	}, { // Test 6: Nothing.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := wideOnly(test.Places)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if len(got) > 0 && got.Lead() != test.WantLead {
				t.Errorf("Lead() = %q, want %q", got.Lead(), test.WantLead)
			}
		})
	}
}

// TestAnimated checks which titles count as drawn.
func TestAnimated(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Genres     []string
		Located    *locate.Located
		WantResult bool
	}{
		{Genres: []string{"Animation"}, WantResult: true},                                     // Test 0: Nothing looked up.
		{Genres: []string{"Animation"}, Located: &locate.Located{}, WantResult: true},         // Test 1: Drawn.
		{Genres: []string{"Animation"}, Located: &locate.Located{Mixed: true}},                // Test 2: Part live action.
		{Genres: []string{"Animation", "Documentary"}, Located: &locate.Located{}},            // Test 3: A documentary.
		{Genres: []string{"Drama"}, Located: &locate.Located{}}, {Located: &locate.Located{}}, // Tests 4 and 5: Shot.
	}
	for testNum, test := range tests {
		if got := animated(test.Genres, test.Located); got != test.WantResult {
			t.Errorf("test %d: animated = %v, want %v", testNum, got, test.WantResult)
		}
	}
}

// TestTitlePageWithoutSpots checks a title page with no exact place shows a
// line and never a map.
func TestTitlePageWithoutSpots(t *testing.T) {
	t.Parallel()
	usa := model.Location{Name: "United States", Item: "Q30", Wide: true, Resolved: true,
		Source: "wikidata", SourceURL: "https://www.wikidata.org/wiki/Q1#P915"}
	norway := model.Location{Name: "Norway", MapsURL: "https://maps.example/norway"}
	tests := []struct {
		Movie        model.Movie
		WantContains []string
		WantAbsent   []string
	}{{ // Test 0: Only a country.
		Movie: model.Movie{Title: "V", Locations: []model.Location{usa}, SetIn: []model.Location{norway}},
		WantContains: []string{"Only the country is recorded:", "United States", "wiki/Q1#P915",
			"<h2>Set in</h2>"},
		WantAbsent: []string{`data-mode="title"`, "See it on the globe", "No filming places recorded"},
	}, { // Test 1: Animated.
		Movie: model.Movie{Title: "V", Animated: true, SetIn: []model.Location{norway}},
		WantContains: []string{"Animated, so there are no filming places.", "Where the story is set:",
			"https://maps.example/norway"},
		WantAbsent: []string{`data-mode="title"`, "See it on the globe", "<h2>Set in</h2>"},
	}, { // Test 2: Nothing known.
		Movie:        model.Movie{Title: "V"},
		WantContains: []string{"No filming places recorded for this title yet."},
		WantAbsent:   []string{`data-mode="title"`, "See it on the globe", "Not on the map yet"},
	}, { // Test 3: Every named place lacks a point.
		Movie:        model.Movie{Title: "V", Locations: []model.Location{model.UnresolvedLocation("Hotel Flanders", "wikidata")}},
		WantContains: []string{`Hotel Flanders <span class="muted">Not on the map yet</span>`},
		WantAbsent:   []string{`data-mode="title"`, "See it on the globe", "No filming places recorded"},
	}}
	s := newTestServer(t)
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if pins := moviePins(&test.Movie); len(pins) > 0 {
				t.Errorf("moviePins = %v, want none", pins)
			}
			rec := httptest.NewRecorder()
			data := pageData{Movie: &test.Movie, WideOnly: wideOnly(test.Movie.Locations)}
			if len(data.WideOnly) == 0 {
				data.Places = groupPlaces(test.Movie.Locations)
			}
			s.render(rec, http.StatusOK, "index.html", data)
			body := rec.Body.String()
			for _, want := range test.WantContains {
				if !strings.Contains(body, want) {
					t.Errorf("page lacks %q", want)
				}
			}
			for _, absent := range test.WantAbsent {
				if strings.Contains(body, absent) {
					t.Errorf("page has %q", absent)
				}
			}
		})
	}
}
