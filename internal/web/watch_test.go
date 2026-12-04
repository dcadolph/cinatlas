package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestParseRegion checks country codes are normalized and anything else is
// refused.
func TestParseRegion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
		WantOK     bool
	}{{ // Test 0: Uppercase code passes.
		In: "GB", WantResult: "GB", WantOK: true,
	}, { // Test 1: Lowercase with spaces is normalized.
		In: " de ", WantResult: "DE", WantOK: true,
	}, { // Test 2: Empty is refused.
		In: "", WantOK: false,
	}, { // Test 3: Three letters are refused.
		In: "USA", WantOK: false,
	}, { // Test 4: Digits are refused.
		In: "U1", WantOK: false,
	}, { // Test 5: Non-ASCII letters are refused.
		In: "ÉU", WantOK: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := parseRegion(test.In)
			if ok != test.WantOK {
				t.Fatalf("ok = %v, want %v", ok, test.WantOK)
			}
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWatchPanel checks the panel endpoint answers per country, refuses bad
// input, and says a failed lookup is unknown rather than "not streaming".
func TestWatchPanel(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	tests := []struct {
		Path         string
		WantStatus   int
		WantContains []string
		WantAbsent   []string
	}{{ // Test 0: Another country gets its own services and link.
		Path: "/watch/panel?id=1&region=gb", WantStatus: http.StatusOK,
		WantContains: []string{`data-provider="Netflix"`, "https://watch.example/gb"},
		WantAbsent:   []string{"Max", "<html"},
	}, { // Test 1: A country with no record says so, naming the country.
		Path: "/watch/panel?id=1&region=FR", WantStatus: http.StatusOK,
		WantContains: []string{"Not streaming in FR right now."},
	}, { // Test 2: A failed lookup says the answer is unknown.
		Path: "/watch/panel?id=9&region=US", WantStatus: http.StatusOK,
		WantContains: []string{"Streaming info is unavailable right now."},
		WantAbsent:   []string{"Not streaming"},
	}, { // Test 3: A bad id is refused.
		Path: "/watch/panel?id=abc&region=US", WantStatus: http.StatusBadRequest,
	}, { // Test 4: A zero id is refused.
		Path: "/watch/panel?id=0&region=US", WantStatus: http.StatusBadRequest,
	}, { // Test 5: A bad region is refused.
		Path: "/watch/panel?id=1&region=usa", WantStatus: http.StatusBadRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			status, body := fetch(t, site, test.Path)
			if status != test.WantStatus {
				t.Errorf("status = %d, want %d", status, test.WantStatus)
			}
			for _, want := range test.WantContains {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %q", want)
				}
			}
			for _, absent := range test.WantAbsent {
				if strings.Contains(body, absent) {
					t.Errorf("body has %q, want it absent", absent)
				}
			}
		})
	}
}

// TestWatchPanelCaching checks a good answer may be cached by the edge and a
// failed one may not, so an outage never sticks.
func TestWatchPanelCaching(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	tests := []struct {
		Path       string
		WantHeader string
	}{{ // Test 0: Good answers are cacheable.
		Path: "/watch/panel?id=1&region=GB", WantHeader: watchMaxAge,
	}, { // Test 1: Failed lookups are not.
		Path: "/watch/panel?id=9&region=US", WantHeader: "no-store",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			resp, err := http.Get(site.URL + test.Path)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			_ = resp.Body.Close()
			if got := resp.Header.Get("Cache-Control"); got != test.WantHeader {
				t.Errorf("Cache-Control = %q, want %q", got, test.WantHeader)
			}
		})
	}
}
