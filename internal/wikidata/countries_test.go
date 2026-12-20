package wikidata

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestFilmingCountries checks titles and places each join the query once,
// that ids of neither kind are left out, that countries come back once each,
// and that no ids asks nothing.
func TestFilmingCountries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantQuery  []string
		WantResult []string
		IMDBIDs    []string
		Items      []string
		WantAsked  bool
	}{{ // Test 0: Titles and places both join the query.
		IMDBIDs:    []string{"tt0113277", "tt0113277", "Heat"},
		Items:      []string{"Q90", ""},
		WantQuery:  []string{`VALUES ?imdb { "tt0113277" }`, `VALUES ?place { wd:Q90 }`, "UNION"},
		WantResult: []string{"Q142", "Q30"},
		WantAsked:  true,
	}, { // Test 1: Titles alone ask without a place part.
		IMDBIDs:    []string{"tt0113277"},
		WantQuery:  []string{`VALUES ?imdb { "tt0113277" }`},
		WantResult: []string{"Q142", "Q30"},
		WantAsked:  true,
	}, { // Test 2: No usable ids asks nothing.
		IMDBIDs: []string{"Heat"}, Items: []string{"Paris"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var asked atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Store(true)
				query := r.URL.Query().Get("query")
				for _, want := range test.WantQuery {
					if !strings.Contains(query, want) {
						http.Error(w, "query lacks "+want, http.StatusBadRequest)
						return
					}
				}
				if strings.Contains(query, "Heat") || strings.Contains(query, "Paris") {
					http.Error(w, "query has a bad id", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{"results":{"bindings":[` +
					`{"country":{"value":"http://www.wikidata.org/entity/Q30"}},` +
					`{"country":{"value":"http://www.wikidata.org/entity/Q142"}},` +
					`{"country":{"value":"http://www.wikidata.org/entity/Q30"}}]}}`))
			}))
			t.Cleanup(srv.Close)
			c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
			got, err := c.FilmingCountries(context.Background(), test.IMDBIDs, test.Items)
			if err != nil {
				t.Fatalf("FilmingCountries: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if asked.Load() != test.WantAsked {
				t.Errorf("asked = %v, want %v", asked.Load(), test.WantAsked)
			}
		})
	}
}
