package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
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
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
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
	}, { // Test 2b: A series answers from its own record.
		Path: "/watch/panel?id=77&region=US&media=tv", WantStatus: http.StatusOK,
		WantContains: []string{`data-provider="Hulu"`},
	}, { // Test 2c: An unknown media kind is refused.
		Path: "/watch/panel?id=77&region=US&media=radio", WantStatus: http.StatusBadRequest,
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

// seq returns the ids from first to last, comma-separated.
func seq(first, last int) string {
	ids := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		ids = append(ids, strconv.Itoa(i))
	}
	return strings.Join(ids, ",")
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

// TestParseIDs checks id lists are deduped, bounded, and strict.
func TestParseIDs(t *testing.T) {
	t.Parallel()
	many := make([]string, maxBadgeIDs+1)
	for i := range many {
		many[i] = strconv.Itoa(i + 1)
	}
	full := strings.Join(many[:maxBadgeIDs], ",")
	tests := []struct {
		In         string
		WantResult []int
		WantOK     bool
	}{{ // Test 0: A plain list keeps its order.
		In: "3,1,2", WantResult: []int{3, 1, 2}, WantOK: true,
	}, { // Test 1: Repeats and spaces are folded.
		In: " 3, 3 ,1", WantResult: []int{3, 1}, WantOK: true,
	}, { // Test 2: Exactly the cap passes.
		In: full, WantOK: true,
	}, { // Test 3: One past the cap is refused.
		In: strings.Join(many, ","), WantOK: false,
	}, { // Test 4: Empty is allowed and holds nothing.
		In: "", WantOK: true,
	}, { // Test 5: A non-number is refused.
		In: "1,x", WantOK: false,
	}, { // Test 6: Zero is refused.
		In: "0", WantOK: false,
	}, { // Test 7: A trailing comma is refused.
		In: "1,", WantOK: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := parseIDs(test.In)
			if ok != test.WantOK {
				t.Fatalf("ok = %v, want %v", ok, test.WantOK)
			}
			if test.WantResult == nil {
				return
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWatchBadges checks the badge endpoint names only included services per
// movie and country, leaves out failures, and refuses bad input.
func TestWatchBadges(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	tests := []struct {
		Path       string
		WantStatus int
		WantResult badgeAnswer
		WantCache  string
	}{{ // Test 0: Default country lists included services only, not rentals.
		Path: "/watch/badges?ids=1", WantStatus: http.StatusOK,
		WantResult: badgeAnswer{Region: "US", Movies: map[string][]string{"1": {"Max"}}},
		WantCache:  watchMaxAge,
	}, { // Test 1: Another country answers for itself; a movie with no
		// record is simply absent.
		Path: "/watch/badges?ids=1,4&region=gb", WantStatus: http.StatusOK,
		WantResult: badgeAnswer{Region: "GB", Movies: map[string][]string{"1": {"Netflix"}}},
		WantCache:  watchMaxAge,
	}, { // Test 2: A failed lookup is left out and the answer is not cached.
		Path: "/watch/badges?ids=1,9", WantStatus: http.StatusOK,
		WantResult: badgeAnswer{Region: "US", Movies: map[string][]string{"1": {"Max"}}},
		WantCache:  "no-store",
	}, { // Test 3: No titles at all are refused.
		Path: "/watch/badges", WantStatus: http.StatusBadRequest,
	}, { // Test 3b: Series answer under shows, beside films.
		Path: "/watch/badges?ids=1&tv=77", WantStatus: http.StatusOK,
		WantResult: badgeAnswer{Region: "US", Movies: map[string][]string{"1": {"Max"}},
			Shows: map[string][]string{"77": {"Hulu"}}},
		WantCache: watchMaxAge,
	}, { // Test 3c: More than the cap across both lists is refused.
		Path:       "/watch/badges?ids=" + seq(1, 13) + "&tv=" + seq(1, 12),
		WantStatus: http.StatusBadRequest,
	}, { // Test 4: A bad region is refused.
		Path: "/watch/badges?ids=1&region=x1", WantStatus: http.StatusBadRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			resp, err := http.Get(site.URL + test.Path)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != test.WantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, test.WantStatus)
			}
			if test.WantStatus != http.StatusOK {
				return
			}
			if got := resp.Header.Get("Cache-Control"); got != test.WantCache {
				t.Errorf("Cache-Control = %q, want %q", got, test.WantCache)
			}
			var got badgeAnswer
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWatchServices checks the service list endpoint folds channels and tiers
// into one service each, leaves out stores, and refuses bad input.
func TestWatchServices(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	logo := "https://image.tmdb.org/t/p/w92"
	tests := []struct {
		Path       string
		WantStatus int
		WantResult servicesAnswer
		WantCache  string
	}{{ // Test 0: The default country lists each service once, most prominent
		// first, named and pictured by the provider that is the service itself.
		Path: "/watch/services", WantStatus: http.StatusOK,
		WantResult: servicesAnswer{Region: "US", Services: []model.Service{
			{Name: "Netflix", LogoURL: logo + "/netflix.jpg"},
			{Name: "Paramount Plus", LogoURL: logo + "/paramount.jpg"},
			{Name: "Starz", LogoURL: logo + "/starz.jpg"},
		}},
		WantCache: servicesMaxAge,
	}, { // Test 1: A country code in any case names that country.
		Path: "/watch/services?region=us", WantStatus: http.StatusOK,
		WantResult: servicesAnswer{Region: "US", Services: []model.Service{
			{Name: "Netflix", LogoURL: logo + "/netflix.jpg"},
			{Name: "Paramount Plus", LogoURL: logo + "/paramount.jpg"},
			{Name: "Starz", LogoURL: logo + "/starz.jpg"},
		}},
		WantCache: servicesMaxAge,
	}, { // Test 2: An upstream failure is a bad gateway, never cached.
		Path: "/watch/services?region=GB", WantStatus: http.StatusBadGateway, WantCache: "no-store",
	}, { // Test 3: A bad region is refused.
		Path: "/watch/services?region=usa", WantStatus: http.StatusBadRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			resp, err := http.Get(site.URL + test.Path)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != test.WantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, test.WantStatus)
			}
			if test.WantCache != "" {
				if got := resp.Header.Get("Cache-Control"); got != test.WantCache {
					t.Errorf("Cache-Control = %q, want %q", got, test.WantCache)
				}
			}
			if test.WantStatus != http.StatusOK {
				return
			}
			var got servicesAnswer
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
