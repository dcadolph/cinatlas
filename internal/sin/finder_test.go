package sin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// newBackend serves a fake TMDB: keyword search with an exact and a noisy
// match, one discover page of three candidates, and per-film themes. It
// records the discover query for assertions.
func newBackend(t *testing.T, discoverQuery *url.Values) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, r *http.Request) {
		var body string
		switch r.URL.Query().Get("query") {
		case "eroticism":
			body = `{"results":[{"id":501,"name":"eroticism"}]}`
		case "sex scene":
			// The exact name ranks second; resolution must still pick it.
			body = `{"results":[{"id":9999,"name":"sex scene gone wrong"},{"id":502,"name":"sex scene"}]}`
		default:
			body = `{"results":[]}`
		}
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		if discoverQuery != nil {
			*discoverQuery = r.URL.Query()
		}
		_, _ = w.Write([]byte(`{"results":[
			{"id":31,"title":"Basic Instinct","release_date":"1992-03-20","popularity":80},
			{"id":32,"title":"Beach Landing","release_date":"1998-07-24","popularity":95},
			{"id":33,"title":"Quiet Affair","release_date":"2019-11-06","popularity":40}]}`))
	})
	mux.HandleFunc("/movie/31", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":31,"imdb_id":"tt0103772","vote_count":5000,
			"keywords":{"keywords":[{"name":"Eroticism"},{"name":"Female Nudity"},{"name":"Seduction"}]},
			"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}}`))
	})
	mux.HandleFunc("/movie/32", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":32,"imdb_id":"tt0120815","vote_count":9000,
			"keywords":{"keywords":[{"name":"World War II"},{"name":"Normandy"}]},
			"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}}`))
	})
	mux.HandleFunc("/movie/33", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":33,"imdb_id":"tt7653254","vote_count":800,
			"keywords":{"keywords":[{"name":"Adultery"},{"name":"Divorce"}]},
			"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}}`))
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	return backend
}

// newFinder returns a Finder against the backend.
func newFinder(t *testing.T, backend *httptest.Server) *Finder {
	t.Helper()
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	return New(client, logutil.New("error"))
}

// TestFindCullsAndRanks checks the whole pipeline: exact keyword resolution,
// the Family exclusion, the score gate dropping the war film despite its R
// rating and the booster-only drama, and hydration onto the survivor.
func TestFindCullsAndRanks(t *testing.T) {
	t.Parallel()
	var discoverQuery url.Values
	finder := newFinder(t, newBackend(t, &discoverQuery))

	got, err := finder.Find(context.Background(), Query{
		Terms:    []string{"eroticism", "sex scene"},
		MinScore: DefaultMinScore,
	})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if kw := discoverQuery.Get("with_keywords"); kw != "501|502" {
		t.Errorf("with_keywords = %q, want 501|502", kw)
	}
	if wg := discoverQuery.Get("without_genres"); wg != "10751" {
		t.Errorf("without_genres = %q, want 10751", wg)
	}
	if len(got.Results) != 1 {
		t.Fatalf("got %d results, want 1: %+v", len(got.Results), got)
	}
	r := got.Results[0]
	if r.Movie.Title != "Basic Instinct" || r.Score != 6 {
		t.Errorf("survivor = %q score %d, want Basic Instinct score 6", r.Movie.Title, r.Score)
	}
	if r.Movie.Certification != "R" || r.Movie.IMDBID != "tt0103772" {
		t.Errorf("hydration = cert %q imdb %q", r.Movie.Certification, r.Movie.IMDBID)
	}
	if len(r.Links) != 4 {
		t.Errorf("got %d links, want 4", len(r.Links))
	}
}

