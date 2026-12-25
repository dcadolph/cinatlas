package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testAddresses answers two places named Austin, and nothing while loading.
type testAddresses struct {
	// loading makes every address unknown for now.
	loading bool
	// err fails every name.
	err error
}

// austins are the two places testAddresses knows.
var austins = []wikidata.Address{
	{Item: "Q16559", Name: "Austin, Texas", Label: "Austin", Slug: "austin-texas", Films: 30},
	{Item: "Q3", Name: "Austin, Texas", Label: "Austin", Slug: "austin-texas-q3", Films: 2},
	{Item: "Q2166303", Name: "Austin, Minnesota", Label: "Austin", Slug: "austin-minnesota", Films: 1},
}

// AddressBySlug finds one of the Austins.
func (a testAddresses) AddressBySlug(slug string) (wikidata.Address, bool, bool) {
	if a.loading {
		return wikidata.Address{}, false, false
	}
	if slug == "austin" {
		return austins[0], true, true
	}
	for _, addr := range austins {
		if addr.Slug == slug {
			return addr, true, true
		}
	}
	return wikidata.Address{}, false, true
}

// AddressFor knows only the name Austin.
func (a testAddresses) AddressFor(_ context.Context, name string) (wikidata.Address, bool, error) {
	if a.err != nil || a.loading || name != "Austin" {
		return wikidata.Address{}, false, a.err
	}
	return austins[0], true, nil
}

// AlsoNamed returns the other Austin.
func (a testAddresses) AlsoNamed(item string) []wikidata.Address {
	if item == austins[0].Item {
		return austins[1:]
	}
	return austins[:1]
}

// Nearby offers one richer place to the Austin in Minnesota.
func (a testAddresses) Nearby(item string, _ int, _ float64, _ int) []wikidata.NearPlace {
	if item != "Q2166303" {
		return nil
	}
	return []wikidata.NearPlace{{KM: 145, Address: wikidata.Address{
		Item: "Q36091", Name: "Minneapolis, Minnesota", Slug: "minneapolis-minnesota", Films: 41}}}
}

