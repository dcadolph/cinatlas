package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// austinFilms has films in Austin and nowhere else.
type austinFilms struct {
	fakeAtlas
}

// At answers for Austin's item id alone.
func (austinFilms) At(_ context.Context, place string, _ locate.AtQuery) (*locate.AtResult, error) {
	if place != austins[0].Item {
		return &locate.AtResult{}, nil
	}
	return &locate.AtResult{Total: 1, Counted: 1, Movies: []model.Movie{{TMDBID: 9, Title: "Slacker"}}}, nil
}

// unfilmed is a map that knows one town no film was shot in, and one state.
type unfilmed struct {
	testNear
}

// Landmark knows Muleshoe and Nowhereland, and takes any other name for
// Muleshoe, as the lookup's nearest guess does.
func (unfilmed) Landmark(_ context.Context, name string) (wikidata.Landmark, bool, error) {
	if name == "Nowhereland" {
		return wikidata.Landmark{Name: name, Wide: true}, true, nil
	}
	return wikidata.Landmark{Name: "Muleshoe, Texas", Lat: 34.2, Lon: -102.7}, true, nil
}

// TestPlaceNotes checks what a place no film was shot at answers: the likely
// spelling, what was shot near it, or that no such place is known.
func TestPlaceNotes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path       string
		Want       []string
		WantNone   []string
		WantStatus int
		Loading    bool
		Refused    error
	}{{ // Test 0: A slip of the keys is offered the place it nearly names.
		Path: "/place?q=Austen", WantStatus: http.StatusNotFound,
		Want:     []string{"We could not find a place called &#34;Austen&#34;.", `Did you mean <a href="/place/austin-texas">Austin, Texas</a>?`},
		WantNone: []string{"Shot near"},
	}, { // Test 1: A real place with no films shows what was shot around it.
		Path: "/place?q=Muleshoe", WantStatus: http.StatusOK,
		Want:     []string{"No films are recorded in Muleshoe, Texas itself.", "Shot near Muleshoe, Texas", "1 movie or series shot within 250 km. Only 1 is within 50 km"},
		WantNone: []string{"Did you mean"},
	}, { // Test 2: Without coordinates nothing is claimed of the land around it.
		Path: "/place?q=Muleshoe", WantStatus: http.StatusNotFound, Loading: true,
		Want: []string{"No films are recorded in Muleshoe, Texas."}, WantNone: []string{"Shot near", "within"},
	}, { // Test 3: A state is near nothing.
		Path: "/place?q=Nowhereland", WantStatus: http.StatusNotFound,
		Want: []string{"No films are recorded in Nowhereland."}, WantNone: []string{"Shot near"},
	}, { // Test 4: The lookup's guess at an unknown name is not an answer.
		Path: "/place?q=Zzyzxland", WantStatus: http.StatusNotFound,
		Want: []string{"We could not find a place called &#34;Zzyzxland&#34;."}, WantNone: []string{"Muleshoe", "Did you mean"},
	}, { // Test 5: A search for a place with films puts them first, under its full name.
		Path: "/search?q=Austin", WantStatus: http.StatusOK,
		Want:     []string{"Filmed in Austin, Texas", `href="/place/austin-texas"`, "Slacker", ">Search results for Austin</h1>"},
		WantNone: []string{"place-note"},
	}, { // Test 6: So does one whose name lookup was refused, from the site's own list.
		Path: "/search?q=Austin", WantStatus: http.StatusOK, Refused: errors.New("refused"),
		Want: []string{"Filmed in Austin, Texas", "Slacker"}, WantNone: []string{"place-note"},
	}, { // Test 7: A search that names a person says nothing of places.
		Path: "/search?q=Michael+Mann", WantStatus: http.StatusOK, WantNone: []string{"place-note", "Filmed in"},
	}, { // Test 8: A misspelled city in a search is offered beside the titles found.
		Path: "/search?q=Austenn", WantStatus: http.StatusOK,
		Want: []string{`Did you mean <a href="/place/austin-texas">Austin, Texas</a>?`, `data-section="Movies"`},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.locator = austinFilms{}
			s.UsePlaceAddresses(testAddresses{err: test.Refused})
			s.UseNear(unfilmed{testNear{km: []float64{10}, loading: test.Loading}})
			rec := httptest.NewRecorder()
			s.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
			if rec.Code != test.WantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.WantStatus)
			}
			for _, want := range test.Want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("body missing %s", want)
				}
			}
			for _, none := range test.WantNone {
				if strings.Contains(rec.Body.String(), none) {
					t.Errorf("body has %s", none)
				}
			}
		})
	}
}

