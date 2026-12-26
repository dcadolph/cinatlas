package wikidata

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// coverWorld returns a copy with a county that is mostly its city, a studio,
// six American cities, two French ones, and a sea in no country.
func coverWorld() *atlasData {
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Big County", Within: []string{"Q9999901", "Q30"}},
		{Label: "Big City", Within: []string{"Q9999902", "Q9999901", "Q30"}},
		{Label: "Old Studios", Within: []string{"Q9999903", "Q142"}},
		{Label: "Paris", Within: []string{"Q90", "Q142"}},
		{Label: "Montmartre", Within: []string{"Q9999904", "Q90", "Q142"}},
		{Label: "Some Sea", Within: []string{"Q9999905"}},
		{Label: "France", Within: []string{"Q142"}},
	}}
	for i := range 5 {
		d.Spots = append(d.Spots, atlasSpot{Label: fmt.Sprintf("Town %d", i), Within: []string{fmt.Sprintf("Q999991%d", i), "Q30"}})
	}
	counts := []int{1, 20, 19, 18, 5, 17, 1, 9, 8, 7, 6, 5}
	for spot, n := range counts {
		for i := range n {
			d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(spot, "-", i),
				IMDBID: fmt.Sprintf("tt%d%02d", spot, i), Spots: []int32{int32(spot)}})
		}
	}
	d.index()
	return d
}

// TestCovers checks the cards leave out countries, studios, counties that are
// one city, and places inside another card's, and cap each country.
func TestCovers(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	if got := a.Covers(coverWhole); got != nil {
		t.Errorf("covers before a copy loads = %v", got)
	}
	a.swap(coverWorld())
	var got []string
	for _, c := range a.Covers(coverWhole) {
		got = append(got, c.Name)
		if len(c.Titles) == 0 || len(c.Titles) > coverChoices {
			t.Errorf("%s offers %d titles", c.Name, len(c.Titles))
		}
	}
	want := []string{"Paris, France", "Big City, United States", "Town 0, United States",
		"Town 1, United States", "Town 2, United States"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestDirectory checks places sit under their country and continent, with the
// ones in no country last.
func TestDirectory(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	if got := a.Directory(5); got != nil {
		t.Errorf("directory before a copy loads = %v", got)
	}
	a.swap(coverWorld())
	var got []string
	for _, continent := range a.Directory(8) {
		for _, c := range continent.Countries {
			line := continent.Name + "/" + c.Name + "/" + c.Country.Slug + ":"
			for _, p := range c.Places {
				line += " " + p.Name
			}
			got = append(got, line)
		}
	}
	want := []string{
		"Europe/France/france: Paris, France Old Studios, France",
		"North America/United States/: Big County, United States Big City, United States Town 0, United States Town 1, United States",
		"//: Some Sea",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestCountryOf checks a division gives its country and its own continent
// when it has one, and a place in two countries gives neither.
func TestCountryOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Within        []string
		WantCountry   string
		WantContinent string
	}{{ // Test 0: A city in a state.
		Within: []string{"Q16559", "Q30", "Q1439"}, WantCountry: "Q30", WantContinent: "North America",
	}, { // Test 1: A division on another continent than its country.
		Within: []string{"Q30971"}, WantCountry: "Q142", WantContinent: "Oceania",
	}, { // Test 2: A river through two countries.
		Within: []string{"Q1265", "Q30", "Q96"},
	}, { // Test 3: Nowhere.
		Within: []string{"Q905"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			country, continent := countryOf(test.Within)
			if country != test.WantCountry || continent != test.WantContinent {
				t.Errorf("countryOf = %q, %q, want %q, %q", country, continent, test.WantCountry, test.WantContinent)
			}
		})
	}
	for item, d := range divisions() {
		if d.country == "" && d.continent == "" {
			t.Errorf("%s %s has no continent", item, d.name)
		}
	}
}

// TestCoversHeld checks a held pair keeps its title off that place's card.
func TestCoversHeld(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New(), WithHeldPairs([]HeldPair{{IMDBID: "tt300", Place: "Q90"}}))
	a.swap(coverWorld())
	for _, c := range a.Covers(coverWhole) {
		for _, f := range c.Titles {
			if f.IMDBID == "tt300" {
				t.Errorf("%s offers the held title", c.Name)
			}
		}
	}
}