// TestPlaceAddressPages checks a place's own address, the redirect that leads
// a searched name to it, and what an unknown or unready address answers.
func TestPlaceAddressPages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Addresses    testAddresses
		Path         string
		WantStatus   int
		WantLocation string
		WantRetry    string
		WantContains []string
	}{{ // Test 0: A place page says what it lists, by item, at its one address.
		Path: "/place/austin-texas", WantStatus: http.StatusOK,
		WantContains: []string{
			"<title>Movies filmed in Austin, Texas · cinatlas</title>",
			`content="30 movies and series filmed in Austin, Texas, including Heat and Night Shift."`,
			`<link rel="canonical" href="https://cinatlas.com/place/austin-texas">`,
			`Also: <a href="/place/austin-minnesota">Austin, Minnesota</a>`,
			`data-q="Q16559"`, `action="/place/austin-texas"`, `href="/place/austin-texas?page=2"`,
		},
	}, { // Test 1: The pager keeps the order, and the canonical address drops it.
		Path: "/place/austin-texas?sort=az&decade=1990&page=2", WantStatus: http.StatusOK,
		WantContains: []string{
			`href="/place/austin-texas?decade=1990&amp;page=1&amp;sort=az"`,
			`<link rel="canonical" href="https://cinatlas.com/place/austin-texas">`,
			`content="Movies and series filmed in Austin, Texas."`,
		},
	}, { // Test 2: A name that means one place leads to its address for good.
		Path: "/place?q=Austin&sort=az&page=2&mine=1", WantStatus: http.StatusMovedPermanently,
		WantLocation: "/place/austin-texas?mine=1&page=2&sort=az",
	}, { // Test 3: A plain search leads to the plain address.
		Path: "/place?q=Austin", WantStatus: http.StatusMovedPermanently, WantLocation: "/place/austin-texas",
	}, { // Test 4: A name with no address of its own shows its films where it is.
		Path: "/place?q=Middle+of+Texas", WantStatus: http.StatusOK,
		WantContains: []string{
			`data-q="Middle of Texas"`, `<input type="hidden" name="q" value="Middle of Texas">`,
			`href="/place?page=2&amp;q=Middle&#43;of&#43;Texas"`,
		},
	}, { // Test 5: A failed lookup does too.
		Addresses: testAddresses{err: errors.New("down")}, Path: "/place?q=Austin", WantStatus: http.StatusOK,
	}, { // Test 6: No such place.
		Path: "/place/atlantis", WantStatus: http.StatusNotFound,
		WantContains: []string{"No place lives at that address"},
	}, { // Test 7: Addresses not known yet ask for another try, never a 404.
		Addresses: testAddresses{loading: true}, Path: "/place/austin-texas",
		WantStatus: http.StatusServiceUnavailable, WantRetry: "60",
		WantContains: []string{"still loading"},
	}, { // Test 8: A page past the last is no page.
		Path: "/place/austin-texas?page=9", WantStatus: http.StatusNotFound,
		WantContains: []string{"There is no page 9 for Austin, Texas."},
	}, { // Test 9: The films answer keeps its own route.
		Path: "/place/films?q=Q16559", WantStatus: http.StatusOK, WantContains: []string{`"total":30`},
	}, { // Test 10: A plain name leads to the place that owns it, with its parameters.
		Path: "/place/austin?sort=az", WantStatus: http.StatusMovedPermanently,
		WantLocation: "/place/austin-texas?sort=az",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.UsePlaceAddresses(test.Addresses)
			rec := httptest.NewRecorder()
			s.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
			if rec.Code != test.WantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Location"); got != test.WantLocation {
				t.Errorf("location = %q, want %q", got, test.WantLocation)
			}
			if got := rec.Header().Get("Retry-After"); got != test.WantRetry {
				t.Errorf("retry after = %q, want %q", got, test.WantRetry)
			}
			for _, want := range test.WantContains {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("page lacks %q", want)
				}
			}
			if t.Failed() {
				for line := range strings.Lines(rec.Body.String()) {
					if strings.Contains(line, "/place") || strings.Contains(line, "content=") {
						t.Log(strings.TrimSpace(line))
					}
				}
			}
		})
	}
}

