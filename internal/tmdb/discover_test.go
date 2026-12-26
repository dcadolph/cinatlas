package tmdb

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestDiscover checks result mapping, genre id resolution, and popularity.
func TestDiscover(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/discover/movie": `{"results":[
			{"id":1,"title":"Bluey: The Movie","release_date":"2027-01-01",
			 "popularity":80.5,"genre_ids":[16,35]},
			{"id":2,"title":"Paddington","release_date":"2014-11-28",
			 "popularity":60.1,"genre_ids":[35,99]}]}`,
		"/genre/movie/list": `{"genres":[{"id":16,"name":"Animation"},{"id":35,"name":"Comedy"}]}`,
		"/genre/tv/list":    `{"genres":[]}`,
	})
	got, err := newClient(t, srv).Discover(context.Background(), DiscoverQuery{CertificationLTE: "PG"})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	want := []model.Movie{{
		TMDBID: 1, Title: "Bluey: The Movie", Year: 2027, ReleaseDate: "2027-01-01",
		Popularity: 80.5, Genres: []string{"Animation", "Comedy"},
	}, {
		TMDBID: 2, Title: "Paddington", Year: 2014, ReleaseDate: "2014-11-28",
		Popularity: 60.1, Genres: []string{"Comedy"},
	}}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestDiscoverQueryParams checks the certification and page parameters reach the API.
func TestDiscoverQueryParams(t *testing.T) {
	t.Parallel()
	var query url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/discover/movie" {
			query = r.URL.Query()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	t.Cleanup(srv.Close)
	in := DiscoverQuery{CertificationLTE: "PG-13", Page: 3}
	if _, err := newClient(t, srv).Discover(context.Background(), in); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	for key, want := range map[string]string{
		"certification_country": "US",
		"certification.lte":     "PG-13",
		"page":                  "3",
		"include_adult":         "false",
		"sort_by":               "popularity.desc",
	} {
		if got := query.Get(key); got != want {
			t.Errorf("param %s = %q, want %q", key, got, want)
		}
	}
}

// TestDiscoverCastFilter checks that all-of cast joins with commas, any-of cast joins
// with pipes, and all-of wins when both are set.
func TestDiscoverCastFilter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantCast string
		In       DiscoverQuery
	}{{ // Test 0: All-of cast joins with commas.
		In: DiscoverQuery{WithCast: []int{1, 2}}, WantCast: "1,2",
	}, { // Test 1: Any-of cast joins with pipes.
		In: DiscoverQuery{WithAnyCast: []int{3, 4, 5}}, WantCast: "3|4|5",
	}, { // Test 2: All-of cast wins when both are set.
		In: DiscoverQuery{WithCast: []int{1}, WithAnyCast: []int{3}}, WantCast: "1",
	}, { // Test 3: No cast filter leaves the parameter out.
		In: DiscoverQuery{}, WantCast: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var query url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/discover/movie" {
					query = r.URL.Query()
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[]}`))
			}))
			t.Cleanup(srv.Close)
			if _, err := newClient(t, srv).Discover(context.Background(), test.In); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			if diff := cmp.Diff(test.WantCast, query.Get("with_cast")); diff != "" {
				t.Errorf("with_cast mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDiscoverAnyFilters checks that any-of crew and any-of genres join with pipes,
// all-of genres wins over any-of genres, and empty filters leave the parameters out.
func TestDiscoverAnyFilters(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantCrew   string
		WantGenres string
		In         DiscoverQuery
	}{{ // Test 0: Any-of crew joins with pipes.
		In: DiscoverQuery{WithAnyCrew: []int{7, 8}}, WantCrew: "7|8",
	}, { // Test 1: Any-of genres joins with pipes.
		In: DiscoverQuery{WithAnyGenres: []int{35, 16}}, WantGenres: "35|16",
	}, { // Test 2: All-of genres wins when both are set.
		In: DiscoverQuery{WithGenres: []int{18}, WithAnyGenres: []int{35}}, WantGenres: "18",
	}, { // Test 3: Crew and cast filters ride together.
		In:       DiscoverQuery{WithAnyCast: []int{1}, WithAnyCrew: []int{2}, WithAnyGenres: []int{3}},
		WantCrew: "2", WantGenres: "3",
	}, { // Test 4: No filters leave the parameters out.
		In: DiscoverQuery{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var query url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/discover/movie" {
					query = r.URL.Query()
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[]}`))
			}))
			t.Cleanup(srv.Close)
			if _, err := newClient(t, srv).Discover(context.Background(), test.In); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			if diff := cmp.Diff(test.WantCrew, query.Get("with_crew")); diff != "" {
				t.Errorf("with_crew mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantGenres, query.Get("with_genres")); diff != "" {
				t.Errorf("with_genres mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMovieGenreIDs checks genre names resolve to ids case insensitively, in the
// order given, skipping unknown names, and that a failed list fetch yields nil.
func TestMovieGenreIDs(t *testing.T) {
	t.Parallel()
	list := `{"genres":[{"id":35,"name":"Comedy"},{"id":16,"name":"Animation"},` +
		`{"id":878,"name":"Science Fiction"}]}`
	tests := []struct {
		WantIDs []int
		Routes  map[string]string
		In      []string
	}{{ // Test 0: Names resolve in the order given, case insensitive.
		Routes: map[string]string{"/genre/movie/list": list},
		In:     []string{"science fiction", "Comedy"}, WantIDs: []int{878, 35},
	}, { // Test 1: Unknown names are skipped.
		Routes: map[string]string{"/genre/movie/list": list},
		In:     []string{"Kids", "Animation"}, WantIDs: []int{16},
	}, { // Test 2: No names means no lookup.
		Routes: map[string]string{}, In: nil, WantIDs: nil,
	}, { // Test 3: A failed list fetch yields nil.
		Routes: map[string]string{}, In: []string{"Comedy"}, WantIDs: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := newServer(t, test.Routes)
			got := newClient(t, srv).MovieGenreIDs(context.Background(), test.In)
			if diff := cmp.Diff(test.WantIDs, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMovieDirectors checks every credited director is kept once, in credit order,
// and other crew jobs are ignored.
func TestMovieDirectors(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/movie/2": `{"id":2,"title":"Co-Directed","credits":{"crew":[` +
			`{"id":30,"name":"First","job":"Director"},{"id":31,"name":"Writer","job":"Screenplay"},` +
			`{"id":32,"name":"Second","job":"Director"},{"id":30,"name":"First","job":"Director"}]}}`,
	})
	got, err := newClient(t, srv).Movie(context.Background(), 2)
	if err != nil {
		t.Fatalf("Movie: %v", err)
	}
	if diff := cmp.Diff([]model.Person{{TMDBID: 30, Name: "First"}, {TMDBID: 32, Name: "Second"}}, got.Directors); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestCertification checks US selection, empty-entry skipping, and the missing case.
func TestCertification(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantCert string
		Body     string
	}{{ // Test 0: The first non-empty US certification wins.
		Body: `{"results":[
			{"iso_3166_1":"DE","release_dates":[{"certification":"12"}]},
			{"iso_3166_1":"US","release_dates":[{"certification":""},{"certification":"PG"}]}]}`,
		WantCert: "PG",
	}, { // Test 1: No US entry yields empty.
		Body:     `{"results":[{"iso_3166_1":"FR","release_dates":[{"certification":"U"}]}]}`,
		WantCert: "",
	}, { // Test 2: A US entry with only blank certifications yields empty.
		Body:     `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":""}]}]}`,
		WantCert: "",
	}, { // Test 3: A rating wins over an NR listed before it.
		Body: `{"results":[{"iso_3166_1":"US","release_dates":[
			{"certification":"NR","type":3},{"certification":"R","type":4}]}]}`,
		WantCert: "R",
	}, { // Test 4: The theatrical rating wins over a limited and a disc one.
		Body: `{"results":[{"iso_3166_1":"US","release_dates":[
			{"certification":"PG","type":5},{"certification":"NC-17","type":2},{"certification":"R","type":3}]}]}`,
		WantCert: "R",
	}, { // Test 5: The limited rating wins over a disc one.
		Body: `{"results":[{"iso_3166_1":"US","release_dates":[
			{"certification":"PG","type":5},{"certification":"R","type":2}]}]}`,
		WantCert: "R",
	}, { // Test 6: NR stays when no release was rated.
		Body: `{"results":[{"iso_3166_1":"US","release_dates":[
			{"certification":"","type":3},{"certification":"NR","type":4}]}]}`,
		WantCert: "NR",
	}, { // Test 7: A label with stray spaces is still a rating.
		Body: `{"results":[{"iso_3166_1":"US","release_dates":[
			{"certification":"NR","type":3},{"certification":" PG-13 ","type":3}]}]}`,
		WantCert: "PG-13",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := newServer(t, map[string]string{"/movie/7/release_dates": test.Body})
			got, err := newClient(t, srv).Certification(context.Background(), 7)
			if err != nil {
				t.Fatalf("Certification: %v", err)
			}
			if got != test.WantCert {
				t.Errorf("got %q, want %q", got, test.WantCert)
			}
		})
	}
}

