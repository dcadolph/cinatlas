package wikidata

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// TestSpotWithinSlips checks a listed spot leaves the country it is in by
// mistake, and that disputed places and places over a border keep all theirs.
func TestSpotWithinSlips(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Spot       string
		Places     []string
		WantResult []string
	}{{ // Test 0: Stralsund is German only.
		Spot: "Q4065", Places: []string{"Q183", "Q1196", "Q35"}, WantResult: []string{"Q183"},
	}, { // Test 1: The church in Radruż is Polish only.
		Spot: "Q421806", Places: []string{"Q36", "Q54175", "Q212"}, WantResult: []string{"Q36"},
	}, { // Test 2: So is the museum in Lubaczów.
		Spot: "Q16913424", Places: []string{"Q36", "Q212"}, WantResult: []string{"Q36"},
	}, { // Test 3: Shanghai County is Chinese only.
		Spot: "Q11359590", Places: []string{"Q148", "Q8686", "Q865"}, WantResult: []string{"Q148"},
	}, { // Test 4: Simferopol is disputed, and stays under both.
		Spot: "Q19566", Places: []string{"Q159", "Q212"}, WantResult: []string{"Q159", "Q212"},
	}, { // Test 5: The Bieszczady cross a border.
		Spot: "Q125529", Places: []string{"Q36", "Q214"}, WantResult: []string{"Q214", "Q36"},
	}, { // Test 6: A place in Denmark stays there.
		Spot: "Q1748", Places: []string{"Q35"}, WantResult: []string{"Q35"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := countriesOf(spotWithin(test.Spot, test.Places))
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDropNameless checks a title shot only at places without a name leaves the
// counts and the pages, and one with a named place stays, point or none.
func TestDropNameless(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Within: []string{"Q48758652", "Q142"}, At: &atlasPoint{49.1, 0.2}},
		{Label: "Hotel Flanders", Within: []string{"Q9999905", "Q142"}},
	}, Films: []atlasFilm{
		{Title: "Nameless", IMDBID: "tt1", Spots: []int32{0}},
		{Title: "Named", IMDBID: "tt2", Spots: []int32{1}},
		{Title: "Both", IMDBID: "tt3", Spots: []int32{0, 1}},
	}}
	d.index()
	var got []string
	for _, f := range d.filmsAt([]string{"Q142"}) {
		got = append(got, f.Title)
	}
	if diff := cmp.Diff([]string{"Named", "Both"}, got); diff != "" {
		t.Errorf("titles in the country mismatch (-want +got):\n%s", diff)
	}
}

// TestLogNewTies checks only a spot newly in several countries is logged.
func TestLogNewTies(t *testing.T) {
	t.Parallel()
	last := &atlasData{Spots: []atlasSpot{
		{Label: "Simferopol", Within: []string{"Q19566", "Q159", "Q212"}},
		{Label: "Paris", Within: []string{"Q90", "Q142"}},
		{},
	}}
	data := &atlasData{Spots: []atlasSpot{
		{Label: "Simferopol", Within: []string{"Q19566", "Q212", "Q159"}},
		{Label: "Paris", Within: []string{"Q90", "Q142", "Q183"}},
		{Label: "Belfast", Within: []string{"Q10686", "Q26", "Q145"}},
		{},
	}}
	tests := []struct {
		Last      *atlasData
		WantLines int
	}{
		{Last: last, WantLines: 1}, // Test 0: Paris is newly in Germany too.
		{Last: nil, WantLines: 0},  // Test 1: Nothing to compare with.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			ctx := logutil.WithLogger(t.Context(), slog.New(slog.NewTextHandler(&out, nil)))
			logNewTies(ctx, test.Last, data)
			if got := strings.Count(out.String(), "newly in several countries"); got != test.WantLines {
				t.Errorf("logged %d lines, want %d:\n%s", got, test.WantLines, out.String())
			}
			if test.WantLines > 0 && !strings.Contains(out.String(), `countries="France, Germany"`) {
				t.Errorf("the line does not name both countries:\n%s", out.String())
			}
		})
	}
}

// TestListedUnder checks a disputed place names its countries, and a place in
// one country or over a plain border names none.
func TestListedUnder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Within     []string
		WantResult []string
	}{{ // Test 0: Simferopol, in Crimea.
		Within: []string{"Q19566", "Q212", "Q7835", "Q159"}, WantResult: []string{"Russia", "Ukraine"},
	}, { // Test 1: Kashmir itself, in three.
		Within: []string{"Q43100", "Q668", "Q843", "Q148"}, WantResult: []string{"China", "India", "Pakistan"},
	}, { // Test 2: The Tatra Mountains cross a border nobody disputes.
		Within: []string{"Q194263", "Q36", "Q214"},
	}, { // Test 3: Sevastopol, recorded in one country only.
		Within: []string{"Q7525", "Q212"},
	}, { // Test 4: A place in no country.
		Within: []string{"Q9999905"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, listedUnder(test.Within)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCoversDisputed checks a disputed place gets no card, though its record
// gives one country, and that its address still leads to it.
func TestCoversDisputed(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Sevastopol", Within: []string{"Q7525", "Q212"}, Kind: "city"},
		{Label: "Odesa", Within: []string{"Q1874", "Q212"}, Kind: "city"},
		{Label: "Yalta", Within: []string{"Q128499", "Q7835", "Q159", "Q212"}, Kind: "city"},
	}}
	for i := range 9 {
		d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(i), IMDBID: fmt.Sprintf("tt%d", i), Spots: []int32{int32(i % 3)}})
	}
	d.index()
	a := NewAtlas(New())
	a.swap(d)
	var got []string
	for _, c := range a.Covers(coverWhole) {
		got = append(got, c.Label)
	}
	if diff := cmp.Diff([]string{"Odesa"}, got); diff != "" {
		t.Errorf("cards mismatch (-want +got):\n%s", diff)
	}
	addr, found, _ := a.AddressBySlug("yalta")
	if !found || !cmp.Equal(addr.Disputed, []string{"Russia", "Ukraine"}) {
		t.Errorf("Yalta = %+v, %v, want a page listed under both", addr, found)
	}
}
