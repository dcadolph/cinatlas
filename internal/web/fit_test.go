package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/family"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// newFitSite builds a site whose backend serves two discover candidates: Gentle
// Film (PG) and Harsh Film (R). The trigger source flags animal death in Sad Dog
// Film titles only.
func newFitSite(t *testing.T, triggers ddd.TriggerSource) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[
			{"id":21,"title":"Gentle Film","release_date":"2020-01-01","popularity":50,"genre_ids":[35]},
			{"id":22,"title":"Harsh Film","release_date":"2021-01-01","popularity":90,"genre_ids":[27]}]}`))
	})
	mux.HandleFunc("/genre/movie/list", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"genres":[{"id":35,"name":"Comedy"},{"id":27,"name":"Horror"}]}`))
	})
	mux.HandleFunc("/genre/tv/list", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"genres":[]}`))
	})
	mux.HandleFunc("/movie/21/release_dates", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]}]}`))
	})
	mux.HandleFunc("/movie/22/release_dates", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"R"}]}]}`))
	})
	mux.HandleFunc("/movie/21", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":21,"title":"Gentle Film","release_date":"2020-01-01"}`))
	})
	mux.HandleFunc("/movie/22", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":22,"title":"Harsh Film","release_date":"2021-01-01"}`))
	})
	mux.HandleFunc("/search/person", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") == "boom" {
			http.Error(w, "upstream down", http.StatusInternalServerError)
			return
		}
		people := make([]string, 0, 9)
		people = append(people, `{"id":40,"name":"A Director","known_for_department":"Directing"}`)
		for i := 1; i <= 8; i++ {
			people = append(people, fmt.Sprintf(
				`{"id":%d,"name":"Actor %d","known_for_department":"Acting","known_for":[{"title":"Film %d"}]}`, i, i, i))
		}
		_, _ = w.Write([]byte(`{"results":[` + strings.Join(people, ",") + `]}`))
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)

	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL), tmdb.WithHTTPClient(backend.Client()))
	if err != nil {
		t.Fatalf("tmdb.New: %v", err)
	}
	server, err := New(client, fakeAtlas{}, triggers, logutil.New("error"))
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	site := httptest.NewServer(server.Routes())
	t.Cleanup(site.Close)
	return site
}

// encodeTestProfile encodes a profile or fails the test.
func encodeTestProfile(t *testing.T, p family.Profile) string {
	t.Helper()
	encoded, err := family.EncodeProfile(p)
	if err != nil {
		t.Fatalf("encode profile: %v", err)
	}
	return encoded
}

