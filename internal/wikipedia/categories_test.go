package wikipedia

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
)

func TestShotInPlace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		WantOK     bool
		In         string
	}{{ // Test 0: A film category names its place.
		In: "Category:Films shot in Mexico City", WantResult: "Mexico City", WantOK: true,
	}, { // Test 1: A leading "the" is dropped.
		In: "Category:Films shot in the Philippines", WantResult: "Philippines", WantOK: true,
	}, { // Test 2: A television category names its place.
		In: "Category:Television shows filmed in Vancouver", WantResult: "Vancouver", WantOK: true,
	}, { // Test 3: Another category is not a place.
		In: "Category:2024 films", WantResult: "", WantOK: false,
	}, { // Test 4: A category set in a place is not where it shot.
		In: "Category:Films set in London", WantResult: "", WantOK: false,
	}, { // Test 5: A prefix with no place is not a place.
		In: "Category:Films shot in ", WantResult: "", WantOK: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := shotInPlace(test.In)
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("place mismatch (-want +got):\n%s", diff)
			}
			if ok != test.WantOK {
				t.Errorf("ok = %v, want %v", ok, test.WantOK)
			}
		})
	}
}

func TestWideCoord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult bool
		Kind       string
		Dim        int
	}{
		{Kind: "country", WantResult: true},                   // Test 0: A country.
		{Kind: "adm1st", Dim: 600_000, WantResult: true},      // Test 1: A large state.
		{Kind: "adm1st", Dim: 100_000, WantResult: false},     // Test 2: A region at the default size.
		{Kind: "adm2nd", Dim: 30_000, WantResult: false},      // Test 3: A county or a city council.
		{Kind: "city", Dim: 500_000, WantResult: false},       // Test 4: A city sized as its metro area.
		{Kind: "landmark", Dim: 1_000, WantResult: false},     // Test 5: A building.
		{Kind: "", Dim: 150_000, WantResult: true},            // Test 6: An untyped large valley.
		{Kind: "", Dim: 0, WantResult: false},                 // Test 7: Untyped and unsized.
		{Kind: "waterbody", Dim: 1_000_000, WantResult: true}, // Test 8: A sea.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := wideCoord(test.Kind, test.Dim); got != test.WantResult {
				t.Errorf("wideCoord(%q, %d) = %v, want %v", test.Kind, test.Dim, got, test.WantResult)
			}
		})
	}
}

// newCategoryAPI serves a canned category list and coordinate batch.
func newCategoryAPI(t *testing.T, categories, coords string) *HTTPClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("prop") {
		case "categories":
			_, _ = w.Write([]byte(categories))
		case "coordinates|pageprops":
			_, _ = w.Write([]byte(coords))
		default:
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
}

func TestShotIn(t *testing.T) {
	t.Parallel()
	const link = "https://en.wikipedia.org/wiki/Some_Film"
	place := func(name string, lat, lon float64) model.Location {
		loc := model.ResolvedLocation(name, "wikipedia", lat, lon)
		loc.SourceURL = link
		return loc
	}
	wideLoc := func(name string, lat, lon float64) model.Location {
		loc := place(name, lat, lon)
		loc.Wide = true
		return loc
	}
	tests := []struct {
		WantResult []model.Location
		Categories string
		Coords     string
	}{{ // Test 0: Shot-in places resolve in category order, through a
		// redirect, with the state marked wide and the placeless one dropped.
		Categories: `{"query":{"pages":[{"categories":[` +
			`{"title":"Category:2024 films"},` +
			`{"title":"Category:Films shot in London"},` +
			`{"title":"Category:Films shot in the Philippines"},` +
			`{"title":"Category:Films shot in Norfolk"},` +
			`{"title":"Category:Films shot in California"}]}]}}`,
		Coords: `{"query":{"redirects":[{"from":"Philippines","to":"The Philippines"}],"pages":[` +
			`{"title":"California","coordinates":[{"lat":37,"lon":-120,"type":"adm1st","dim":"1000000"}]},` +
			`{"title":"Norfolk"},` +
			`{"title":"The Philippines","coordinates":[{"lat":13,"lon":122,"type":"country","dim":"1000000"}]},` +
			`{"title":"London","coordinates":[{"lat":51.507,"lon":-0.128,"type":"city","dim":"10000"}]}]}}`,
		WantResult: []model.Location{
			place("London", 51.507, -0.128),
			wideLoc("The Philippines", 13, 122),
			wideLoc("California", 37, -120),
		},
	}, { // Test 1: No shot-in category asks for no coordinates.
		Categories: `{"query":{"pages":[{"categories":[{"title":"Category:2024 films"}]}]}}`,
		Coords:     `not json`,
		WantResult: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			c := newCategoryAPI(t, test.Categories, test.Coords)
			got, err := c.ShotIn(context.Background(), "Some_Film")
			if err != nil {
				t.Fatalf("ShotIn: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMetersUnmarshal(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult meters
		In         string
	}{
		{In: `"10000"`, WantResult: 10000}, // Test 0: Digits in a string, as the API sends.
		{In: `250000`, WantResult: 250000}, // Test 1: A plain number.
		{In: `"10km"`, WantResult: 0},      // Test 2: Unreadable counts as unknown.
		{In: `null`, WantResult: 0},        // Test 3: Null counts as unknown.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got meters
			if err := json.Unmarshal([]byte(test.In), &got); err != nil {
				t.Fatalf("Unmarshal(%s): %v", test.In, err)
			}
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestShotInBlankTitle(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		t.Error("request made for a blank title")
	}))
	t.Cleanup(srv.Close)
	c := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
	got, err := c.ShotIn(context.Background(), " ")
	if err != nil || got != nil {
		t.Errorf("ShotIn(blank) = %v, %v, want nil, nil", got, err)
	}
}