// TestPlaceLeads checks when a place goes above the titles that share its
// name.
func TestPlaceLeads(t *testing.T) {
	t.Parallel()
	movie := func(title string, votes int) []model.Movie { return []model.Movie{{Title: title, Votes: votes}} }
	tests := []struct {
		Query  string
		Titles []model.Movie
		People []model.Person
		Films  int
		Want   bool
	}{
		{Query: "Boston", Films: 90, Titles: movie("The Boston Strangler", 5000), Want: true},               // Test 0: Titles that only hold the name.
		{Query: "Chicago", Films: 300, Titles: movie("Chicago", 3000)},                                      // Test 1: A well known film of the name.
		{Query: "London", Films: 900, Titles: movie("London", 300), Want: true},                             // Test 2: A little known one.
		{Query: "Potter", Films: 2, Titles: movie("Harry Potter", 28000)},                                   // Test 3: A place with few films.
		{Query: "Potter", Films: 2, Titles: movie("Potter Town", 4), Want: true},                            // Test 4: And nothing better known.
		{Query: "Jack London", Films: 9, People: []model.Person{{Name: "Jack London"}}},                     // Test 5: A person's full name.
		{Query: "London", Films: 900, People: []model.Person{{Name: "London", KnownVotes: 40}}, Want: true}, // Test 6: A little known performer.
		{Query: "Cher", Films: 9, People: []model.Person{{Name: "Cher", KnownVotes: 4000}}},                 // Test 7: A well known one.
		{Query: "Muleshoe"}, // Test 8: No place at all.
	}
	for testNum, test := range tests {
		data := pageData{SearchMovies: test.Titles, SearchPeople: test.People}
		if test.Films > 0 {
			data.PlaceHit = &placeHit{Films: test.Films}
		}
		if got := placeLeads(test.Query, &data); got != test.Want {
			t.Errorf("test %d: placeLeads(%q) = %v, want %v", testNum, test.Query, got, test.Want)
		}
	}
}

// TestRankSearch checks titles of one name go by votes, and a surname leads
// when its people are better known than the titles.
func TestRankSearch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Query           string
		Movies, Shows   []model.Movie
		People          []model.Person
		WantMovies      []int
		WantPeopleFirst bool
		WantShowsFirst  bool
	}{{ // Test 0: Titles of the name trade places, the rest stay put.
		Query:      "the avengers",
		Movies:     []model.Movie{{TMDBID: 1, Title: "The Avengers", Votes: 600}, {TMDBID: 2, Title: "Avengers: Endgame", Votes: 9}, {TMDBID: 3, Title: "The Avengers", Votes: 30000}},
		WantMovies: []int{3, 2, 1},
	}, { // Test 1: A better known series goes first.
		Query: "fargo", Movies: []model.Movie{{TMDBID: 1, Title: "Fargo", Votes: 10}}, Shows: []model.Movie{{Title: "Fargo", Votes: 20}},
		WantMovies: []int{1}, WantShowsFirst: true,
	}, { // Test 2: A surname better known than its titles.
		Query: "pascal", Movies: []model.Movie{{TMDBID: 1, Title: "Pascal", Votes: 3}},
		People: []model.Person{{Name: "Pedro Pascal", KnownVotes: 9000}}, WantMovies: []int{1}, WantPeopleFirst: true,
	}, { // Test 3: A character better known than the people.
		Query: "potter", Movies: []model.Movie{{TMDBID: 1, Title: "Harry Potter", Votes: 28000}},
		People: []model.Person{{Name: "Monica Potter", KnownVotes: 9000}}, WantMovies: []int{1},
	}, { // Test 4: A well known film of the surname.
		Query: "lincoln", Movies: []model.Movie{{TMDBID: 1, Title: "Lincoln", Votes: 5000}},
		People: []model.Person{{Name: "Andrew Lincoln", KnownVotes: 9000}}, WantMovies: []int{1},
	}, { // Test 5: A well known film goes ahead of one that only holds its name.
		Query:      "rocky",
		Movies:     []model.Movie{{TMDBID: 1, Title: "I Play Rocky"}, {TMDBID: 2, Title: "Rocky II", Votes: 6000}, {TMDBID: 3, Title: "Rocky", Votes: 8000}},
		WantMovies: []int{3, 1, 2},
	}, { // Test 6: A first name is no surname.
		Query: "pedro", People: []model.Person{{Name: "Pedro Pascal", KnownVotes: 9000}},
	}}
	for testNum, test := range tests {
		data := pageData{SearchMovies: test.Movies, SearchShows: test.Shows, SearchPeople: test.People}
		rankSearch(test.Query, &data)
		var got []int
		for _, m := range data.SearchMovies {
			got = append(got, m.TMDBID)
		}
		if diff := cmp.Diff(test.WantMovies, got); diff != "" {
			t.Errorf("test %d: movies (-want +got):\n%s", testNum, diff)
		}
		if data.PeopleFirst != test.WantPeopleFirst || data.ShowsFirst != test.WantShowsFirst {
			t.Errorf("test %d: people first %v, shows first %v", testNum, data.PeopleFirst, data.ShowsFirst)
		}
	}
}

// TestPlaceNameStates checks short names of cities and states are read in full.
func TestPlaceNameStates(t *testing.T) {
	t.Parallel()
	tests := []struct{ In, Want string }{
		{In: "nyc", Want: "New York City"},                      // Test 0: A city's nickname.
		{In: "Austin, TX", Want: "Austin, Texas"},               // Test 1: A state after a comma.
		{In: "austin,tx", Want: "austin, Texas"},                // Test 2: In small letters.
		{In: "Pittsburgh PA", Want: "Pittsburgh, Pennsylvania"}, // Test 3: Without the comma.
		{In: "Come in", Want: "Come in"},                        // Test 4: A word is no state.
		{In: "TX", Want: "TX"},                                  // Test 5: Initials alone.
		{In: " Paris ", Want: "Paris"},                          // Test 6: Nothing to change.
	}
	for testNum, test := range tests {
		if got := placeName(test.In); got != test.Want {
			t.Errorf("test %d: placeName(%q) = %q, want %q", testNum, test.In, got, test.Want)
		}
	}
}
