package locate

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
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
		{Name: "Austin", Source: "wikidata", CategoryURL: "a", Resolved: true},
		{Name: "Dallas", Source: CategorySource, SourceURL: "d", Resolved: true},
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
