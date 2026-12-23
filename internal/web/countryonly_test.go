package web

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

// TestCountryOnlyFold checks a country's page lists, in a closed fold, the
// titles with nothing but the country recorded, and shows no fold without any.
func TestCountryOnlyFold(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	place := &placeView{Name: "Indonesia", Path: "/place/indonesia"}
	render := func(data pageData) string {
		var page bytes.Buffer
		if err := s.tmpl.ExecuteTemplate(&page, "index.html", data); err != nil {
			t.Fatal(err)
		}
		return page.String()
	}
	page := render(pageData{Place: place, CountryOnly: []model.Movie{{Title: "Bare", Year: 1990, IMDBID: "tt0000001"}}})
	for _, want := range []string{`<details class="country-only">`, "Only the country is recorded (1)", `href="/movie?imdb=tt0000001"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(page, "No matches in that decade") {
		t.Error("page speaks of a decade when none was picked")
	}
	if strings.Contains(render(pageData{Place: place}), "country-only") {
		t.Error("page shows an empty fold")
	}
}

// TestCountryOnlyKeptOut checks a country with nothing behind it stays out of
// a title's verdict, link preview, page facts, and shelf places, and stays on
// its page.
func TestCountryOnlyKeptOut(t *testing.T) {
	t.Parallel()
	country := model.Location{Name: "Indonesia", Item: "Q252", Source: "wikidata", Wide: true}
	city := model.Location{Name: "Paris", Item: "Q90", Source: "wikidata"}
	told := model.Location{Name: "Indonesia", Item: "Q252", Source: "wikipedia", Wide: true}
	tests := []struct {
		WantShot     string
		WantDescribe string
		WantFacts    int
		WantShelf    int
		In           []model.Location
	}{{ // Test 0: Nothing but the country.
		In: []model.Location{country}, WantDescribe: "Only a country is on record for where Bare was filmed.",
	}, { // Test 1: A city beside the country.
		In: []model.Location{country, city}, WantShot: "Paris", WantFacts: 1, WantShelf: 1,
		WantDescribe: "Where Bare was filmed: Paris. With a source for each place.",
	}, { // Test 2: The article names the country too.
		In: []model.Location{told}, WantShot: "Indonesia", WantFacts: 1, WantShelf: 1,
		WantDescribe: "Where Bare was filmed: Indonesia. With a source for each place.",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			located := locate.MarkCountryOnly(&locate.Located{Filming: test.In}, []string{"Q252"})
			m := &model.Movie{Title: "Bare", Locations: located.Filming}
			if len(m.Locations) != len(test.In) {
				t.Errorf("page lists %d places, want %d", len(m.Locations), len(test.In))
			}
			if diff := cmp.Diff(test.WantShot, titleVerdict(m).Shot); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantDescribe, titleDescription(m)); diff != "" {
				t.Errorf("description mismatch (-want +got):\n%s", diff)
			}
			var names string
			for _, run := range titleCard(m).Detail {
				names += run.Text
			}
			if diff := cmp.Diff(test.WantShot, names); diff != "" {
				t.Errorf("picture mismatch (-want +got):\n%s", diff)
			}
			if got := len(placeNames(m.Locations)); got != test.WantFacts {
				t.Errorf("facts name %d places, want %d", got, test.WantFacts)
			}
			if got := len(locate.Confirmed(located).Filming); got != test.WantShelf {
				t.Errorf("shelves see %d places, want %d", got, test.WantShelf)
			}
		})
	}
}
