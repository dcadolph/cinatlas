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

// newCategoryAPI serves a canned article parse and coordinate batch.
func newCategoryAPI(t *testing.T, categories, coords string) *HTTPClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("prop") {
		case "categories|wikitext":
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
	}{{ // Test 0: Backed shot-in places resolve in category order, through a
		// redirect, with the state marked wide, the placeless one dropped, and
		// the hidden one skipped.
		Categories: `{"parse":{"categories":[` +
			`{"category":"2024_films"},` +
			`{"category":"Films_shot_in_London"},` +
			`{"category":"Films_shot_in_the_Philippines"},` +
			`{"category":"Films_shot_in_Norfolk"},` +
			`{"category":"Films_shot_in_California"},` +
			`{"category":"Films_shot_in_Peru","hidden":true}],` +
			`"wikitext":"==Production==\nIt was filmed in [[London]], the Philippines, Norfolk, ` +
			`and [[California]]. It was shot in Peru."}}`,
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
		Categories: `{"parse":{"categories":[{"category":"2024_films"}],"wikitext":"It was filmed in Rome."}}`,
		Coords:     `not json`,
		WantResult: nil,
	}, { // Test 2: A category the text does not back asks for no coordinates,
		// even though its own tag says "shot in".
		Categories: `{"parse":{"categories":[{"category":"Films_shot_in_Romania"}],` +
			`"wikitext":"It is set in [[Romania]]. It was filmed on sound stages.\n` +
			`[[Category:Films shot in Romania]]"}}`,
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

func TestFilmedNamed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult bool
		Wikitext   string
		Place      string
	}{{ // Test 0: A production sentence puts the shoot there.
		Wikitext: "==Production==\nThe film was shot on location in [[Kauai]], Hawaii.", Place: "Hawaii",
		WantResult: true,
	}, { // Test 1: The story's setting is not where it shot.
		Wikitext: "The film is set in [[Tibet]] and was filmed in Argentina.", Place: "Tibet",
		WantResult: false,
	}, { // Test 2: A gunshot in the plot backs nothing.
		Wikitext: "==Plot==\nHe is shot in Chicago.\n==Production==\nFilming took place in Toronto.",
		Place:    "Chicago", WantResult: false,
	}, { // Test 3: The section after the plot still counts.
		Wikitext: "==Plot==\nHe is shot in Chicago.\n==Production==\nFilming took place in Toronto.",
		Place:    "Toronto", WantResult: true,
	}, { // Test 4: A qualified name counts by the part before its qualifier.
		Wikitext: "Some scenes were filmed in Victoria.", Place: "Victoria (state)",
		WantResult: true,
	}, { // Test 5: A city and state name counts by the city.
		Wikitext: "Filming took place in Durham.", Place: "Durham, North Carolina",
		WantResult: true,
	}, { // Test 6: Part of a longer word is not the place.
		Wikitext: "It was filmed in Romeoville.", Place: "Rome",
		WantResult: false,
	}, { // Test 7: A category tag does not back itself.
		Wikitext: "A film.\n[[Category:Films shot in Malta]]", Place: "Malta",
		WantResult: false,
	}, { // Test 8: A plan that fell through is not a shoot.
		Wikitext: "Filming was planned in Ladakh, but production moved to Argentina.", Place: "Ladakh",
		WantResult: false,
	}, { // Test 9: A sentence about the shoot agrees, even without a filming verb.
		Wikitext: "==Legacy==\nHe watched the shooting of the film at [[Kitulgala]], [[Sri Lanka]].",
		Place:    "Sri Lanka", WantResult: true,
	}, { // Test 10: A story place beside a word about the shoot does not agree.
		Wikitext: "The film, shot in Spain, is set in Mexico.", Place: "Mexico",
		WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := filmedNamed(backingText(test.Wikitext), test.Place); got != test.WantResult {
				t.Errorf("filmedNamed(%q) = %v, want %v", test.Place, got, test.WantResult)
			}
		})
	}
}

// TestSections checks which text retells the story: a section inside a story
// section does too, and one after it at the same level does not.
func TestSections(t *testing.T) {
	t.Parallel()
	const article = "Lead.\n== Plot ==\nPlot text.\n=== Act one ===\nAct text.\n==== Deep ====\nDeep text.\n" +
		"=== Cast ===\nIn-plot cast.\n== Production ==\nProduction text.\n=== Story ===\nStory text.\n" +
		"=== Filming ===\nFilming text.\n== Cast ==\nCast text.\n=== Guests ===\nGuest text.\n== Release ==\nEnd."
	const wantShoot = "Lead.\n== Production ==\nProduction text.\n=== Filming ===\nFilming text.\n== Release ==\nEnd."
	if diff := cmp.Diff(wantShoot, storyless(article)); diff != "" {
		t.Errorf("storyless mismatch (-want +got):\n%s", diff)
	}
	const wantStory = "\nPlot text.\n\nAct text.\n\nDeep text.\n\nStory text.\n"
	if diff := cmp.Diff(wantStory, storyOnly(article)); diff != "" {
		t.Errorf("storyOnly mismatch (-want +got):\n%s", diff)
	}
}

// TestShotInCategoriesHidden checks a category in a hidden comment is not the
// article's.
func TestShotInCategoriesHidden(t *testing.T) {
	t.Parallel()
	got := shotInCategories("[[Category:Films shot in Rome]]\n<!-- unproven\n[[Category:Films shot in Paris]] -->")
	if diff := cmp.Diff(map[string]bool{"Rome": true}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestShotAtNameOtherEvents checks a place where the film was only shown or
// run from is not read as where it was shot.
func TestShotAtNameOtherEvents(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Text string
		Want bool
	}{{ // Test 0: Where it premiered, with the shoot named first.
		Text: "After a long shoot the film premiered in Toronto.",
	}, { // Test 1: The city's own festival.
		Text: "Shooting ended weeks before the Toronto International Film Festival.",
	}, { // Test 2: The office the shoot was run from.
		Text: "The shoot was run from a production office in Toronto.",
	}, { // Test 3: Shown first, and shot there.
		Text: "The film premiered in May, and its locations include Toronto.", Want: true,
	}, { // Test 4: A plain sentence about the shoot.
		Text: "The shoot was based in Toronto.", Want: true,
	}, { // Test 5: The place comes before the word for the shoot.
		Text: "Toronto was the main location.", Want: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := ShotAtName(test.Text, "Toronto"); got != test.Want {
				t.Errorf("ShotAtName(%q) = %t, want %t", test.Text, got, test.Want)
			}
		})
	}
}
