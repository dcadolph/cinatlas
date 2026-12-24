package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testPlacer is a TitlePlacer with fixed places by IMDB id, nil while loading.
type testPlacer map[string][]wikidata.TitlePlace

// PlacesOf returns the places of the first id.
func (p testPlacer) PlacesOf(imdbIDs ...string) ([]wikidata.TitlePlace, bool) {
	if len(imdbIDs) == 0 {
		return nil, p != nil
	}
	return p[imdbIDs[0]], p != nil
}

// testTitlePlace returns a smallest place in a country.
func testTitlePlace(name, kind, country string) wikidata.TitlePlace {
	return wikidata.TitlePlace{Smallest: true, Country: country, Address: wikidata.Address{
		Item: name, Name: name, Label: name, Slug: strings.ToLower(name), Kind: kind, Films: 1}}
}

// TestPersonPlacesOf checks the counts and the sentence made from them.
func TestPersonPlacesOf(t *testing.T) {
	t.Parallel()
	rome, oslo := testTitlePlace("Rome", "city", "it"), testTitlePlace("Oslo", "city", "no")
	sea := testTitlePlace("Sea", "", "")
	city := rome
	city.Smallest = false
	acted := func(title string) model.Credit { return model.Credit{Title: title, Acted: true, Worked: true} }
	directed := func(title string) model.Credit { return model.Credit{Title: title, Directed: true, Worked: true} }
	wrote := func(title string) model.Credit { return model.Credit{Title: title, Worked: true} }
	tests := []struct {
		Credits   []model.Credit
		Places    map[string][]wikidata.TitlePlace
		WantLine  string
		WantMost  int
		WantAbout string
	}{{ // Test 0: Nothing placed.
		Credits: []model.Credit{acted("A")}, WantLine: noPersonPlaces, WantAbout: noPersonPlaces,
	}, { // Test 1: One title, and a place that holds another is not counted.
		Credits:   []model.Credit{acted("A"), wrote("Crew")},
		Places:    map[string][]wikidata.TitlePlace{"A": {city, oslo}, "Crew": {rome}},
		WantLine:  "The one title they acted in has a recorded filming place, across 1 place in 1 country.",
		WantAbout: "The one title they acted in has a recorded filming place, across 1 place in 1 country. Their titles were filmed in Oslo.",
	}, { // Test 2: A place in no country, and no countries.
		Credits:   []model.Credit{directed("A"), directed("B")},
		Places:    map[string][]wikidata.TitlePlace{"A": {sea}},
		WantLine:  "1 of the 2 titles they directed has a recorded filming place, across 1 place.",
		WantAbout: "1 of the 2 titles they directed has a recorded filming place, across 1 place. Their titles were filmed in Sea.",
	}, { // Test 3: A place with two titles leads.
		Credits:  []model.Credit{acted("A"), directed("B"), acted("C")},
		Places:   map[string][]wikidata.TitlePlace{"A": {oslo}, "B": {rome}, "C": {rome}},
		WantLine: "3 of the 3 titles they acted in or directed have a recorded filming place, across 2 places in 2 countries.",
		WantMost: 2,
		WantAbout: "3 of the 3 titles they acted in or directed have a recorded filming place, across 2 places in 2 countries. " +
			"Their titles were filmed most in Rome.",
	}, { // Test 4: Only their other work has a place, so all of it counts.
		Credits:   []model.Credit{acted("A"), wrote("B"), wrote("C"), {Title: "Guest"}},
		Places:    map[string][]wikidata.TitlePlace{"B": {rome}, "C": {rome}, "Guest": {oslo}},
		WantLine:  "2 of the 3 titles they worked on have a recorded filming place, across 1 place in 1 country.",
		WantMost:  1,
		WantAbout: "2 of the 3 titles they worked on have a recorded filming place, across 1 place in 1 country. Their titles were filmed most in Rome.",
	}}
	for testNum, test := range tests {
		got := personPlacesOf(test.Credits, func(c model.Credit) []wikidata.TitlePlace { return test.Places[c.Title] })
		if diff := cmp.Diff(test.WantLine, got.Line()); diff != "" {
			t.Errorf("test %d line mismatch (-want +got):\n%s", testNum, diff)
		}
		if diff := cmp.Diff(test.WantAbout, got.Description()); diff != "" {
			t.Errorf("test %d description mismatch (-want +got):\n%s", testNum, diff)
		}
		if len(got.Most()) != test.WantMost {
			t.Errorf("test %d lists %d places, want %d", testNum, len(got.Most()), test.WantMost)
		}
	}
}

