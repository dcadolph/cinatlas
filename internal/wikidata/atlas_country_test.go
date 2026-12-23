package wikidata

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/shotin"
)

// TestCountryOnly checks a country with nothing behind it leaves the number,
// and that a place inside it, a category, or a hand check brings it back.
func TestCountryOnly(t *testing.T) {
	t.Parallel()
	p := newAtlasPulls()
	spots := map[string][]string{"Q1": {"Q252"}, "Q2": {"Q252", "Q3630"}, "Q3": {"Q252"}, "Q4": {"Q252"}, "Q5": {"Q252"}, "Q6": {"Q17"}}
	for _, film := range []string{"Q1", "Q2", "Q3", "Q4", "Q5", "Q6"} {
		for _, spot := range spots[film] {
			feed(t, p, "films", map[string]string{"film": film, "imdb": "tt" + film, "links": "5", "spot": spot})
		}
		feed(t, p, "film labels", map[string]string{"film": film, "filmLabel": "Film " + film})
		feed(t, p, "origin spots", map[string]string{"film": film, "spot": spots[film][0]})
	}
	feed(t, p, "cited origins", map[string]string{"film": "Q5", "spot": "Q252"})
	feed(t, p, "spot labels", map[string]string{"spot": "Q252", "spotLabel": "Indonesia"},
		map[string]string{"spot": "Q3630", "spotLabel": "Jakarta"}, map[string]string{"spot": "Q17", "spotLabel": "Japan"})
	feed(t, p, "ancestry", map[string]string{"spot": "Q3630", "anc": "Q252"})
	var file bytes.Buffer
	err := shotin.Write(&file, shotin.Header{Places: []shotin.Place{{Item: "Q252", Name: "Indonesia"}},
		Sources: []shotin.Source{{Place: 0, Category: "Films shot in Indonesia"}}},
		[]shotin.Title{{IMDBID: "ttQ3", Name: "Film Q3", Sources: []int32{0}}})
	if err != nil {
		t.Fatal(err)
	}
	a := NewAtlas(New(), WithShotIn(func() io.Reader { return bytes.NewReader(file.Bytes()) }))
	// Film Q1's country is also its story's setting, which does not back it.
	drops := map[string]string{pairKey("Q1", "Q252"): DropSet}
	if _, err := a.addShotIn(p, drops); err != nil {
		t.Fatal(err)
	}
	data := assembleAtlas(time.Unix(0, 0), p, drops, nil, map[string][]string{"ttQ4": {"Q252"}})
	data.index()
	got := map[string]string{}
	for _, f := range data.filmsAt([]string{"Q252"}) {
		got[f.IMDBID] = f.Why
	}
	want := map[string]string{"ttQ1": DropCountry, "ttQ2": "", "ttQ3": "", "ttQ4": "", "ttQ5": ""}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("doubts mismatch (-want +got):\n%s", diff)
	}
	a.swap(data)
	if diff := cmp.Diff([]string{"Q252"}, a.CountryOnlyFor("ttQ1")); diff != "" {
		t.Errorf("CountryOnlyFor(ttQ1) mismatch (-want +got):\n%s", diff)
	}
	if got := a.CountryOnlyFor("ttQ2"); got != nil {
		t.Errorf("CountryOnlyFor(ttQ2) = %v, want none", got)
	}
	counts := map[string]int{}
	for _, addr := range data.addresses.all {
		counts[addr.Name] = addr.Films
	}
	if counts["Indonesia"] != 4 {
		t.Errorf("Indonesia counts %d titles, want 4", counts["Indonesia"])
	}
	if n, ok := counts["Japan"]; ok {
		t.Errorf("Japan is listed with %d titles, want it left out", n)
	}
}
