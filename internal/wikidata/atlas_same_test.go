package wikidata

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/sameplace"
)

// twiceWorld returns a copy with Trilith Studios recorded twice, a title at
// each record, one at both, and a stage inside the record that goes.
func twiceWorld() *atlasData {
	return &atlasData{
		Spots: []atlasSpot{
			{Label: "Pinewood Atlanta Studios", Within: []string{"Q24075247", "Q30", "Q1428"}, Kind: "building"},
			{Label: "Trilith Studios", Within: []string{"Q101546977", "Q30"}, Kind: "studio", At: &atlasPoint{33.4, -84.5}},
			{Label: "Stage 1", Within: []string{"Q9", "Q24075247", "Q30", "Q1428"}},
			{Label: "Atlanta", Within: []string{"Q23556", "Q30", "Q1428"}, Kind: "city"},
		},
		Films: []atlasFilm{
			{Title: "Both", IMDBID: "tt1", Spots: []int32{0, 1}}, {Title: "Old", IMDBID: "tt2", Spots: []int32{3, 0}},
			{Title: "New", IMDBID: "tt3", Spots: []int32{1}}, {Title: "Stage", IMDBID: "tt4", Spots: []int32{2}},
			{Title: "Doubted", IMDBID: "tt5", Spots: []int32{0, 1}},
		},
		Unconfirmed: []atlasDrop{
			{IMDBID: "tt1", Spot: 1, Why: DropElsewhere}, {IMDBID: "tt5", Spot: 0, Why: DropElsewhere},
			{IMDBID: "tt5", Spot: 1, Why: DropCategory}, {IMDBID: "tt3", Spot: 1, Why: DropElsewhere},
		},
		Dropped: []atlasDrop{{IMDBID: "tt6", Spot: 0, Why: DropWrong}, {IMDBID: "tt6", Spot: 1, Why: DropWrong},
			{IMDBID: "tt7", Spot: 0, Why: DropWrong}},
	}
}

// TestMergeSame checks a place recorded twice becomes one: each title counts
// once, a doubt stands only when both records leave it, the place lies in all
// that either record says, and merging again changes nothing.
func TestMergeSame(t *testing.T) {
	t.Parallel()
	d := twiceWorld()
	d.index()
	for range 2 {
		var titles []string
		for _, f := range d.filmsAt([]string{"Q101546977"}) {
			titles = append(titles, f.Title+" "+f.Why)
		}
		if diff := cmp.Diff([]string{"Both ", "Old ", "New elsewhere", "Stage ", "Doubted category"}, titles); diff != "" {
			t.Errorf("titles mismatch (-want +got):\n%s", diff)
		}
		if got := len(d.filmsAt([]string{"Q24075247"})); got != 0 {
			t.Errorf("the record that goes keeps %d titles", got)
		}
		if got := len(d.filmsAt([]string{"Q1428"})); got != 5 {
			t.Errorf("Georgia lists %d titles, want 5", got)
		}
		want := []atlasDrop{{IMDBID: "tt6", Spot: 1, Why: DropWrong}, {IMDBID: "tt7", Spot: 1, Why: DropWrong}}
		if diff := cmp.Diff(want, d.Dropped); diff != "" {
			t.Errorf("drops mismatch (-want +got):\n%s", diff)
		}
		if got := d.Spots[1].Kind; got != "studio" {
			t.Errorf("kind = %q, want studio", got)
		}
		d.index()
	}
	alone := &atlasData{Spots: []atlasSpot{{Label: "Pinewood Atlanta Studios", Within: []string{"Q24075247", "Q30"}}},
		Films: []atlasFilm{{Title: "Old", IMDBID: "tt2", Spots: []int32{0}}}}
	alone.index()
	if got := alone.filmsAt([]string{"Q101546977"}); len(got) != 1 || got[0].Place != "Trilith Studios" {
		t.Errorf("with only the record that goes, titles = %+v, want one at Trilith Studios", got)
	}
}