// TestMorePlaces checks a studio and its city count once beside the main place.
func TestMorePlaces(t *testing.T) {
	t.Parallel()
	studio, rome, oslo := testTitlePlace("Studio", "studio", "it"), testTitlePlace("Rome", "city", "it"), testTitlePlace("Oslo", "city", "no")
	rome.Smallest = false
	tests := []struct {
		Places []wikidata.TitlePlace
		Want   int
	}{
		{Places: nil, Want: 0},                                       // Test 0: No place.
		{Places: []wikidata.TitlePlace{oslo}, Want: 0},               // Test 1: One place.
		{Places: []wikidata.TitlePlace{studio, rome}, Want: 0},       // Test 2: A studio and its city.
		{Places: []wikidata.TitlePlace{studio, rome, oslo}, Want: 1}, // Test 3: Another city too.
	}
	for testNum, test := range tests {
		if got := morePlaces(test.Places); got != test.Want {
			t.Errorf("test %d: morePlaces = %d, want %d", testNum, got, test.Want)
		}
	}
}

// TestPersonPageMain checks the place under a title is the one its own page
// leads with: the city before the studio in it.
func TestPersonPageMain(t *testing.T) {
	t.Parallel()
	studio, rome := testTitlePlace("Studio", "studio", "it"), testTitlePlace("Rome", "city", "it")
	studio.Within = []string{"Rome"}
	if diff := cmp.Diff(&placeLink{Name: "Rome", URL: "/place/rome"}, mainPlace([]wikidata.TitlePlace{studio, rome})); diff != "" {
		t.Errorf("mainPlace mismatch (-want +got):\n%s", diff)
	}
	if got := mainPlace(nil); got != nil {
		t.Errorf("mainPlace of nothing = %+v, want nil", got)
	}
}

// TestPersonPagePlaces checks what the page says while the places load, with
// places, and under the place filter, and that it never says the person was
// at a place.
func TestPersonPagePlaces(t *testing.T) {
	t.Parallel()
	// The test person's series, which the built-in list does not have.
	const series = "tt7777777"
	tests := []struct {
		Placer  testPlacer
		Path    string
		Want    []string
		WantNot []string
		NoStore bool
	}{{ // Test 0: The places are loading.
		Path: "/person?id=5", NoStore: true, Want: []string{"Heat"}, WantNot: []string{"filming place", "With a place"},
	}, { // Test 1: One title has a place.
		Placer: testPlacer{series: {testTitlePlace("Rome", "city", "it")}}, Path: "/person?id=5",
		Want: []string{"<title>Michael Mann filming locations · cinatlas</title>",
			"Filming locations of their films and series", "1 of the 2 titles they acted in or directed has a recorded filming place, across 1 place in 1 country.",
			`<span class="shelf-place"><a href="/place/rome">Rome</a></span>`, "With a place", ">Heat<"},
		WantNot: []string{"Where their titles were filmed most", "Mann filmed in"},
	}, { // Test 2: Only the titles with a place.
		Placer: testPlacer{series: {testTitlePlace("Rome", "city", "it")}}, Path: "/person?id=5&placed=1",
		Want: []string{"Night Shift", " checked"}, WantNot: []string{">Heat<"},
	}, { // Test 3: A title with two places.
		Placer: testPlacer{series: {testTitlePlace("Rome", "city", "it"), testTitlePlace("Oslo", "city", "no")}}, Path: "/person?id=5",
		Want: []string{"</a> and 1&nbsp;more</span>"},
	}, { // Test 4: No title has one.
		Placer: testPlacer{}, Path: "/person?id=5", Want: []string{noPersonPlaces}, WantNot: []string{"With a place"},
	}}
	for testNum, test := range tests {
		s := newTestServer(t)
		s.UseTitlePlacer(test.Placer)
		if _, err := s.tmdb.Learn(t.Context(), series); err != nil {
			t.Fatal(err)
		}
		rec := get(t, s.Routes(), test.Path, "Safari")
		if noStore := rec.Header().Get("Cache-Control") == "no-store"; rec.Code != http.StatusOK || noStore != test.NoStore {
			t.Errorf("test %d: status %d, no-store %v, want 200, %v", testNum, rec.Code, noStore, test.NoStore)
		}
		for _, want := range test.Want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("test %d: page lacks %q", testNum, want)
			}
		}
		for _, not := range test.WantNot {
			if strings.Contains(rec.Body.String(), not) {
				t.Errorf("test %d: page has %q", testNum, not)
			}
		}
	}
}

