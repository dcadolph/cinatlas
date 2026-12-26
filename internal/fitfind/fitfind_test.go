package fitfind

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/family"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// newFinder builds a Finder against a backend serving the given routes.
func newFinder(t *testing.T, routes map[string]string) *Finder {
	t.Helper()
	mux := http.NewServeMux()
	for path, body := range routes {
		b := body
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(b))
		})
	}
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	return New(client, nil, logutil.New("error"))
}

// TestFindRanksAndFilters checks that failing films are excluded and passing films
// rank by subscription coverage.
func TestFindRanksAndFilters(t *testing.T) {
	t.Parallel()
	finder := newFinder(t, map[string]string{
		"/discover/movie": `{"results":[
			{"id":1,"title":"Popular Film","release_date":"2020-01-01","popularity":90},
			{"id":2,"title":"Streamable Film","release_date":"2021-01-01","popularity":10},
			{"id":3,"title":"Harsh Film","release_date":"2022-01-01","popularity":99}]}`,
		"/genre/movie/list":      `{"genres":[]}`,
		"/genre/tv/list":         `{"genres":[]}`,
		"/movie/1/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/2/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"G"}]}]}`,
		"/movie/3/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}`,
		"/movie/1":               `{"id":1,"title":"Popular Film"}`,
		"/movie/2":               `{"id":2,"title":"Streamable Film"}`,
		"/movie/2/watch/providers": `{"id":2,"results":{"US":{
			"flatrate":[{"provider_name":"Netflix"}]}}}`,
		"/movie/3": `{"id":3,"title":"Harsh Film"}`,
	})
	profile := family.Profile{Members: []family.Member{{Name: "Sam", Ceiling: "PG"}}}
	found, err := finder.Find(context.Background(), profile, Viewer{Services: []string{"netflix"}})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if found.Excluded != 1 {
		t.Errorf("excluded = %d, want 1", found.Excluded)
	}
	titles := make([]string, 0, len(found.Fits))
	for _, r := range found.Fits {
		titles = append(titles, r.Movie.Title)
	}
	// Streamable Film ranks first: a subscription hit beats higher popularity.
	want := []string{"Streamable Film", "Popular Film"}
	if diff := cmp.Diff(want, titles); diff != "" {
		t.Errorf("order mismatch (-want +got):\n%s", diff)
	}
}

