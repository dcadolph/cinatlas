package locate

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// TestAddStored checks a category's place links to its category when it is
// already listed, gives coordinates to one that had none, and joins when new.
func TestAddStored(t *testing.T) {
	t.Parallel()
	known := []model.Location{
		model.ResolvedLocation("Austin", "wikidata", 30.3, -97.7), model.UnresolvedLocation("Dallas", "wikidata")}
	at := func(name, link string, lat, lon float64) model.Location {
		loc := model.ResolvedLocation(name, CategorySource, lat, lon)
		loc.SourceURL = link
		return loc
	}
	wide := at("Texas", "t", 31, -99)
	wide.Wide = true
	got := addStored(known, []model.Location{
		at("Austin", "a", 30.3, -97.7), at("Dallas", "d", 32.8, -96.8), at("Houston", "h", 29.8, -95.4), wide})
	want := []model.Location{
		{Name: "Austin", Source: "wikidata", CategoryURL: "a", Resolved: true, Seconded: true},
		{Name: "Dallas", Source: CategorySource, SourceURL: "d", Resolved: true, Seconded: true},
		{Name: "Houston", Source: CategorySource, SourceURL: "h", Resolved: true},
	}
	skip := cmpopts.IgnoreFields(model.Location{}, "Latitude", "Longitude", "MapsURL", "EarthURL")
	if diff := cmp.Diff(want, got, skip); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if known[0].CategoryURL != "" {
		t.Error("the places passed in were changed")
	}
}

// TestAddStoredAlso checks another name stands beside today's, also when the
// article links the place by the other one.
func TestAddStoredAlso(t *testing.T) {
	t.Parallel()
	stored := model.ResolvedLocation("Disney Studios Australia", CategorySource, -33.9, 151.2)
	stored.Item, stored.Also = "Q919514", "Fox Studios Australia"
	mined := model.ResolvedLocation("Fox Studios Australia", "wikipedia", -33.9, 151.2)
	mined.Item = "Q919514"
	for testNum, known := range [][]model.Location{nil, {mined}} { // Test 0: New. Test 1: Already listed.
		got := addStored(known, []model.Location{stored})
		if len(got) != 1 || got[0].Name != "Disney Studios Australia" || got[0].Also != "Fox Studios Australia" {
			t.Errorf("test %d: addStored = %+v, want one place with both names", testNum, got)
		}
	}
}

