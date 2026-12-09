package wikidata

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// atlasRows answers the four atlas pulls from a small fixed world: Paris
// within France, Lyon within France, two films, one series of two episodes,
// and a title with only an item id for a name.
func atlasRows(query string) string {
	switch {
	case strings.Contains(query, "MIN(?released)"):
		return `{"results":{"bindings":[` +
			`{"film":{"value":"` + entityPrefix + `Q10"},"date":{"value":"2010-07-08T00:00:00Z"}},` +
			`{"film":{"value":"` + entityPrefix + `Q11"},"date":{"value":"2001-04-25T00:00:00Z"}}]}}`
	case strings.Contains(query, "wd:Q21191270"):
		return `{"results":{"bindings":[` +
			`{"film":{"value":"` + entityPrefix + `Q20"},"seriesLabel":{"value":"Emily in Paris"},` +
			`"seriesImdb":{"value":"tt8962124"},"seriesLinks":{"value":"70"},` +
			`"seriesStart":{"value":"2020-10-02T00:00:00Z"}},` +
			`{"film":{"value":"` + entityPrefix + `Q21"},"seriesLabel":{"value":"Emily in Paris"},` +
			`"seriesImdb":{"value":"tt8962124"},"seriesLinks":{"value":"70"},` +
			`"seriesStart":{"value":"2020-10-02T00:00:00Z"}}]}}`
	case strings.Contains(query, "wdt:P131*"):
		return `{"results":{"bindings":[` +
			`{"spot":{"value":"` + entityPrefix + `Q1"},"anc":{"value":"` + entityPrefix + `Q1"}},` +
			`{"spot":{"value":"` + entityPrefix + `Q1"},"anc":{"value":"` + entityPrefix + `Q90"}},` +
			`{"spot":{"value":"` + entityPrefix + `Q1"},"anc":{"value":"` + entityPrefix + `Q142"}},` +
			`{"spot":{"value":"` + entityPrefix + `Q2"},"anc":{"value":"` + entityPrefix + `Q142"}}]}}`
	}
	row := func(film, title, imdb, links, spot, spotLabel string) string {
		return `{"film":{"value":"` + entityPrefix + film + `"},"filmLabel":{"value":"` + title +
			`"},"imdb":{"value":"` + imdb + `"},"links":{"value":"` + links + `"},` +
			`"spot":{"value":"` + entityPrefix + spot + `"},"spotLabel":{"value":"` + spotLabel + `"}}`
	}
	return `{"results":{"bindings":[` + strings.Join([]string{
		row("Q11", "Amélie", "tt0211915", "60", "Q1", "Eiffel Tower"),
		row("Q10", "Inception", "tt1375666", "90", "Q2", "Lyon"),
		row("Q10", "Inception", "tt1375666", "90", "Q1", "Eiffel Tower"),
		row("Q20", "Pilot", "tt1111111", "5", "Q1", "Eiffel Tower"),
		row("Q21", "Episode Two", "tt2222222", "4", "Q2", "Lyon"),
		row("Q30", "Q30", "tt3333333", "50", "Q1", "Eiffel Tower"),
	}, ",") + `]}}`
}

// newAtlasWorld returns an atlas over fake Wikidata endpoints that answer
// atlasRows, with place names resolving as a search would, saved at path.
func newAtlasWorld(t *testing.T, path string) *Atlas {
	t.Helper()
	names := map[string]string{
		"Paris":  `[{"id":"Q90"},{"id":"Q999"}]`,
		"France": `[{"id":"Q142"}]`,
		"Lyon":   `[{"id":"Q2"}]`,
	}
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		found, ok := names[r.URL.Query().Get("search")]
		if !ok {
			found = `[]`
		}
		_, _ = w.Write([]byte(`{"search":` + found + `}`))
	}))
	t.Cleanup(entity.Close)
	sparql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Method != http.MethodPost {
			http.Error(w, "want a posted form", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(atlasRows(r.PostForm.Get("query"))))
	}))
	t.Cleanup(sparql.Close)
	client := New(WithEndpoint(sparql.URL), WithEntityEndpoint(entity.URL),
		WithHTTPClient(entity.Client()))
	return NewAtlas(client, WithAtlasFile(path), WithAtlasPullClient(sparql.Client()))
}