// TestSameAddresses checks every old address, item, and name of a place
// recorded twice leads to its one page.
func TestSameAddresses(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"search":[{"id":"Q24075247","match":{"text":"Old Lot"}}]}`))
	}))
	t.Cleanup(srv.Close)
	d := twiceWorld()
	d.index()
	a := NewAtlas(New(WithEntityEndpoint(srv.URL)))
	a.swap(d)
	const want = "trilith-studios-georgia"
	for _, slug := range []string{want, "trilith-studios", "trilith-studios-united-states", "pinewood-atlanta",
		"pinewood-atlanta-studios", "pinewood-atlanta-studios-georgia"} {
		if got, ok, _ := a.AddressBySlug(slug); !ok || got.Slug != want {
			t.Errorf("address %s leads to %q, want %q", slug, got.Slug, want)
		}
	}
	for _, name := range []string{"Q24075247", "Pinewood Atlanta", "pinewood atlanta studios", "Old Lot"} {
		if got, ok, err := a.AddressFor(t.Context(), name); err != nil || !ok || got.Slug != want {
			t.Errorf("%q leads to %q, %v, want %q", name, got.Slug, err, want)
		}
	}
	taken := twiceWorld()
	taken.Spots[3].Label = "Pinewood Atlanta"
	taken.index()
	if got, _ := taken.addresses.at("pinewood-atlanta"); got.Item != "Q23556" {
		t.Errorf("a place with the address itself lost it to %s", got.Item)
	}
	if diff := cmp.Diff([]string{"Q101546977"}, sameItems(d), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("pages mismatch (-want +got):\n%s", diff)
	}
}

// sameItems returns the items of the pages for places the hand list names.
func sameItems(d *atlasData) []string {
	var out []string
	for _, addr := range d.addresses.all {
		for _, p := range sameplace.All() {
			if addr.Item == p.Goes || addr.Item == p.Stays {
				out = append(out, addr.Item)
			}
		}
	}
	return out
}

// TestWarnerLot checks the Burbank lot, recorded twice with its point on one
// record only, is one place on the map with the titles of both, and that the
// address of each record leads to it.
func TestWarnerLot(t *testing.T) {
	t.Parallel()
	d := &atlasData{
		Spots: []atlasSpot{
			{Label: "Warner Brothers Burbank Studios", Within: []string{"Q18887912", "Q30", "Q99"}, Kind: "studio"},
			{Label: "Warner Bros. Studios, Burbank", Within: []string{"Q16683162", "Q30", "Q99"}, Kind: "studio",
				At: &atlasPoint{34.148697, -118.337561}},
		},
		Films: []atlasFilm{
			{Title: "Old Record", IMDBID: "tt1", Spots: []int32{0}},
			{Title: "New Record", IMDBID: "tt2", Spots: []int32{1}},
			{Title: "Both Records", IMDBID: "tt3", Spots: []int32{0, 1}},
		},
	}
	d.index()
	var titles []string
	for _, f := range d.filmsAt([]string{"Q16683162"}) {
		titles = append(titles, f.Title)
	}
	if diff := cmp.Diff([]string{"Old Record", "New Record", "Both Records"}, titles); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	for _, f := range d.Films {
		if diff := cmp.Diff([]int32{1}, f.Spots); diff != "" {
			t.Errorf("%s: spots mismatch (-want +got):\n%s", f.Title, diff)
		}
	}
	a := NewAtlas(New())
	a.swap(d)
	const want = "warner-bros-studios-burbank-california"
	for _, slug := range []string{want, "warner-brothers-burbank-studios-california", "warner-brothers-burbank-studios"} {
		if got, ok, _ := a.AddressBySlug(slug); !ok || got.Slug != want {
			t.Errorf("address %s leads to %q, want %q", slug, got.Slug, want)
		}
	}
}