// TestDiscoverCertificationGTE checks the floor parameter reaches the API with
// its country and without a stray ceiling.
func TestDiscoverCertificationGTE(t *testing.T) {
	t.Parallel()
	var query url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/discover/movie" {
			query = r.URL.Query()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	t.Cleanup(srv.Close)
	if _, err := newClient(t, srv).Discover(context.Background(), DiscoverQuery{CertificationGTE: "NC-17"}); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if got := query.Get("certification_country"); got != "US" {
		t.Errorf("certification_country = %q, want US", got)
	}
	if got := query.Get("certification.gte"); got != "NC-17" {
		t.Errorf("certification.gte = %q, want NC-17", got)
	}
	if got := query.Get("certification.lte"); got != "" {
		t.Errorf("certification.lte = %q, want empty", got)
	}
}

// TestMovieThemes checks the one-call bundle: lowercased keywords, the US
// certification, the IMDB id, the vote count, and the adult flag.
func TestMovieThemes(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/movie/9": `{"id":9,"imdb_id":"tt0103772","vote_count":4200,"adult":true,
			"keywords":{"keywords":[{"id":1,"name":"Eroticism"},{"id":2,"name":"Female Nudity"}]},
			"release_dates":{"results":[
				{"iso_3166_1":"DE","release_dates":[{"certification":"16"}]},
				{"iso_3166_1":"US","release_dates":[{"certification":""},{"certification":"R"}]}]}}`,
	})
	got, err := newClient(t, srv).MovieThemes(context.Background(), 9)
	if err != nil {
		t.Fatalf("MovieThemes: %v", err)
	}
	want := Themes{
		Keywords:      []string{"eroticism", "female nudity"},
		Certification: "R",
		IMDBID:        "tt0103772",
		Votes:         4200,
		Adult:         true,
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestKeyword checks match decoding in relevance order.
func TestKeyword(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/search/keyword": `{"results":[{"id":9999,"name":"heist gone wrong"},{"id":5,"name":"heist"}]}`,
	})
	got, err := newClient(t, srv).Keyword(context.Background(), "heist")
	if err != nil {
		t.Fatalf("Keyword: %v", err)
	}
	want := []KeywordMatch{{ID: 9999, Name: "heist gone wrong"}, {ID: 5, Name: "heist"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestKeywordIDs checks a term finds the tags that say it, the exact one
// first, and never a tag that only starts alike.
func TestKeywordIDs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Term    string
		Matches []KeywordMatch
		Want    []int
	}{{ // Test 0: Spaces and hyphens do not matter.
		Term:    "feel-good",
		Matches: []KeywordMatch{{ID: 1, Name: "feel good"}, {ID: 2, Name: "feel good music"}, {ID: 3, Name: "feelgood"}},
		Want:    []int{1, 3},
	}, { // Test 1: The exact name comes first.
		Term:    "coming of age",
		Matches: []KeywordMatch{{ID: 1, Name: "Coming-of-Age"}, {ID: 2, Name: "Coming of Age"}},
		Want:    []int{2, 1},
	}, { // Test 2: Suggestions that say something else.
		Term:    "disturbing",
		Matches: []KeywordMatch{{ID: 1, Name: "disturbing currents"}, {ID: 2, Name: "disturbia"}},
	}, { // Test 3: Nothing suggested.
		Term: "heist",
	}}
	for testNum, test := range tests {
		if diff := cmp.Diff(test.Want, KeywordIDs(test.Matches, test.Term)); diff != "" {
			t.Errorf("test %d: ids mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}
