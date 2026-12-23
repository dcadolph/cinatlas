package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestHandlePlaceFilms checks the JSON page of a place's titles: films and
// series keyed for streaming lookups, paging, and refused input.
func TestHandlePlaceFilms(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	tests := []struct {
		WantResult placeFilmsAnswer
		Path       string
		WantStatus int
	}{
		{ // Test 0: The first page keys a film by id and a series with "tv".
			Path: "/place/films?q=los+angeles", WantStatus: http.StatusOK,
			WantResult: placeFilmsAnswer{Total: 30, Films: []placeFilm{
				{Key: "1", Link: "/movie/1-heat", Title: "Heat", Year: 1995,
					Poster: "https://image.tmdb.org/t/p/w342/heat.jpg"},
				{Key: "tv77", Link: "/tv/77-night-shift", Title: "Night Shift", Year: 2010},
			}},
		},
		{ // Test 1: A later page.
			Path: "/place/films?q=los+angeles&offset=24", WantStatus: http.StatusOK,
			WantResult: placeFilmsAnswer{Total: 30, Films: []placeFilm{
				{Key: "2", Link: "/movie/2-deep-cut", Title: "Deep Cut", Year: 1962},
			}},
		},
		{ // Test 2: A place with nothing filmed answers an empty page.
			Path: "/place/films?q=nowhere", WantStatus: http.StatusOK,
			WantResult: placeFilmsAnswer{},
		},
		{ // Test 3: No place.
			Path: "/place/films?q=+", WantStatus: http.StatusBadRequest,
		},
		{ // Test 4: An offset deep into a long list is accepted, past the 30 that count.
			Path: "/place/films?q=los+angeles&offset=1200", WantStatus: http.StatusOK,
			WantResult: placeFilmsAnswer{Total: 30, Films: []placeFilm{
				{Key: "2", Link: "/movie/2-deep-cut", Title: "Deep Cut", Year: 1962, Contradicted: true},
			}},
		},
		{ // Test 5: A negative offset.
			Path: "/place/films?q=paris&offset=-24", WantStatus: http.StatusBadRequest,
		},
		{ // Test 6: An offset that is not a number.
			Path: "/place/films?q=paris&offset=two", WantStatus: http.StatusBadRequest,
		},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			resp, err := http.Get(site.URL + test.Path)
			if err != nil {
				t.Fatalf("GET %s: %v", test.Path, err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != test.WantStatus {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("GET %s status = %d, want %d: %s", test.Path, resp.StatusCode,
					test.WantStatus, body)
			}
			if test.WantStatus != http.StatusOK {
				return
			}
			var got placeFilmsAnswer
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