// TestFindRegion checks subscription ranking follows the viewer's country, not
// the client's default.
func TestFindRegion(t *testing.T) {
	t.Parallel()
	routes := map[string]string{
		"/discover/movie": `{"results":[
			{"id":1,"title":"British Stream","release_date":"2020-01-01","popularity":10},
			{"id":2,"title":"American Stream","release_date":"2021-01-01","popularity":20}]}`,
		"/genre/movie/list":      `{"genres":[]}`,
		"/genre/tv/list":         `{"genres":[]}`,
		"/movie/1/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"G"}]}]}`,
		"/movie/2/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"G"}]}]}`,
		"/movie/1":               `{"id":1,"title":"British Stream"}`,
		"/movie/2":               `{"id":2,"title":"American Stream"}`,
		"/movie/1/watch/providers": `{"id":1,"results":{"GB":{
			"flatrate":[{"provider_name":"Netflix"}]}}}`,
		"/movie/2/watch/providers": `{"id":2,"results":{"US":{
			"flatrate":[{"provider_name":"Netflix"}]}}}`,
	}
	tests := []struct {
		Region     string
		WantResult []string
	}{{ // Test 0: Default country ranks the US stream first.
		Region: "", WantResult: []string{"American Stream", "British Stream"},
	}, { // Test 1: The default named outright behaves the same.
		Region: "US", WantResult: []string{"American Stream", "British Stream"},
	}, { // Test 2: Another country ranks its own stream first.
		Region: "GB", WantResult: []string{"British Stream", "American Stream"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			finder := newFinder(t, routes)
			profile := family.Profile{Members: []family.Member{{Name: "Sam", Ceiling: "PG"}}}
			viewer := Viewer{Services: []string{"netflix"}, Region: test.Region}
			found, err := finder.Find(context.Background(), profile, viewer)
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			titles := make([]string, 0, len(found.Fits))
			for _, r := range found.Fits {
				titles = append(titles, r.Movie.Title)
			}
			if diff := cmp.Diff(test.WantResult, titles); diff != "" {
				t.Errorf("order mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFindDiscoverError checks a failing first discover page surfaces the error.
func TestFindDiscoverError(t *testing.T) {
	t.Parallel()
	finder := newFinder(t, map[string]string{})
	profile := family.Profile{Members: []family.Member{{Name: "Sam", Ceiling: "PG"}}}
	if _, err := finder.Find(context.Background(), profile, Viewer{}); !errors.Is(err, tmdb.ErrNotFound) {
		t.Errorf("got error %v, want tmdb.ErrNotFound", err)
	}
}

// TestFindFavorites checks that favorites' films join the candidates, a favorite in
// the cast lifts a film above more popular ones, and a soft veto still outranks it.
func TestFindFavorites(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("page") != "":
			_, _ = w.Write([]byte(`{"results":[]}`))
		case r.URL.Query().Get("with_cast") == "31|32":
			_, _ = w.Write([]byte(`{"results":[
				{"id":4,"title":"Fave Film","release_date":"2019-01-01","popularity":5,"genre_ids":[35]},
				{"id":5,"title":"Scary Fave","release_date":"2018-01-01","popularity":95,"genre_ids":[27]}]}`))
		default:
			_, _ = w.Write([]byte(`{"results":[
				{"id":1,"title":"Popular Film","release_date":"2020-01-01","popularity":90,"genre_ids":[35]},
				{"id":4,"title":"Fave Film","release_date":"2019-01-01","popularity":5,"genre_ids":[35]}]}`))
		}
	})
	routes := map[string]string{
		"/genre/movie/list":      `{"genres":[{"id":35,"name":"Comedy"},{"id":27,"name":"Horror"}]}`,
		"/genre/tv/list":         `{"genres":[]}`,
		"/movie/1/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/4/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/5/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/1":               `{"id":1,"title":"Popular Film","credits":{"cast":[{"id":7,"name":"Someone"}]}}`,
		"/movie/4":               `{"id":4,"title":"Fave Film","credits":{"cast":[{"id":31,"name":"Tom Hanks"}]}}`,
		"/movie/5":               `{"id":5,"title":"Scary Fave","credits":{"cast":[{"id":32,"name":"Meg Ryan"}]}}`,
	}
	for path, body := range routes {
		b := body
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(b)) })
	}
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	finder := New(client, nil, logutil.New("error"))
	profile := family.Profile{Members: []family.Member{
		{Name: "Sam", Favorites: []family.Favorite{{ID: 31, Name: "Tom Hanks"}, {ID: 32, Name: "Meg Ryan"}}},
		{Name: "Alex", SoftVetoes: []string{"Horror"}, Favorites: []family.Favorite{{ID: 31, Name: "Tom Hanks"}}},
	}}
	found, err := finder.Find(context.Background(), profile, Viewer{})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	type row struct {
		Title   string
		Boost   int
		Penalty int
		Favored []string
	}
	got := make([]row, 0, len(found.Fits))
	for _, r := range found.Fits {
		got = append(got, row{Title: r.Movie.Title, Boost: r.Boost, Penalty: r.Penalty, Favored: r.Favored})
	}
	want := []row{
		{Title: "Fave Film", Boost: 2, Favored: []string{"Tom Hanks for Sam", "Tom Hanks for Alex"}},
		{Title: "Popular Film"},
		{Title: "Scary Fave", Boost: 1, Penalty: 1, Favored: []string{"Meg Ryan for Sam"}},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestFindFavoriteDirectorsAndGenres checks that films by favorite directors and in
// liked genres join the candidates and rank above more popular films, that a favorite
// director outranks a more popular liked genre, and that a soft veto still outranks a
// favorite director.
func TestFindFavoriteDirectorsAndGenres(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("page") != "":
			_, _ = w.Write([]byte(`{"results":[]}`))
		case q.Get("with_crew") == "70":
			_, _ = w.Write([]byte(`{"results":[
				{"id":6,"title":"Director Film","release_date":"2019-01-01","popularity":3,"genre_ids":[18]},
				{"id":7,"title":"Scary Director Film","release_date":"2018-01-01","popularity":80,"genre_ids":[27]}]}`))
		case q.Get("with_genres") == "16":
			_, _ = w.Write([]byte(`{"results":[
				{"id":8,"title":"Cartoon","release_date":"2017-01-01","popularity":50,"genre_ids":[16]}]}`))
		default:
			_, _ = w.Write([]byte(`{"results":[
				{"id":1,"title":"Popular Film","release_date":"2020-01-01","popularity":90,"genre_ids":[18]}]}`))
		}
	})
	routes := map[string]string{
		"/genre/movie/list": `{"genres":[{"id":16,"name":"Animation"},{"id":18,"name":"Drama"},` +
			`{"id":27,"name":"Horror"}]}`,
		"/genre/tv/list":         `{"genres":[]}`,
		"/movie/1/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/6/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/7/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/8/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"G"}]}]}`,
		"/movie/1": `{"id":1,"title":"Popular Film",` +
			`"credits":{"crew":[{"id":99,"name":"Other","job":"Director"}]}}`,
		"/movie/6": `{"id":6,"title":"Director Film",` +
			`"credits":{"crew":[{"id":70,"name":"Greta Gerwig","job":"Director"}]}}`,
		"/movie/7": `{"id":7,"title":"Scary Director Film",` +
			`"credits":{"crew":[{"id":70,"name":"Greta Gerwig","job":"Director"}]}}`,
		"/movie/8": `{"id":8,"title":"Cartoon"}`,
	}
	for path, body := range routes {
		b := body
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(b)) })
	}
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	finder := New(client, nil, logutil.New("error"))
	profile := family.Profile{Members: []family.Member{
		{Name: "Sam", Directors: []family.Favorite{{ID: 70, Name: "Greta Gerwig"}}, Genres: []string{"Animation"}},
		{Name: "Alex", SoftVetoes: []string{"Horror"}},
	}}
	found, err := finder.Find(context.Background(), profile, Viewer{})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	type row struct {
		Title      string
		Boost      int
		GenreBoost int
		Penalty    int
		Favored    []string
	}
	got := make([]row, 0, len(found.Fits))
	for _, r := range found.Fits {
		got = append(got, row{Title: r.Movie.Title, Boost: r.Boost, GenreBoost: r.GenreBoost,
			Penalty: r.Penalty, Favored: r.Favored})
	}
	want := []row{
		{Title: "Director Film", Boost: 1, Favored: []string{"Greta Gerwig (director) for Sam"}},
		{Title: "Cartoon", GenreBoost: 1, Favored: []string{"Animation for Sam"}},
		{Title: "Popular Film"},
		{Title: "Scary Director Film", Boost: 1, Penalty: 1, Favored: []string{"Greta Gerwig (director) for Sam"}},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestFindTriggerLookups checks content triggers are looked up only when some member
// has a hard veto, since nothing else reads them.
func TestFindTriggerLookups(t *testing.T) {
	t.Parallel()
	routes := map[string]string{
		"/discover/movie": `{"results":[
			{"id":1,"title":"Gentle Film","release_date":"2020-01-01","popularity":10}]}`,
		"/genre/movie/list":      `{"genres":[]}`,
		"/genre/tv/list":         `{"genres":[]}`,
		"/movie/1/release_dates": `{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`,
		"/movie/1":               `{"id":1,"title":"Gentle Film"}`,
	}
	tests := []struct {
		WantCalls int32
		Member    family.Member
	}{{ // Test 0: No hard vetoes skips the lookup.
		Member: family.Member{Name: "Sam", Ceiling: "PG", SoftVetoes: []string{"Horror"}}, WantCalls: 0,
	}, { // Test 1: A hard veto looks the film up.
		Member: family.Member{Name: "Sam", HardVetoes: []string{"animal-death"}}, WantCalls: 1,
	}, { // Test 2: A film over the ceiling fails without a lookup.
		Member: family.Member{Name: "Sam", Ceiling: "G", HardVetoes: []string{"animal-death"}}, WantCalls: 0,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			source := ddd.TriggerSourceFunc(func(context.Context, ddd.Film) (map[string]family.Trigger, error) {
				calls.Add(1)
				return map[string]family.Trigger{"animal-death": family.TriggerNo}, nil
			})
			finder := newFinder(t, routes)
			finder.triggers = source
			profile := family.Profile{Members: []family.Member{test.Member}}
			if _, err := finder.Find(context.Background(), profile, Viewer{}); err != nil {
				t.Fatalf("Find: %v", err)
			}
			if diff := cmp.Diff(test.WantCalls, calls.Load()); diff != "" {
				t.Errorf("calls mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFindRatingUnchecked checks a film whose rating could not be looked up
// says so, rather than that it has none.
func TestFindRatingUnchecked(t *testing.T) {
	t.Parallel()
	finder := newFinder(t, map[string]string{
		"/discover/movie":   `{"results":[{"id":1,"title":"Gentle Film","release_date":"2020-01-01"}]}`,
		"/genre/movie/list": `{"genres":[]}`,
		"/genre/tv/list":    `{"genres":[]}`,
		"/movie/1":          `{"id":1,"title":"Gentle Film"}`,
	})
	profile := family.Profile{Members: []family.Member{{Name: "Sam", Ceiling: "PG"}}}
	found, err := finder.Find(context.Background(), profile, Viewer{})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	got := found.Unchecked
	if len(found.Fits) != 0 || len(got) != 1 || !got[0].RatingUnchecked {
		t.Fatalf("results = %+v, want one with its rating unchecked", got)
	}
	if diff := cmp.Diff([]string{family.RatingUnchecked}, got[0].Unverified); diff != "" {
		t.Errorf("unverified mismatch (-want +got):\n%s", diff)
	}
}