// TestFindRankOnly checks a zero bar keeps every candidate and orders by heat
// first, then fame, which is how theme shelves like Forbidden Affairs run.
func TestFindRankOnly(t *testing.T) {
	t.Parallel()
	finder := newFinder(t, newBackend(t, nil))

	got, err := finder.Find(context.Background(), Query{Terms: []string{"eroticism"}})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(got.Results) != 3 {
		t.Fatalf("got %d results, want 3", len(got.Results))
	}
	want := []string{"Basic Instinct", "Beach Landing", "Quiet Affair"}
	for i, title := range want {
		if got.Results[i].Movie.Title != title {
			t.Errorf("rank %d = %q, want %q", i, got.Results[i].Movie.Title, title)
		}
	}
}

// TestFindPeakBreaksTies checks films with equal scores rank by their
// strongest tag before votes, so one explicit tag beats a stack of mild ones.
func TestFindPeakBreaksTies(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":501,"name":"eroticism"}]}`))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[
			{"id":41,"title":"Mild Stack","release_date":"2001-01-01"},
			{"id":42,"title":"One Explicit","release_date":"2002-01-01"}]}`))
	})
	mux.HandleFunc("/movie/41", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":41,"vote_count":9000,
			"keywords":{"keywords":[{"name":"Nudity"},{"name":"Sex Scene"},{"name":"Voyeurism"}]}}`))
	})
	mux.HandleFunc("/movie/42", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":42,"vote_count":100,
			"keywords":{"keywords":[{"name":"Unsimulated Sex"}]}}`))
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)

	got, err := newFinder(t, backend).Find(context.Background(), Query{Terms: []string{"eroticism"}})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	var titles []string
	for _, r := range got.Results {
		titles = append(titles, fmt.Sprintf("%s %d", r.Movie.Title, r.Score))
	}
	if diff := cmp.Diff([]string{"One Explicit 5", "Mild Stack 5"}, titles); diff != "" {
		t.Errorf("order mismatch (-want +got):\n%s", diff)
	}
}

// TestFindAll checks a query for every film reads past the first pages and
// returns all that pass, while an ordinary one stays a short shelf.
func TestFindAll(t *testing.T) {
	t.Parallel()
	const perPage, lastPage = 20, 4
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":501,"name":"eroticism"}]}`))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			page, _ = strconv.Atoi(p)
		}
		var films []string
		for i := range perPage {
			if page <= lastPage {
				films = append(films, fmt.Sprintf(`{"id":%d,"title":"Film"}`, page*100+i))
			}
		}
		_, _ = fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(films, ","))
	})
	// Every other film carries a passing tag.
	mux.HandleFunc("/movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		tag := "Divorce"
		if id%2 == 0 {
			tag = "Erotica"
		}
		_, _ = fmt.Fprintf(w, `{"id":%d,"keywords":{"keywords":[{"name":%q}]}}`, id, tag)
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	finder := newFinder(t, backend)

	tests := []struct {
		All         bool
		WantCount   int
		WantCounted bool
	}{{ // Test 0: Every film on all four pages that passes.
		All: true, WantCount: 40, WantCounted: true,
	}, { // Test 1: Only the first two pages are read, so there may be more.
		All: false, WantCount: 20,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := finder.Find(context.Background(), Query{
				Terms: []string{"eroticism"}, MinScore: DefaultMinScore, All: test.All,
			})
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			if len(got.Results) != test.WantCount || got.Counted != test.WantCounted || got.Failed {
				t.Errorf("got %d films, counted %v, failed %v, want %d, %v, false",
					len(got.Results), got.Counted, got.Failed, test.WantCount, test.WantCounted)
			}
		})
	}
}