// TestFitBuilderPage checks the empty fit page renders the builder.
func TestFitBuilderPage(t *testing.T) {
	t.Parallel()
	site := newFitSite(t, nil)
	status, body := fetch(t, site, "/fit")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	for _, want := range []string{
		"Family fit", "member-template", "Add a person", "Add a director", "like-genres",
		`value="Adventure"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

// TestFitMalformedProfile checks a bad payload renders a clean error.
func TestFitMalformedProfile(t *testing.T) {
	t.Parallel()
	site := newFitSite(t, nil)
	status, body := fetch(t, site, "/fit?p=%21%21%21")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
	if !strings.Contains(body, "malformed") {
		t.Errorf("body missing malformed-profile error")
	}
}

// TestFitCeilingFilters checks a PG ceiling passes the PG film and excludes the R
// film, counting the exclusion.
func TestFitCeilingFilters(t *testing.T) {
	t.Parallel()
	site := newFitSite(t, nil)
	p := encodeTestProfile(t, family.Profile{Members: []family.Member{{Name: "Sam", Ceiling: "PG"}}})
	status, body := fetch(t, site, "/fit?p="+p)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if !strings.Contains(body, "Gentle Film") {
		t.Errorf("body missing passing film")
	}
	if strings.Contains(body, "Harsh Film") {
		t.Errorf("body contains excluded film")
	}
	if !strings.Contains(body, "1 popular\n    title was") {
		t.Errorf("body missing exclusion count")
	}
}

// TestFitTriggerVeto checks a hard veto flagged by the trigger source excludes an
// otherwise passing film.
func TestFitTriggerVeto(t *testing.T) {
	t.Parallel()
	triggers := ddd.TriggerSourceFunc(func(_ context.Context, film ddd.Film) (map[string]family.Trigger, error) {
		if film.Title == "Gentle Film" {
			return map[string]family.Trigger{"animal-death": family.TriggerYes}, nil
		}
		return map[string]family.Trigger{}, nil
	})
	site := newFitSite(t, triggers)
	p := encodeTestProfile(t, family.Profile{Members: []family.Member{
		{Name: "Sam", Ceiling: "PG", HardVetoes: []string{"animal-death"}},
	}})
	status, body := fetch(t, site, "/fit?p="+p)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if strings.Contains(body, "Gentle Film") {
		t.Errorf("body contains film that should be vetoed")
	}
	if !strings.Contains(body, "2 popular\n    titles were") {
		t.Errorf("body missing exclusion count for both films")
	}
}

// TestFitContentUnchecked checks a rate-limited content lookup still passes the film,
// marks it unverified, and says how many films went unchecked.
func TestFitContentUnchecked(t *testing.T) {
	t.Parallel()
	limited := ddd.TriggerSourceFunc(func(context.Context, ddd.Film) (map[string]family.Trigger, error) {
		return nil, ddd.ErrRateLimited
	})
	site := newFitSite(t, limited)
	p := encodeTestProfile(t, family.Profile{Members: []family.Member{
		{Name: "Sam", Ceiling: "PG", HardVetoes: []string{"animal-death"}},
	}})
	status, body := fetch(t, site, "/fit?p="+p)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	for _, want := range []string{"Gentle Film", "Content not checked yet", "1 of them is waiting", "<h2>Not checked</h2>", "0 films pass"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

// TestFitUnverifiedWithoutTriggers checks a hard veto with no trigger source puts
// films under "Not checked" with the reason, and counts none as passing.
func TestFitUnverifiedWithoutTriggers(t *testing.T) {
	t.Parallel()
	site := newFitSite(t, nil)
	p := encodeTestProfile(t, family.Profile{Members: []family.Member{
		{Name: "Sam", Ceiling: "PG", HardVetoes: []string{"animal-death"}},
	}})
	status, body := fetch(t, site, "/fit?p="+p)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if !strings.Contains(body, "Gentle Film") {
		t.Errorf("body missing passing film")
	}
	for _, want := range []string{"<h2>Not checked</h2>", "Nobody has said whether an animal dies", "0 films pass"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

// TestPeopleSuggest checks the favorites picker lookups: actors only by default,
// directors first then everyone else for the director picker, capped, short queries
// skipped without an upstream call, and upstream failures reported.
func TestPeopleSuggest(t *testing.T) {
	t.Parallel()
	site := newFitSite(t, nil)
	tests := []struct {
		Query      string
		Role       string
		WantKnown  string
		WantStatus int
		WantIDs    []int
	}{{ // Test 0: Actors only, best match first, capped at six.
		Query: "actor", WantStatus: http.StatusOK, WantIDs: []int{1, 2, 3, 4, 5, 6}, WantKnown: "Film 1",
	}, { // Test 1: A one-letter query returns an empty list.
		Query: "a", WantStatus: http.StatusOK, WantIDs: []int{},
	}, { // Test 2: An upstream failure is a gateway error.
		Query: "boom", WantStatus: http.StatusBadGateway,
	}, { // Test 3: The director picker puts directors first, then everyone else, capped.
		Query: "actor", Role: "director", WantStatus: http.StatusOK, WantIDs: []int{40, 1, 2, 3, 4, 5},
	}, { // Test 4: The director picker skips short queries too.
		Query: "a", Role: "director", WantStatus: http.StatusOK, WantIDs: []int{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			path := "/people/suggest?q=" + url.QueryEscape(test.Query)
			if test.Role != "" {
				path += "&role=" + url.QueryEscape(test.Role)
			}
			status, body := fetch(t, site, path)
			if diff := cmp.Diff(test.WantStatus, status); diff != "" {
				t.Fatalf("status mismatch (-want +got):\n%s", diff)
			}
			if test.WantStatus != http.StatusOK {
				return
			}
			var got []suggestion
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			ids := make([]int, 0, len(got))
			for _, p := range got {
				ids = append(ids, p.ID)
			}
			if diff := cmp.Diff(test.WantIDs, ids, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("ids mismatch (-want +got):\n%s", diff)
			}
			if test.WantKnown != "" && got[0].Known != test.WantKnown {
				t.Errorf("known = %q, want %q", got[0].Known, test.WantKnown)
			}
		})
	}
}
