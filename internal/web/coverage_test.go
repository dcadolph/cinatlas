package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// TestTitleCoverage checks the line over a title's places: how many, whether
// they are few, and which may only be settings.
func TestTitleCoverage(t *testing.T) {
	t.Parallel()
	const thin = " Records come from Wikidata and Wikipedia and are thin for this title."
	spot := func(name string) model.Location { return model.Location{Name: name, Source: "wikidata"} }
	inside := model.Location{Name: "Austin", Source: "wikidata", Within: []string{"Q1439"}}
	texas := model.Location{Name: "Texas", Item: "Q1439", Source: "wikidata", Wide: true}
	unsure := model.Location{Name: "Marfa", Source: "wikidata", Unconfirmed: true}
	payer := model.Location{Name: "Canada", Source: "country"}
	tests := []struct {
		Movie      model.Movie
		WantResult coverage
	}{{ // Test 0: At the floor. A state holding a listed place and the paying country are not counted.
		Movie:      model.Movie{Locations: []model.Location{inside, spot("Rome"), spot("Oslo"), texas, payer}},
		WantResult: coverage{Line: "3 filming places on record."},
	}, { // Test 1: Under it.
		Movie: model.Movie{Locations: []model.Location{spot("Rome"), spot("Oslo")}},
		WantResult: coverage{Thin: true,
			Line: "Only 2 filming places are recorded for this one so far." + thin},
	}, { // Test 2: One place, which may only be a setting.
		Movie: model.Movie{Locations: []model.Location{unsure}},
		WantResult: coverage{Thin: true, Line: "Only 1 filming place is recorded for this one so far." +
			" It may only be where the story is set." + thin},
	}, { // Test 3: Some may only be settings.
		Movie: model.Movie{Locations: []model.Location{inside, spot("Rome"), spot("Oslo"), unsure}},
		WantResult: coverage{
			Line: "4 filming places on record. 1 of them may only be where the story is set."},
	}, { // Test 4: A state that holds no listed place counts, and does not lift the title to its floor.
		Movie: model.Movie{Locations: []model.Location{spot("Rome"), spot("Oslo"), texas}},
		WantResult: coverage{Thin: true,
			Line: "Only 3 filming places are recorded for this one so far." + thin},
	}, { // Test 5: Nothing smaller than a state leaves it to the other line.
		Movie: model.Movie{Locations: []model.Location{texas, payer}},
	}, { // Test 6: A drawn title is not thin.
		Movie:      model.Movie{Animated: true, Locations: []model.Location{spot("Rome")}},
		WantResult: coverage{Line: "1 filming place on record."},
	}}
	for testNum, test := range tests {
		if diff := cmp.Diff(test.WantResult, titleCoverage(&test.Movie)); diff != "" {
			t.Errorf("test %d: mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestPlaceAndStandInCoverage checks the lines that count a place's titles
// and its stand-ins, at the floor and under it.
func TestPlaceAndStandInCoverage(t *testing.T) {
	t.Parallel()
	const thin = " Records come from Wikidata and Wikipedia and are thin for this place."
	const rule = " We count one only when a source says so."
	tests := []struct {
		Got        coverage
		WantResult coverage
	}{{ // Test 0: At the floor.
		Got: placeCoverage(8, 0), WantResult: coverage{Line: "8 movies and series shot here."},
	}, { // Test 1: Under it.
		Got: placeCoverage(7, 0), WantResult: coverage{Thin: true,
			Line: "Only 7 movies and series have filming places recorded here so far." + thin},
	}, { // Test 2: One title.
		Got: placeCoverage(1, 0), WantResult: coverage{Thin: true,
			Line: "Only 1 movie or series has a filming place recorded here so far." + thin},
	}, { // Test 3: A decade says nothing of the whole place.
		Got:        placeCoverage(2, 1990),
		WantResult: coverage{Line: "2 movies and series from the 1990s shot here."},
	}, { // Test 4: No stand-ins.
		Got: standInCoverage(0), WantResult: coverage{Thin: true, Line: "No confirmed stand-ins yet." + rule},
	}, { // Test 5: One.
		Got: standInCoverage(1), WantResult: coverage{Thin: true, Line: "Only 1 confirmed stand-in so far." + rule},
	}, { // Test 6: Two.
		Got: standInCoverage(2), WantResult: coverage{Thin: true, Line: "Only 2 confirmed stand-ins so far." + rule},
	}, { // Test 7: At the floor.
		Got: standInCoverage(3), WantResult: coverage{Line: "3 confirmed stand-ins."},
	}, { // Test 8: Every title listed at the place is contradicted.
		Got: placeCoverage(0, 0), WantResult: coverage{Thin: true,
			Line: "No movie or series is confirmed as shot here yet." + thin},
	}}
	for testNum, test := range tests {
		if diff := cmp.Diff(test.WantResult, test.Got); diff != "" {
			t.Errorf("test %d: mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestPersonThin checks a globe is thin only when it shows few titles and is
// missing some.
func TestPersonThin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Resolved, Titles int
		WantResult       bool
	}{{ // Test 0: Few of many.
		Resolved: 5, Titles: 30, WantResult: true,
	}, { // Test 1: Every title of a short career.
		Resolved: 5, Titles: 5,
	}, { // Test 2: At the floor.
		Resolved: 8, Titles: 30,
	}}
	for testNum, test := range tests {
		if got := personThin(test.Resolved, test.Titles); got != test.WantResult {
			t.Errorf("test %d: thin = %t, want %t", testNum, got, test.WantResult)
		}
	}
}

// TestCoverageOnPages checks thin pages point somewhere richer and full ones
// do not.
func TestCoverageOnPages(t *testing.T) {
	t.Parallel()
	rome := model.Location{Name: "Rome", Source: "wikidata"}
	short := model.Movie{Title: "V", Locations: []model.Location{rome},
		IMDBLocationsURL: "https://imdb.example/locations"}
	near := []wikidata.NearPlace{{KM: 145, Address: wikidata.Address{
		Name: "Minneapolis, Minnesota", Slug: "minneapolis-minnesota", Films: 41}}}
	tests := []struct {
		Data         pageData
		WantContains []string
		WantAbsent   []string
	}{{ // Test 0: A thin title links IMDB.
		Data: pageData{Movie: &short, Places: groupPlaces(short.Locations), Coverage: titleCoverage(&short)},
		WantContains: []string{"Only 1 filming place is recorded for this one so far.",
			`<a href="https://imdb.example/locations">IMDB may list more`},
	}, { // Test 1: A full one does not.
		Data: pageData{Movie: &short, Places: groupPlaces(short.Locations),
			Coverage: coverage{Line: "3 filming places on record."}},
		WantContains: []string{"3 filming places on record."},
		WantAbsent:   []string{"IMDB may list more"},
	}, { // Test 2: A thin place points to a richer one.
		Data: pageData{Place: &placeView{Name: "Austin, Minnesota", Path: "/place/austin-minnesota"},
			PlaceTotal: 1, Coverage: placeCoverage(1, 0), Nearby: near},
		WantContains: []string{"Only 1 movie or series has a filming place recorded here so far.",
			"Nearby places with more films", `href="/place/minneapolis-minnesota"`, "41 titles, 145 km away"},
	}, { // Test 3: A full place does not.
		Data: pageData{Place: &placeView{Name: "Austin, Texas", Path: "/place/austin-texas"},
			PlaceTotal: 30, Coverage: placeCoverage(30, 0)},
		WantContains: []string{"30 movies and series shot here."},
		WantAbsent:   []string{"Nearby places with more films"},
	}}
	s := newTestServer(t)
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			s.render(rec, http.StatusOK, "index.html", test.Data)
			for _, want := range test.WantContains {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("page lacks %q", want)
				}
			}
			for _, absent := range test.WantAbsent {
				if strings.Contains(rec.Body.String(), absent) {
					t.Errorf("page has %q", absent)
				}
			}
		})
	}
}