// TestFindFailures checks that a page or a film TMDB cannot be asked about is
// taken from the stored answer, that without one the films read are still
// shown but not counted, and that a title TMDB flags adult never passes.
func TestFindFailures(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":501,"name":"eroticism"}]}`))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"First"},{"id":2,"title":"Flagged"}]}`))
		case "2":
			_, _ = w.Write([]byte(`{"results":[{"id":3,"title":"Second"}]}`))
		default:
			_, _ = w.Write([]byte(`{"results":[]}`))
		}
	})
	mux.HandleFunc("/movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"id":%s,"adult":%v,"keywords":{"keywords":[{"name":"Erotica"}]}}`,
			r.PathValue("id"), r.PathValue("id") == "2")
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	tests := []struct {
		WantTitles  []string
		Down        string
		Stored      bool
		WantCounted bool
	}{{ // Test 0: With TMDB up, all but the adult one.
		WantTitles: []string{"First", "Second"}, WantCounted: true,
	}, { // Test 1: A page that fails comes from its stored answer.
		Down: "/discover/movie?page=2", Stored: true, WantTitles: []string{"First", "Second"}, WantCounted: true,
	}, { // Test 2: With none stored, what was read is shown and not counted.
		Down: "/discover/movie?page=2", WantTitles: []string{"First"},
	}, { // Test 3: A film that fails comes from its stored answer.
		Down: "/movie/3", Stored: true, WantTitles: []string{"First", "Second"}, WantCounted: true,
	}, { // Test 4: With none stored, the film is missing and the rest is not counted.
		Down: "/movie/3", WantTitles: []string{"First"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			down := ""
			base := roundTripper(func(req *http.Request) (*http.Response, error) {
				at := req.URL.Path
				if page := req.URL.Query().Get("page"); page != "" {
					at += "?page=" + page
				}
				if down != "" && at == down {
					return nil, errors.New("tmdb is down")
				}
				return http.DefaultTransport.RoundTrip(req)
			})
			// Every answer is out of date at once, so each query asks again.
			cache := httpcache.New(t.TempDir(), time.Nanosecond, httpcache.WithBase(base), httpcache.WithSweepEvery(time.Hour))
			client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(&http.Client{Transport: cache}))
			if err != nil {
				t.Fatal(err)
			}
			query := Query{Terms: []string{"eroticism"}, MinScore: DefaultMinScore, All: true}
			if test.Stored {
				if _, err := New(client, logutil.New("error")).Find(t.Context(), query); err != nil {
					t.Fatal(err)
				}
			}
			down = test.Down
			got, err := New(client, logutil.New("error")).Find(t.Context(), query)
			if err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, r := range got.Results {
				titles = append(titles, r.Movie.Title)
			}
			slices.Sort(titles)
			if diff := cmp.Diff(test.WantTitles, titles); diff != "" {
				t.Errorf("titles mismatch (-want +got):\n%s", diff)
			}
			if got.Counted != test.WantCounted || got.Failed == test.WantCounted {
				t.Errorf("counted %v, failed %v, want counted %v", got.Counted, got.Failed, test.WantCounted)
			}
		})
	}
}

// roundTripper answers requests with a function.
type roundTripper func(*http.Request) (*http.Response, error)

// RoundTrip calls the function.
func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestFindNoAnchors checks an unresolvable vocabulary is an explicit error,
// never a silent shelf of unfiltered popular films.
func TestFindNoAnchors(t *testing.T) {
	t.Parallel()
	finder := newFinder(t, newBackend(t, nil))
	_, err := finder.Find(context.Background(), Query{Terms: []string{"nonsense term"}})
	if !errors.Is(err, ErrNoAnchors) {
		t.Errorf("err = %v, want ErrNoAnchors", err)
	}
}

// TestNewPanics checks nil dependencies are developer errors.
func TestNewPanics(t *testing.T) {
	t.Parallel()
	client, err := tmdb.New("testkey")
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	tests := []struct {
		Name string
		Run  func()
	}{{ // Test 0: Nil client.
		Name: "client", Run: func() { New(nil, logutil.New("error")) },
	}, { // Test 1: Nil logger.
		Name: "logger", Run: func() { New(client, nil) },
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Errorf("New with nil %s did not panic", test.Name)
				}
			}()
			test.Run()
		})
	}
}
