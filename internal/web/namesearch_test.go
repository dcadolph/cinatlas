package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// TestFoldName checks names fold to lowercase, accent-free words.
func TestFoldName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: Case and spacing.
		In: "  Blake   LIVELY ", WantResult: "blake lively",
	}, { // Test 1: Accents drop.
		In: "Penélope Cruz", WantResult: "penelope cruz",
	}, { // Test 2: Hyphens and periods read as spaces.
		In: "Jean-Claude Van Damme Jr.", WantResult: "jean claude van damme jr",
	}, { // Test 3: Empty stays empty.
		In: "", WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, foldName(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNamedPeople checks which search people a query names outright.
func TestNamedPeople(t *testing.T) {
	t.Parallel()
	people := []model.Person{
		{TMDBID: 1, Name: "Blake Lively"}, {TMDBID: 2, Name: "Ryan Reynolds"},
		{TMDBID: 3, Name: "Chris Evans"}, {TMDBID: 4, Name: "Chris Pratt"},
		{TMDBID: 5, Name: "Chris Hemsworth"}, {TMDBID: 6, Name: "Chris Pine"},
		{TMDBID: 7, Name: "Penélope Cruz"}, {TMDBID: 8, Name: "Robyn Lively"},
	}
	tests := []struct {
		Query       string
		PeopleFirst bool
		WantIDs     []int
	}{{ // Test 0: A full name names one person.
		Query: "blake lively", WantIDs: []int{1},
	}, { // Test 1: A full name beats people who share a word with it.
		Query: "Blake Lively", PeopleFirst: true, WantIDs: []int{1},
	}, { // Test 2: A surname alone names everyone who carries it when people lead.
		Query: "lively", PeopleFirst: true, WantIDs: []int{1, 8},
	}, { // Test 3: A shared first name stops at three people.
		Query: "chris", PeopleFirst: true, WantIDs: []int{3, 4, 5},
	}, { // Test 4: Accents typed or not still match.
		Query: "penelope cruz", WantIDs: []int{7},
	}, { // Test 5: A title names nobody.
		Query: "heat", PeopleFirst: true, WantIDs: nil,
	}, { // Test 6: Part of a word is not a name.
		Query: "bla", PeopleFirst: true, WantIDs: nil,
	}, { // Test 7: Blank names nobody.
		Query: "  ", PeopleFirst: true, WantIDs: nil,
	}, { // Test 8: A partial name names nobody when a title led the search.
		Query: "lively", WantIDs: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []int
			for _, p := range namedPeople(test.Query, people, test.PeopleFirst) {
				got = append(got, p.TMDBID)
			}
			if diff := cmp.Diff(test.WantIDs, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFilmRow checks a person's row keeps films and shows, one card each,
// best known first then newest, drops appearances as themselves and talk,
// news, and reality shows, and names roles only for people who act and direct.
func TestFilmRow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Credits      []model.Credit
		WantTitles   []string
		WantRoles    []string
		WantDoesBoth bool
	}{{ // Test 0: Most votes first, a tie goes to the newer title, shows stay.
		Credits: []model.Credit{
			{TMDBID: 1, Kind: "movie", Title: "Old Hit", Year: 2000, Votes: 900, Acting: true},
			{TMDBID: 2, Kind: "movie", Title: "Small", Year: 2010, Votes: 10, Acting: true},
			{TMDBID: 3, Kind: "tv", Title: "Show", Year: 2008, Votes: 5000, Acting: true, Genres: []string{"Drama"}},
			{TMDBID: 4, Kind: "movie", Title: "New Hit", Year: 2020, Votes: 900, Acting: true},
		},
		WantTitles: []string{"Show", "New Hit", "Old Hit", "Small"},
		WantRoles:  []string{"Actor", "Actor", "Actor", "Actor"},
	}, { // Test 1: Appearances as themselves and talk, news, and reality shows drop.
		Credits: []model.Credit{
			{TMDBID: 1, Kind: "movie", Title: "Real Role", Year: 2010, Votes: 100, Acting: true},
			{TMDBID: 2, Kind: "tv", Title: "Late Show", Votes: 9000, Acting: true, Character: "Guest", Genres: []string{"Talk"}},
			{TMDBID: 3, Kind: "tv", Title: "Nightly News", Votes: 8000, Acting: true, Genres: []string{"News"}},
			{TMDBID: 4, Kind: "tv", Title: "Island Love", Votes: 7000, Acting: true, Genres: []string{"Reality"}},
			{TMDBID: 5, Kind: "movie", Title: "The Doc", Votes: 6000, Acting: true, Character: "Herself"},
			{TMDBID: 6, Kind: "tv", Title: "Awards Night", Votes: 5000, Acting: true, Character: "Self - Presenter"},
		},
		WantTitles: []string{"Real Role"},
		WantRoles:  []string{"Actor"},
	}, { // Test 2: A film and a show sharing an id stay two cards.
		Credits: []model.Credit{
			{TMDBID: 7, Kind: "movie", Title: "Seven Film", Votes: 20, Acting: true},
			{TMDBID: 7, Kind: "tv", Title: "Seven Show", Votes: 10, Acting: true},
		},
		WantTitles: []string{"Seven Film", "Seven Show"},
		WantRoles:  []string{"Actor", "Actor"},
	}, { // Test 3: Acting and directing the same film is one card naming both.
		Credits: []model.Credit{
			{TMDBID: 1, Kind: "movie", Title: "Both", Year: 2015, Votes: 50, Acting: true},
			{TMDBID: 1, Kind: "movie", Title: "Both", Year: 2015, Votes: 50, Crew: true, Job: "Director"},
			{TMDBID: 2, Kind: "movie", Title: "Behind", Year: 2018, Votes: 40, Crew: true, Job: "Director"},
		},
		WantTitles:   []string{"Both", "Behind"},
		WantRoles:    []string{"Actor, director", "Director"},
		WantDoesBoth: true,
	}, { // Test 4: An actor who only produces does not get role labels.
		Credits: []model.Credit{
			{TMDBID: 1, Kind: "movie", Title: "Starred", Year: 2015, Votes: 50, Acting: true},
			{TMDBID: 2, Kind: "movie", Title: "Produced", Year: 2024, Votes: 40, Crew: true, Job: "Producer"},
		},
		WantTitles: []string{"Starred", "Produced"},
		WantRoles:  []string{"Actor", "Producer"},
	}, { // Test 5: Only appearances gives an empty row.
		Credits: []model.Credit{{TMDBID: 3, Kind: "tv", Title: "Show", Acting: true, Character: "Himself"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			cards, both := filmRow(test.Credits)
			var titles, roles []string
			for _, c := range cards {
				titles = append(titles, c.Title)
				roles = append(roles, c.Role)
			}
			if diff := cmp.Diff(test.WantTitles, titles, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("titles mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantRoles, roles, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("roles mismatch (-want +got):\n%s", diff)
			}
			if both != test.WantDoesBoth {
				t.Errorf("does both = %v, want %v", both, test.WantDoesBoth)
			}
		})
	}
}

// TestFilmRowCaps checks a long filmography stops at maxPersonFilms.
func TestFilmRowCaps(t *testing.T) {
	t.Parallel()
	credits := make([]model.Credit, maxPersonFilms+5)
	for i := range credits {
		credits[i] = model.Credit{TMDBID: i + 1, Kind: "movie", Title: fmt.Sprint(i), Votes: i, Acting: true}
	}
	cards, _ := filmRow(credits)
	if diff := cmp.Diff(maxPersonFilms, len(cards)); diff != "" {
		t.Errorf("row length mismatch (-want +got):\n%s", diff)
	}
}

// TestSearchShowsPersonFilms checks a search for a person's name puts their
// films under their card and the title matches below under their name, and a
// title search keeps the old layout.
func TestSearchShowsPersonFilms(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path        string
		WantPresent []string
		WantAbsent  []string
		WantRowIn   []string
	}{{ // Test 0: A name search shows the person's film row.
		Path: "/search?q=michael+mann",
		WantPresent: []string{
			`class="search-section person-hit"`, `class="rail"`, `href="/movie?id=1"`,
			"All Michael Mann films", `data-section="Titles with Michael Mann"`,
		},
		WantAbsent: []string{`data-section="people"`, "’s films"},
		WantRowIn:  []string{"/movie?id=1", "/tv?id=77"},
	}, { // Test 1: A title search keeps the plain shelves.
		Path:        "/search?q=heat",
		WantPresent: []string{`data-section="Movies"`, `data-section="people"`},
		WantAbsent:  []string{`class="rail"`, "Titles with"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			newTestServer(t).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			body := rec.Body.String()
			for _, want := range test.WantPresent {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %s", want)
				}
			}
			for _, absent := range test.WantAbsent {
				if strings.Contains(body, absent) {
					t.Errorf("body has %s", absent)
				}
			}
			_, row, _ := strings.Cut(body, `class="rail"`)
			row, _, _ = strings.Cut(row, "</section>")
			for _, in := range test.WantRowIn {
				if !strings.Contains(row, in) {
					t.Errorf("row missing %s", in)
				}
			}
		})
	}
}

// TestSearchPersonOnly checks a name search whose only result is that person
// still renders their row instead of reporting nothing found.
func TestSearchPersonOnly(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/multi", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"media_type":"person","id":5,"name":"Michael Mann"}]}`))
	})
	mux.HandleFunc("/person/5", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":5,"name":"Michael Mann","combined_credits":{"cast":[],` +
			`"crew":[{"id":1,"media_type":"movie","title":"Heat","job":"Director",` +
			`"release_date":"1995-12-15","vote_count":7000}]}}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	server, err := New(client, noPlaces{}, nil, logutil.New("error"))
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	rec := httptest.NewRecorder()
	server.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/search?q=michael+mann", nil))
	if diff := cmp.Diff(http.StatusOK, rec.Code); diff != "" {
		t.Fatalf("status mismatch (-want +got):\n%s", diff)
	}
	if body := rec.Body.String(); !strings.Contains(body, "All Michael Mann films") {
		t.Errorf("body missing the person's row")
	}
}

// noPlaces is a test atlas that finds no films shot anywhere, so a search
// page holds only what the title and name search found.
type noPlaces struct {
	fakeAtlas
}

// At reports no films shot at any place.
func (noPlaces) At(context.Context, string, locate.AtQuery) (*locate.AtResult, error) {
	return &locate.AtResult{}, nil
}
