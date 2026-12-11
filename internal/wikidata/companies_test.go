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

// TestCompanies checks which items come back as companies, that ids which
// are not items are left out of the query, and that no ids asks nothing.
func TestCompanies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult map[string]bool
		Items      []string
		WantAsked  bool
	}{{ // Test 0: The company the query names comes back.
		Items:      []string{"Q1165638", "Q23220"},
		WantResult: map[string]bool{"Q1165638": true},
		WantAsked:  true,
	}, { // Test 1: No item ids asks nothing.
		Items:      []string{"", "Framestore"},
		WantResult: map[string]bool{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var asked atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Store(true)
				query := r.URL.Query().Get("query")
				if !strings.Contains(query, "wd:Q1165638 wd:Q23220") || strings.Contains(query, "Framestore") {
					http.Error(w, "unexpected query", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{"results":{"bindings":[` +
					`{"item":{"value":"http://www.wikidata.org/entity/Q1165638"}}]}}`))
			}))
			t.Cleanup(srv.Close)
			c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
			got, err := c.Companies(context.Background(), test.Items)
			if err != nil {
				t.Fatalf("Companies: %v", err)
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

// TestFactURL checks the Wikidata link behind each kind of fact.
func TestFactURL(t *testing.T) {
	t.Parallel()
	const film = "http://www.wikidata.org/entity/Q21357150"
	tests := []struct {
		Film string
		Kind string
		Want string
	}{
		{Film: film, Kind: "filming", Want: "https://www.wikidata.org/wiki/Q21357150#P915"}, // Test 0: Filming.
		{Film: film, Kind: "setting", Want: "https://www.wikidata.org/wiki/Q21357150#P840"}, // Test 1: Setting.
		{Film: film, Kind: "country", Want: "https://www.wikidata.org/wiki/Q21357150#P495"}, // Test 2: Country.
		{Film: film, Kind: "other", Want: "https://www.wikidata.org/wiki/Q21357150"},        // Test 3: Unknown kind.
		{Film: "", Kind: "filming", Want: ""},                                               // Test 4: No film.
		{Film: "http://example.com/x", Kind: "filming", Want: ""},                           // Test 5: Not an item.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := factURL(test.Film, test.Kind); got != test.Want {
				t.Errorf("factURL(%q, %q) = %q, want %q", test.Film, test.Kind, got, test.Want)
			}
		})
	}
}
