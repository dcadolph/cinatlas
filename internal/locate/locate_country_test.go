package locate

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// TestSplitCountryOnly checks titles with only the country recorded are parted
// from the rest, each group in its order.
func TestSplitCountryOnly(t *testing.T) {
	t.Parallel()
	a, b := wikidata.Film{Title: "A"}, wikidata.Film{Title: "B", Why: wikidata.DropCountry}
	c, d := wikidata.Film{Title: "C", Why: wikidata.DropElsewhere}, wikidata.Film{Title: "D", Why: wikidata.DropCountry}
	rest, bare := splitCountryOnly([]wikidata.Film{a, b, c, d})
	if diff := cmp.Diff([]wikidata.Film{a, c}, rest); diff != "" {
		t.Errorf("rest mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]wikidata.Film{b, d}, bare); diff != "" {
		t.Errorf("bare mismatch (-want +got):\n%s", diff)
	}
}