// TestAtlasFilmsAt checks place answers from a pulled copy: titles within a
// place by fame, a country taking in every spot inside it, episodes counted
// once as their series, and titles with no readable name left out.
func TestAtlasFilmsAt(t *testing.T) {
	t.Parallel()
	atlas := newAtlasWorld(t, "")
	if err := atlas.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	inception := Film{Title: "Inception", Year: 2010, IMDBID: "tt1375666"}
	emily := Film{Title: "Emily in Paris", Year: 2020, IMDBID: "tt8962124"}
	amelie := Film{Title: "Amélie", Year: 2001, IMDBID: "tt0211915", Place: "Eiffel Tower"}
	tests := []struct {
		Place      string
		WantResult []Film
	}{
		{ // Test 0: A city lists what was filmed at spots inside it, by fame.
			Place: "Paris",
			WantResult: []Film{
				withPlace(inception, "Eiffel Tower"), withPlace(emily, "Eiffel Tower"), amelie,
			},
		},
		{ // Test 1: A country takes in every spot within it, each title once.
			Place: "France",
			WantResult: []Film{
				withPlace(inception, "Lyon"), withPlace(emily, "Eiffel Tower"), amelie,
			},
		},
		{ // Test 2: A spot answers for itself.
			Place:      "Lyon",
			WantResult: []Film{withPlace(inception, "Lyon"), withPlace(emily, "Lyon")},
		},
		{ // Test 3: A name that matches no place.
			Place: "Nowhere",
		},
		{ // Test 4: A blank name.
			Place: "  ",
		},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := atlas.FilmsAt(context.Background(), test.Place)
			if err != nil {
				t.Fatalf("FilmsAt(%q): %v", test.Place, err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// withPlace returns film with its matched place set.
func withPlace(film Film, place string) Film {
	film.Place = place
	return film
}

// TestAtlasSavedCopy checks that a pulled copy is saved and that a fresh
// atlas loads it and answers the same, with no pull of its own.
func TestAtlasSavedCopy(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "atlas.json.gz")
	first := newAtlasWorld(t, path)
	if err := first.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	want, err := first.FilmsAt(context.Background(), "France")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}

	second := newAtlasWorld(t, path)
	second.pull = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("loading a saved copy pulled from Wikidata")
		return nil, fmt.Errorf("no pulls")
	})}
	if err := second.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !second.Built().Equal(first.Built()) {
		t.Errorf("Built() = %v, want %v", second.Built(), first.Built())
	}
	got, err := second.FilmsAt(context.Background(), "France")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip calls the underlying function.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// TestAtlasWithoutCopy checks that an atlas with no copy asks live, that a
// missing saved file is not an error, and that a failed pull leaves it
// asking live.
func TestAtlasWithoutCopy(t *testing.T) {
	t.Parallel()
	atlas := newAtlasWorld(t, filepath.Join(t.TempDir(), "missing.json.gz"))
	if err := atlas.Load(); err != nil {
		t.Fatalf("Load of a missing file: %v", err)
	}
	atlas.pull = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline")
	})}
	if err := atlas.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh succeeded while offline")
	}
	live := []Film{{Title: "Heat", IMDBID: "tt0113277"}}
	atlas.live = PlaceSearcherFunc(func(context.Context, string) ([]Film, error) { return live, nil })
	got, err := atlas.FilmsAt(context.Background(), "Paris")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}
	if diff := cmp.Diff(live, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if !atlas.Built().IsZero() {
		t.Errorf("Built() = %v, want zero with no copy", atlas.Built())
	}
}