// TestAddStoredMarked checks a place only a category records joins with its
// mark, loses it when another source names the place, and keeps out neither a
// backed place near it nor a backed country.
func TestAddStoredMarked(t *testing.T) {
	t.Parallel()
	at := func(name string, lat, lon float64, marked, wide bool) model.Location {
		loc := model.ResolvedLocation(name, CategorySource, lat, lon)
		loc.CategoryOnly, loc.Wide = marked, wide
		return loc
	}
	type kept struct {
		Name   string
		Marked bool
	}
	tests := []struct {
		Known, Stored, Shot []model.Location
		WantResult          []kept
	}{{ // Test 0: Nothing else is known.
		Stored: []model.Location{at("Dhaka", 23.8, 90.4, true, false)}, WantResult: []kept{{"Dhaka", true}},
	}, { // Test 1: Wikidata has it too.
		Known:      []model.Location{model.ResolvedLocation("Dhaka", "wikidata", 23.8, 90.4)},
		Stored:     []model.Location{at("Dhaka", 23.8, 90.4, true, false)},
		WantResult: []kept{{"Dhaka", false}},
	}, { // Test 2: The live article backs it.
		Stored:     []model.Location{at("Dhaka", 23.8, 90.4, true, false)},
		Shot:       []model.Location{at("Dhaka", 23.8, 90.4, false, false)},
		WantResult: []kept{{"Dhaka", false}},
	}, { // Test 3: A backed town near a marked one, listed after it.
		Stored:     []model.Location{at("Dhaka", 23.8, 90.4, true, false), at("Savar", 23.85, 90.27, false, false)},
		WantResult: []kept{{"Savar", false}},
	}, { // Test 4: A backed country beside a marked city.
		Stored:     []model.Location{at("Paris", 48.9, 2.35, true, false), at("France", 46, 2, false, true)},
		WantResult: []kept{{"Paris", true}, {"France", false}},
	}, { // Test 5: A marked country beside a marked city adds nothing.
		Stored:     []model.Location{at("Paris", 48.9, 2.35, true, false), at("Italy", 42, 12, true, true)},
		WantResult: []kept{{"Paris", true}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []kept
			for _, loc := range addShotIn(addStored(test.Known, test.Stored), test.Shot) {
				got = append(got, kept{loc.Name, loc.CategoryOnly})
			}
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestConfirmedMarked checks what the site shows unasked leaves out a place
// only a category records, and does not move it to the story's places.
func TestConfirmedMarked(t *testing.T) {
	t.Parallel()
	in := &Located{Filming: []model.Location{{Name: "Dhaka", CategoryOnly: true}, {Name: "Mumbai"}}}
	want := &Located{Filming: []model.Location{{Name: "Mumbai"}}}
	if diff := cmp.Diff(want, Confirmed(in)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if len(in.Filming) != 2 {
		t.Error("the places passed in were changed")
	}
}

// TestAtMarked checks a place's list puts marked titles last in any order,
// links their category, and leaves the contradicted ones out of its number.
func TestAtMarked(t *testing.T) {
	t.Parallel()
	hits := []wikidata.Film{
		{Title: "A", IMDBID: "tt1", Unconfirmed: true, Why: wikidata.DropElsewhere, Item: "Q1"},
		{Title: "B", IMDBID: "tt2", Unconfirmed: true, Why: wikidata.DropCategory, Item: "Q1"},
		{Title: "C", IMDBID: "tt3", Unconfirmed: true, Why: wikidata.DropSet, Item: "Q1"},
		{Title: "D", IMDBID: "tt4"},
	}
	s := &Service{
		places: wikidata.PlaceSearcherFunc(func(context.Context, string) ([]wikidata.Film, error) { return hits, nil }),
		finder: noFinder{},
		stored: func(string) []model.Location {
			return []model.Location{{Item: "Q2", SourceURL: "other", CategoryOnly: true},
				{Item: "Q1", SourceURL: "category", CategoryOnly: true}}
		},
	}
	got, err := s.At(t.Context(), "Town", AtQuery{Limit: 9, Sort: SortAZ})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, m := range got.Movies {
		titles = append(titles, m.Title+" "+m.CategoryURL)
	}
	if diff := cmp.Diff([]string{"C ", "D ", "B category", "A category"}, titles); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	if got.Total != 4 || got.Counted != 3 || got.Confirmed != 1 {
		t.Errorf("total, counted, confirmed = %d, %d, %d, want 4, 3, 1", got.Total, got.Counted, got.Confirmed)
	}
}

// noFinder knows no title.
type noFinder struct{}

// FindByIMDB finds nothing.
func (noFinder) FindByIMDB(context.Context, string) (*model.Movie, error) { return nil, nil }

// TestLocateOnePlace checks a place recorded twice is listed once, under the
// record that stays, whichever sources name it.
func TestLocateOnePlace(t *testing.T) {
	t.Parallel()
	place := func(name, source, item string) model.Location {
		loc := model.ResolvedLocation(name, source, 33.4738, -84.5152)
		loc.Item = item
		return loc
	}
	old := place("Pinewood Atlanta Studios", "wikidata", "Q24075247")
	svc := New(
		fixedResolver(&wikidata.Result{ArticleTitle: "A", SetIn: []model.Location{old},
			Filming: []model.Location{old, place("Trilith Studios", "wikidata", "Q101546977"), place("Atlanta", "wikidata", "Q23556")}}),
		fixedPlaces(nil), fixedDoubles(nil),
		fixedSections([]model.Location{place("Pinewood Atlanta Studios", "wikipedia", "Q24075247")}, nil),
		fixedShotIn(nil, nil), fixedCompanies(nil, nil), mapFinder{},
		WithStoredPlaces(func(string) []model.Location {
			return []model.Location{place("Trilith Studios", CategorySource, "Q101546977")}
		}),
	)
	got, err := svc.Locate(t.Context(), "tt1")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, loc := range append(got.Filming, got.SetIn...) {
		names = append(names, loc.Name+" "+loc.Item)
	}
	want := []string{"Trilith Studios Q101546977", "Atlanta Q23556", "Trilith Studios Q101546977"}
	if diff := cmp.Diff(want, names); diff != "" {
		t.Errorf("places mismatch (-want +got):\n%s", diff)
	}
	if got.Filming[0].Latitude != 33.472408 {
		t.Errorf("pin at %v, want the record that stays", got.Filming[0].Latitude)
	}
}
