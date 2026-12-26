package locate

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestOnePlaceHomes checks a title's private homes are given as their town,
// once and at the town's point, and that a street address nobody checked is
// given as the town it ends in, or not at all.
func TestOnePlaceHomes(t *testing.T) {
	t.Parallel()
	at := func(item, name string) model.Location {
		loc := model.ResolvedLocation(name, "wikidata", 35.126, -106.536)
		loc.Item = item
		return loc
	}
	got := onePlace([]model.Location{
		at("Q133255718", "1 Example Drive"), at("Q34804", "Albuquerque"), at("Q133248754", "2 Example Lane"),
		at("Q900", "3 Example Drive, Los Angeles"), at("Q901", "4 Example Drive"), at("Q4646398", "9 Channel Nine Court"),
	})
	type row struct {
		Name string
		Lat  float64
	}
	rows := make([]row, 0, len(got))
	for _, l := range got {
		rows = append(rows, row{l.Name, l.Latitude})
	}
	want := []row{{"Albuquerque", 35.084444}, {"Los Angeles", 0}, {"9 Channel Nine Court", 35.126}}
	if diff := cmp.Diff(want, rows); diff != "" {
		t.Errorf("places mismatch (-want +got):\n%s", diff)
	}
}
