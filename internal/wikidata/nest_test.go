package wikidata

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestNest checks which places hold which, that a London street counts as
// London's, and that a country is found through the city between.
func TestNest(t *testing.T) {
	t.Parallel()
	row := func(place, key, value string) string {
		return fmt.Sprintf(`{"place":{"value":"http://www.wikidata.org/entity/%s"},`+
			`%q:{"value":"http://www.wikidata.org/entity/%s"}}`, place, key, value)
	}
	tests := []struct {
		Want       error
		Items      []string
		Rows       []string
		Status     int
		WantAsk    string
		WantResult Nest
	}{{ // Test 0: A street in London, London in its country, and a town.
		Items: []string{"Q84", "Q129143", "Q145", "Q1711", "", "bogus"},
		Rows: []string{
			row("Q129143", "holder", "Q23306"), row("Q84", "holder", "Q23306"),
			row("Q84", "holder", "Q145"), row("Q145", "holder", "Q145"),
			row("Q84", "class", "Q515"), row("Q1711", "class", "Q15284"),
		},
		Status: http.StatusOK, WantAsk: "wd:Q23306",
		WantResult: Nest{
			Within: map[string][]string{"Q129143": {"Q84", "Q145"}, "Q84": {"Q145"}},
			Cities: map[string]bool{"Q84": true}, Towns: map[string]bool{"Q1711": true},
		},
	}, { // Test 1: Nothing to ask about.
		Items: []string{"", "bogus"}, Status: http.StatusTeapot,
	}, { // Test 2: The source is down.
		Items: []string{"Q84"}, Status: http.StatusInternalServerError, Want: ErrRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Query().Get("query"), test.WantAsk) {
					t.Errorf("query lacks %q", test.WantAsk)
				}
				w.WriteHeader(test.Status)
				_, _ = fmt.Fprintf(w, `{"results":{"bindings":[%s]}}`, strings.Join(test.Rows, ","))
			}))
			t.Cleanup(srv.Close)
			got, err := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client())).
				Nest(context.Background(), test.Items)
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