// TestPersonAddress checks a listed person has one address that the older ones
// lead to with their filters, and that no one else has one.
func TestPersonAddress(t *testing.T) {
	t.Parallel()
	const eastwood = "/people/190-clint-eastwood"
	if got := personPath(190); got != eastwood {
		t.Fatalf("personPath = %s, want %s", got, eastwood)
	}
	if got := personURL(190, url.Values{"sort": {"new"}, "decade": {"0"}}); got != eastwood+"?sort=new" {
		t.Errorf("personURL = %s", got)
	}
	routes := newTestServer(t).Routes()
	tests := []struct {
		Path         string
		WantStatus   int
		WantLocation string
	}{
		{Path: "/person?id=190", WantStatus: http.StatusMovedPermanently, WantLocation: eastwood},                             // Test 0: The old address.
		{Path: "/person?id=190&sort=new", WantStatus: http.StatusMovedPermanently, WantLocation: eastwood + "?sort=new"},      // Test 1: With a filter.
		{Path: "/people/190", WantStatus: http.StatusMovedPermanently, WantLocation: eastwood},                                // Test 2: No name.
		{Path: "/people/190-someone?placed=1", WantStatus: http.StatusMovedPermanently, WantLocation: eastwood + "?placed=1"}, // Test 3: A wrong name.
		{Path: "/people/5-michael-mann", WantStatus: http.StatusNotFound},                                                     // Test 4: Not listed.
		{Path: "/people/x", WantStatus: http.StatusNotFound},                                                                  // Test 5: No number.
		{Path: "/person?id=5", WantStatus: http.StatusOK},                                                                     // Test 6: Everyone else stays.
	}
	for testNum, test := range tests {
		rec := get(t, routes, test.Path, "Safari")
		if rec.Code != test.WantStatus || rec.Header().Get("Location") != test.WantLocation {
			t.Errorf("test %d: %d to %q, want %d to %q", testNum, rec.Code, rec.Header().Get("Location"), test.WantStatus, test.WantLocation)
		}
	}
	if rec := get(t, routes, eastwood, googlebot); rec.Code != http.StatusForbidden {
		t.Errorf("a crawler got %d, want 403 until people pages open", rec.Code)
	}
}

// TestListedPeople checks the embedded list is whole and gives everyone an
// address of their own.
func TestListedPeople(t *testing.T) {
	t.Parallel()
	const want = 1000
	if lines := strings.Count(peopleTSV, "\n"); lines != want || len(listedPeople()) != want {
		t.Errorf("people.tsv has %d lines and %d people, want %d of each", lines, len(listedPeople()), want)
	}
	for id, p := range listedPeople() {
		if path := p.path(); path != personPath(id) || strings.HasSuffix(path, "-") {
			t.Errorf("%s has the address %q", p.Name, path)
		}
	}
}

// TestPersonGuestPlace checks nothing is said of places when only a series the
// person was in for one episode has one, since its poster names it.
func TestPersonGuestPlace(t *testing.T) {
	t.Parallel()
	const series = "tt7777777"
	s := newTestServer(t)
	s.UseTitlePlacer(testPlacer{series: {testTitlePlace("Rome", "city", "it")}})
	if _, err := s.tmdb.Learn(t.Context(), series); err != nil {
		t.Fatal(err)
	}
	guest := model.Credit{TMDBID: 77, Kind: model.MediaTV, Title: "Night Shift", Out: true}
	film := model.Credit{TMDBID: 1, Kind: "movie", Title: "Heat", Out: true, Acted: true, Worked: true}
	tests := []struct {
		Credits []model.Credit
		Want    string
	}{
		{Credits: []model.Credit{film, guest}, Want: ""},      // Test 0: The guest part alone has a place.
		{Credits: []model.Credit{film}, Want: noPersonPlaces}, // Test 1: No place at all.
	}
	for testNum, test := range tests {
		var data pageData
		s.describePerson(httptest.NewRecorder(), &data, &model.Person{Name: "Someone", Credits: test.Credits})
		got := ""
		if data.PersonPlaces != nil {
			got = data.PersonPlaces.Line()
		}
		if got != test.Want {
			t.Errorf("test %d: line = %q, want %q", testNum, got, test.Want)
		}
	}
}
