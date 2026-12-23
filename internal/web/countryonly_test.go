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

// TestCountryOnlyNeverPinned checks a bare country record gets no pin on a map
// or a link picture, though Wikidata does not class the place as a country,
// and that the same place keeps its pin when the record is a better one.
func TestCountryOnlyNeverPinned(t *testing.T) {
	t.Parallel()
	hongKong := model.ResolvedLocation("Hong Kong", "wikidata", 22.28, 114.16)
	hongKong.Item = "Q8646"
	tests := []struct {
		Bare     []string
		WantPins int
	}{{ // Test 0: The record is bare.
		Bare: []string{"Q8646"}, WantPins: 0,
	}, { // Test 1: The record has something behind it.
		Bare: nil, WantPins: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			in := &locate.Located{Filming: []model.Location{hongKong}}
			m := &model.Movie{Title: "Bare", Locations: locate.MarkCountryOnly(in, test.Bare).Filming}
			if got := len(moviePins(m)); got != test.WantPins {
				t.Errorf("map has %d pins, want %d", got, test.WantPins)
			}
			if got := len(titleCard(m).Shot); got != test.WantPins {
				t.Errorf("picture has %d points, want %d", got, test.WantPins)
			}
			if in.Filming[0].Wide || in.Filming[0].CountryOnly {
				t.Error("the remembered answer was changed")
			}
		})
	}
}
