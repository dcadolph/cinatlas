package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestShow checks series mapping: run of years, counts, networks, creators,
// the cast billed across seasons, the IMDB link, and availability.
func TestShow(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/tv/1396": `{"id":1396,"name":"Breaking Bad","first_air_date":"2008-01-20",` +
			`"last_air_date":"2013-09-29","status":"Ended","number_of_seasons":5,` +
			`"number_of_episodes":62,"episode_run_time":[47],"tagline":"Change the equation.",` +
			`"vote_average":8.9,"genres":[{"id":18,"name":"Drama"}],"networks":[{"name":"AMC"}],` +
			`"created_by":[{"id":66633,"name":"Vince Gilligan"}],"poster_path":"/bb.jpg",` +
			`"external_ids":{"imdb_id":"tt0903747"},"aggregate_credits":{"cast":[` +
			`{"id":17419,"name":"Bryan Cranston","profile_path":"/bc.jpg",` +
			`"roles":[{"character":"Walter White"}]},{"id":2,"name":"No Role","roles":[]}]}}`,
		"/tv/1396/watch/providers": `{"id":1396,"results":{"US":{"link":"https://watch/bb",` +
			`"flatrate":[{"provider_name":"Netflix"}]}}}`,
	})
	got, err := newClient(t, srv).Show(context.Background(), 1396)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	want := &model.Movie{
		TMDBID: 1396,
		Media:  model.MediaTV,
		Series: &model.Series{
			Seasons: 5, Episodes: 62, Networks: []string{"AMC"},
			Creators: []model.Person{{TMDBID: 66633, Name: "Vince Gilligan"}}, Status: "Ended", EndYear: 2013,
		},
		IMDBID:      "tt0903747",
		Title:       "Breaking Bad",
		Year:        2008,
		ReleaseDate: "2008-01-20",
		Tagline:     "Change the equation.",
		Runtime:     47,
		Rating:      8.9,
		Genres:      []string{"Drama"},
		PosterURL:   "https://image.tmdb.org/t/p/w342/bb.jpg",
		Cast: []model.Person{
			{TMDBID: 17419, Name: "Bryan Cranston", Character: "Walter White",
				PhotoURL: "https://image.tmdb.org/t/p/w185/bc.jpg"},
			{TMDBID: 2, Name: "No Role"},
		},
		Availability:     []model.Availability{{Provider: "Netflix", Kinds: []string{model.AccessStream}}},
		WatchRegion:      "US",
		WatchURL:         "https://watch/bb",
		IMDBURL:          "https://www.imdb.com/title/tt0903747/",
		IMDBLocationsURL: "https://www.imdb.com/title/tt0903747/locations/",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Show\n got %+v\nwant %+v", got, want)
	}
	if got.YearSpan() != "2008–2013" {
		t.Errorf("YearSpan = %q, want 2008–2013", got.YearSpan())
	}
}

// TestShowRunning checks a series still on the air has no end year, and a
// failed availability fetch still returns the series, flagged.
func TestShowRunning(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/tv/7", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":7,"name":"Still Going","first_air_date":"2019-05-01",` +
			`"last_air_date":"2026-11-01","status":"Returning Series"}`))
	})
	mux.HandleFunc("/tv/7/watch/providers", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	got, err := newClient(t, srv).Show(context.Background(), 7)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.Series.EndYear != 0 || got.YearSpan() != "2019–" {
		t.Errorf("EndYear = %d YearSpan = %q, want 0 and 2019–", got.Series.EndYear, got.YearSpan())
	}
	if !got.WatchUnknown {
		t.Error("WatchUnknown = false, want true after a failed availability fetch")
	}
}

// TestSearchShowAndRecommendations checks the series list endpoints map to
// series, so their links lead to series pages.
func TestSearchShowAndRecommendations(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/search/tv":               `{"results":[{"id":1396,"name":"Breaking Bad","first_air_date":"2008-01-20"}]}`,
		"/tv/1396/recommendations": `{"results":[{"id":60059,"name":"Better Call Saul","first_air_date":"2015-02-08"}]}`,
	})
	c := newClient(t, srv)
	found, err := c.SearchShow(context.Background(), "breaking")
	if err != nil {
		t.Fatalf("SearchShow: %v", err)
	}
	if len(found) != 1 || found[0].Path() != "/tv/1396-breaking-bad" || found[0].Year != 2008 {
		t.Errorf("SearchShow = %+v, want one series at /tv/1396-breaking-bad from 2008", found)
	}
	recs, err := c.ShowRecommendations(context.Background(), 1396)
	if err != nil {
		t.Fatalf("ShowRecommendations: %v", err)
	}
	if len(recs) != 1 || recs[0].Path() != "/tv/60059-better-call-saul" {
		t.Errorf("ShowRecommendations = %+v, want one series at /tv/60059-better-call-saul", recs)
	}
}

// TestWatchProvidersSeries checks series availability reads the series path.
func TestWatchProvidersSeries(t *testing.T) {
	t.Parallel()
	srv := newServer(t, map[string]string{
		"/tv/5/watch/providers": `{"id":5,"results":{"GB":{"flatrate":[{"provider_name":"BBC iPlayer"}]}}}`,
	})
	got, err := newClient(t, srv).WatchProviders(context.Background(), model.MediaTV, 5, "GB")
	if err != nil {
		t.Fatalf("WatchProviders: %v", err)
	}
	want := model.Watch{Region: "GB",
		Availability: []model.Availability{{Provider: "BBC iPlayer", Kinds: []string{model.AccessStream}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WatchProviders\n got %+v\nwant %+v", got, want)
	}
}

// TestIMDBID checks a series is asked for as a series and an id TMDB lacks
// comes back empty.
func TestIMDBID(t *testing.T) {
	t.Parallel()
	c := newClient(t, newServer(t, map[string]string{
		"/tv/1396/external_ids": `{"id":1396,"imdb_id":"tt0903747"}`,
		"/movie/7/external_ids": `{"id":7,"imdb_id":null}`,
	}))
	if id, err := c.IMDBID(context.Background(), model.MediaTV, 1396); err != nil || id != "tt0903747" {
		t.Errorf("series id = %q, %v", id, err)
	}
	if id, err := c.IMDBID(context.Background(), "", 7); err != nil || id != "" {
		t.Errorf("missing id = %q, %v", id, err)
	}
}