// TestTitlePageHead checks a title page asks the question people type and
// names its one address, however the visitor got there.
func TestTitlePageHead(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	_, body := fetch(t, site, "/movie?q=heat")
	for _, want := range []string{
		"<title>Where was Heat filmed? · cinatlas</title>",
		`<link rel="canonical" href="https://cinatlas.com/movie/1-heat">`,
		`content="Where Heat (1995) was filmed: Los Angeles, Venice Beach, and Toronto. With a source for each place."`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

// TestTitleDescription checks exact places lead and long lists are counted.
func TestTitleDescription(t *testing.T) {
	t.Parallel()
	at := func(names ...string) []model.Location {
		var out []model.Location
		for _, n := range names {
			out = append(out, model.Location{Name: strings.TrimPrefix(n, "*"), Wide: strings.HasPrefix(n, "*")})
		}
		return out
	}
	tests := []struct {
		Year       int
		Animated   bool
		Locations  []model.Location
		SetIn      []model.Location
		WantResult string
	}{{ // Test 0: Nothing on record.
		Year: 2005, WantResult: "No filming place is on record yet for V (2005).",
	}, { // Test 1: One place, no year.
		Locations: at("Berlin"), WantResult: "Where V was filmed: Berlin. With a source for each place.",
	}, { // Test 2: A country gives way to a city, and a repeat counts once.
		Locations:  at("*Germany", "Berlin", "Berlin"),
		WantResult: "Where V was filmed: Berlin and Germany. With a source for each place.",
	}, { // Test 3: One over.
		Locations:  at("A", "B", "C", "D"),
		WantResult: "Where V was filmed: A, B, C, and 1 more place. With a source for each place.",
	}, { // Test 4: Many over.
		Locations:  at("A", "B", "C", "D", "E"),
		WantResult: "Where V was filmed: A, B, C, and 2 more places. With a source for each place.",
	}, { // Test 5: Animated, with a story place.
		Animated: true, SetIn: at("Norway"),
		WantResult: "V is animated, so it has no filming places. The story is set in Norway.",
	}, { // Test 6: Animated, with nothing else known.
		Animated: true, WantResult: "V is animated, so it has no filming places.",
	}, { // Test 7: Animated, with a place its article confirms.
		Animated: true, Locations: at("Berlin"),
		WantResult: "Where V was filmed: Berlin. With a source for each place.",
	}}
	for testNum, test := range tests {
		got := titleDescription(&model.Movie{Title: "V", Year: test.Year, Animated: test.Animated,
			Locations: test.Locations, SetIn: test.SetIn})
		if diff := cmp.Diff(test.WantResult, got); diff != "" {
			t.Errorf("test %d: mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestWithThe checks which names take "the".
func TestWithThe(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"United States":            "the United States",
		"Netherlands":              "the Netherlands",
		"Colorado River":           "the Colorado River",
		"Canary Islands":           "the Canary Islands",
		"Fall River, Rhode":        "Fall River, Rhode",
		"Paris, France":            "Paris, France",
		"Czech Republic":           "the Czech Republic",
		"Philippines":              "the Philippines",
		"The Hague, South Holland": "The Hague, South Holland",
	} {
		if got := withThe(name); got != want {
			t.Errorf("withThe(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestWarmFollowsAddresses checks a warm pass counts the page a searched
// place leads to.
func TestWarmFollowsAddresses(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.UsePlaceAddresses(testAddresses{})
	rec := warmGet(t.Context(), s.Routes(), "/place?q=Austin")
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want a redirect", rec.Code)
	}
	var asked []string
	routes := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		if r.URL.Path == "/place" {
			http.Redirect(w, r, "/place/austin-texas", http.StatusMovedPermanently)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	built := s.warmOnce(t.Context(), routes, 0)
	followed := 0
	for _, uri := range asked {
		if uri == "/place/austin-texas" {
			followed++
		}
	}
	if followed == 0 || built != len(asked)-followed {
		t.Errorf("built %d pages of %d requests, %d of them followed", built, len(asked), followed)
	}
}

// Similar knows Austin, and takes Austen for a slip of it.
func (a testAddresses) Similar(name string, _, _ int) []wikidata.Address {
	if a.loading || !strings.HasPrefix(name, "Aust") {
		return nil
	}
	return austins[:1]
}

// disputedAddress is testAddresses with its first place under two countries.
type disputedAddress struct{ testAddresses }

// AddressBySlug answers the first Austin as a disputed place.
func (disputedAddress) AddressBySlug(string) (wikidata.Address, bool, bool) {
	addr := austins[0]
	addr.Disputed = []string{"Russia", "Ukraine"}
	return addr, true, true
}

// TestDisputedPlacePage checks only a disputed place's page names the countries
// it is listed under.
func TestDisputedPlacePage(t *testing.T) {
	t.Parallel()
	const line = `<p class="place-also">Listed under Russia and Ukraine</p>`
	tests := []struct {
		Addresses PlaceAddresses
		WantLine  bool
	}{
		{Addresses: disputedAddress{}, WantLine: true}, // Test 0: A disputed place.
		{Addresses: testAddresses{}, WantLine: false},  // Test 1: Any other.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.UsePlaceAddresses(test.Addresses)
			rec := httptest.NewRecorder()
			s.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/place/austin-texas", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			if got := strings.Contains(rec.Body.String(), line); got != test.WantLine {
				t.Errorf("page has the line = %v, want %v", got, test.WantLine)
			}
			if !test.WantLine && strings.Contains(rec.Body.String(), "Listed under") {
				t.Error("a plain place says what it is listed under")
			}
		})
	}
}
