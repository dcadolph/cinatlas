package wikidata

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// addressWorld returns a copy with places that share names: two Austins, the
// country and the state of Georgia, and two Springfields in one state.
func addressWorld() *atlasData {
	d := &atlasData{
		Spots: []atlasSpot{
			{Label: "Austin", Within: []string{"Q16559", "Q30", "Q110426", "Q1439"}},
			{Label: "Austin", Within: []string{"Q2166303", "Q30", "Q1527"}},
			{Label: "Georgia", Within: []string{"Q1428", "Q30"}},
			{Label: "Georgia", Within: []string{"Q230"}},
			{Label: "Springfield", Within: []string{"Q900", "Q30", "Q1204"}},
			{Label: "Springfield", Within: []string{"Q28515", "Q30", "Q1204"}},
			{Label: "Mexico City", Within: []string{"Q1489", "Q96"}},
			{Label: "Paris", Within: []string{"Q90", "Q142"}},
			{Label: "Colorado River", Within: []string{"Q1265", "Q30", "Q816", "Q1261"}},
			{Label: "", Within: []string{"Q5", "Q30"}},
			{Label: "New York City", Within: []string{"Q60", "Q30", "Q1384"}},
		},
	}
	for i := range d.Spots {
		d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(i), IMDBID: fmt.Sprintf("tt%d", i), Spots: []int32{int32(i)}})
	}
	d.Films = append(d.Films, atlasFilm{Title: "More", IMDBID: "tt99", Spots: []int32{0, 7}})
	d.index()
	return d
}

// TestAddresses checks each place gets its own address, named by its state
// or country, and that two places never share one.
func TestAddresses(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	a.swap(addressWorld())
	tests := []struct {
		Slug      string
		WantItem  string
		WantName  string
		WantFilms int
	}{
		{Slug: "austin-texas", WantItem: "Q16559", WantName: "Austin, Texas", WantFilms: 2},                        // Test 0: A city by its state.
		{Slug: "austin-minnesota", WantItem: "Q2166303", WantName: "Austin, Minnesota", WantFilms: 1},              // Test 1: Its namesake.
		{Slug: "georgia", WantItem: "Q230", WantName: "Georgia", WantFilms: 1},                                     // Test 2: The country keeps the plain name.
		{Slug: "georgia-united-states", WantItem: "Q1428", WantName: "Georgia, United States", WantFilms: 1},       // Test 3: The state gives way.
		{Slug: "springfield-illinois", WantItem: "Q900", WantName: "Springfield, Illinois", WantFilms: 1},          // Test 4: The lower item wins.
		{Slug: "springfield-illinois-q28515", WantItem: "Q28515", WantName: "Springfield, Illinois", WantFilms: 1}, // Test 5: The other.
		{Slug: "mexico-city", WantItem: "Q1489", WantName: "Mexico City", WantFilms: 1},                            // Test 6: The country is in the name.
		{Slug: "paris-france", WantItem: "Q90", WantName: "Paris, France", WantFilms: 2},                           // Test 7: A city by its country.
		{Slug: "colorado-river", WantItem: "Q1265", WantName: "Colorado River", WantFilms: 1},                      // Test 8: Two states name neither.
		{Slug: "new-york-city-new-york", WantItem: "Q60", WantName: "New York City, New York", WantFilms: 1},       // Test 9: A state still places a city.
		{Slug: "dallas"}, // Test 10: No such address.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, found, ready := a.AddressBySlug(test.Slug)
			want := Address{Item: test.WantItem, Name: test.WantName, Films: test.WantFilms}
			if test.WantItem != "" {
				want.Slug = test.Slug
			}
			if !ready || found != (test.WantItem != "") {
				t.Errorf("found = %v, ready = %v", found, ready)
			}
			if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(Address{}, "Label", "Region")); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
	if _, _, ready := NewAtlas(New()).AddressBySlug("austin-texas"); ready {
		t.Error("an atlas with no copy says it knows its addresses")
	}
}

// TestAlsoNamed checks a place names the others that share its name.
func TestAlsoNamed(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	a.swap(addressWorld())
	tests := []struct {
		Item       string
		WantResult []string
	}{
		{Item: "Q16559", WantResult: []string{"austin-minnesota"}}, // Test 0: The other Austin.
		{Item: "Q1428", WantResult: []string{"georgia"}},           // Test 1: A state and a country.
		{Item: "Q90"}, // Test 2: Alone.
		{Item: "Q1"},  // Test 3: Unknown.
	}
	for testNum, test := range tests {
		var got []string
		for _, addr := range a.AlsoNamed(test.Item) {
			got = append(got, addr.Slug)
		}
		if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d: mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestAddressesAtLeast checks the floor on titles.
func TestAddressesAtLeast(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	a.swap(addressWorld())
	for least, want := range map[int]int{0: 10, 1: 10, 2: 2, 3: 0} {
		if got := len(a.Addresses(least)); got != want {
			t.Errorf("Addresses(%d) = %d places, want %d", least, got, want)
		}
	}
}

// TestAddressFor checks a searched name leads to the address of the place it
// means, and that a place's own page takes in what its name does.
func TestAddressFor(t *testing.T) {
	t.Parallel()
	a, data, _ := newPlaceWorld(t, WithIncludes(map[string][]string{"Lagos": {"Q1"}}))
	data.Spots = []atlasSpot{
		{Label: "Lagos", Within: []string{"Q8673", "Q1033"}}, {Label: "Lagos", Within: []string{"Q193008", "Q45"}},
		{Label: "Crowded", Within: []string{"Q9000001", "Q45"}},
	}
	data.Films = []atlasFilm{{Title: "A", IMDBID: "tt1", Spots: []int32{0, 1}}, {Title: "B", IMDBID: "tt2", Spots: []int32{0, 2}}}
	data.index()
	a.swap(data)
	tests := []struct {
		Name     string
		WantSlug string
	}{
		{Name: "Lagos", WantSlug: "lagos-nigeria"},            // Test 0: The better known one.
		{Name: "Lagos, Portugal", WantSlug: "lagos-portugal"}, // Test 1: By its country.
		{Name: "Q193008", WantSlug: "lagos-portugal"},         // Test 2: By item.
		{Name: "Nowhere"}, // Test 3: Nothing.
		{Name: " "},       // Test 4: Blank.
		{Name: "Crowded", WantSlug: "crowded-portugal"},           // Test 5: The search's few candidates leave out the filmed one.
		{Name: "Crowded, Portugal", WantSlug: "crowded-portugal"}, // Test 6: The site's own name for it.
	}
	for testNum, test := range tests {
		got, ok, err := a.AddressFor(t.Context(), test.Name)
		if err != nil || got.Slug != test.WantSlug || ok != (test.WantSlug != "") {
			t.Errorf("test %d: AddressFor(%q) = %q, %v, %v, want %q", testNum, test.Name, got.Slug, ok, err, test.WantSlug)
		}
	}
	for item, want := range map[string][]string{"Q8673": {"Q8673", "Q1"}, "Q193008": {"Q193008"}} {
		choice, err := a.choosePlace(t.Context(), data, item)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(want, choice.items); diff != "" {
			t.Errorf("%s items mismatch (-want +got):\n%s", item, diff)
		}
	}
}

// TestCurrentAddresses checks states that no longer exist are left out, and
// that the count of titles still sets the floor.
func TestCurrentAddresses(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	if got := a.CurrentAddresses(1); len(got) != 0 {
		t.Errorf("addresses before a copy loads = %v, want none", got)
	}
	data := &atlasData{
		Spots: []atlasSpot{{Label: "Soviet Union", Within: []string{"Q15180"}}, {Label: "Paris", Within: []string{"Q90"}}},
		Films: []atlasFilm{{Title: "A", IMDBID: "tt1", Spots: []int32{0, 1}}},
	}
	data.index()
	a.swap(data)
	if all := a.Addresses(1); len(all) != 2 {
		t.Fatalf("Addresses(1) = %v, want both places", all)
	}
	got := a.CurrentAddresses(1)
	if len(got) != 1 || got[0].Item != "Q90" {
		t.Errorf("CurrentAddresses(1) = %v, want only Paris", got)
	}
}

// TestFamousTitles checks titles come most famous first, once each, up to the
// number asked for.
func TestFamousTitles(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	if got := a.FamousTitles(5); len(got) != 0 {
		t.Errorf("titles before a copy loads = %v, want none", got)
	}
	data := &atlasData{Films: []atlasFilm{{IMDBID: "tt3"}, {IMDBID: "tt1"}, {IMDBID: "tt3"}, {}, {IMDBID: "tt2"}}}
	data.index()
	a.swap(data)
	for n, want := range map[int][]string{0: {}, 2: {"tt3", "tt1"}, 9: {"tt3", "tt1", "tt2"}} {
		if diff := cmp.Diff(want, a.FamousTitles(n)); diff != "" {
			t.Errorf("FamousTitles(%d) mismatch (-want +got):\n%s", n, diff)
		}
	}
}

// TestLinkedTitles checks a title is listed when it is on the first page of a
// place with enough titles, most famous first and once.
func TestLinkedTitles(t *testing.T) {
	t.Parallel()
	a := NewAtlas(New())
	if got := a.LinkedTitles(1, 9); len(got) != 0 {
		t.Errorf("titles before a copy loads = %v, want none", got)
	}
	data := &atlasData{
		Spots: []atlasSpot{
			{Label: "Paris", Within: []string{"Q90"}, Kind: "city"},
			{Label: "Lyon", Within: []string{"Q456"}, Kind: "city"},
		},
		Films: []atlasFilm{
			{IMDBID: "tt4", Spots: []int32{1}}, {IMDBID: "tt3", Spots: []int32{0}},
			{IMDBID: "tt1", Spots: []int32{0}}, {IMDBID: "tt2", Spots: []int32{0}},
		},
	}
	data.index()
	a.swap(data)
	tests := []struct {
		AtLeast    int
		PerPage    int
		WantResult []string
	}{{ // Test 0: Every place, every title.
		AtLeast: 1, PerPage: 9, WantResult: []string{"tt4", "tt3", "tt1", "tt2"},
	}, { // Test 1: Lyon has too few titles.
		AtLeast: 2, PerPage: 9, WantResult: []string{"tt3", "tt1", "tt2"},
	}, { // Test 2: Only what fits on the first page.
		AtLeast: 2, PerPage: 2, WantResult: []string{"tt3", "tt1"},
	}}
	for testNum, test := range tests {
		if diff := cmp.Diff(test.WantResult, a.LinkedTitles(test.AtLeast, test.PerPage)); diff != "" {
			t.Errorf("test %d: LinkedTitles mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestPlainAddresses checks who owns the plain address of a shared name: the
// place with the most titles, but never a single thing ahead of a city.
func TestPlainAddresses(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Berlin", Within: []string{"Q821224"}, Kind: "ship"},
		{Label: "Berlin", Within: []string{"Q64", "Q183"}, Kind: "city"},
		{Label: "Georgia", Within: []string{"Q230"}, Kind: "country"},
		{Label: "Georgia", Within: []string{"Q1428", "Q30"}, Kind: "region"},
		{Label: "Ireland", Within: []string{"Q27"}, Kind: "country"},
		{Label: "Ireland", Within: []string{"Q22890"}, Kind: "island"},
		{Label: "Berlin Tegel Airport", Within: []string{"Q1097", "Q183"}, Kind: "airport"},
		{Label: "Rhodes", Within: []string{"Q9000001"}},
		{Label: "Rhodes", Within: []string{"Q43048", "Q41"}, Kind: "city"},
	}}
	// The ship has more titles than the city, and the state ten times the country's.
	shot := [][]int32{{0, 2, 4, 7, 8}, {0, 3, 4, 8}, {1, 3, 5}, {6}}
	for range 8 {
		shot = append(shot, []int32{3})
	}
	for i, spots := range shot {
		d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(i), IMDBID: fmt.Sprintf("tt%d", i), Spots: spots})
	}
	d.index()
	a := NewAtlas(New())
	a.swap(d)
	tests := []struct {
		Slug     string
		WantSlug string
		WantName string
	}{
		{Slug: "berlin", WantSlug: "berlin-germany", WantName: "Berlin, Germany"},                                           // Test 0: The city, with fewer titles.
		{Slug: "berlin-ship", WantSlug: "berlin-ship", WantName: "Berlin (ship)"},                                           // Test 1: The ship says what it is.
		{Slug: "georgia", WantSlug: "georgia-united-states", WantName: "Georgia, United States"},                            // Test 2: Ten times the country's titles.
		{Slug: "georgia-country", WantSlug: "georgia-country", WantName: "Georgia"},                                         // Test 3: The country gives way.
		{Slug: "ireland", WantSlug: "ireland", WantName: "Ireland"},                                                         // Test 4: The owner's own address.
		{Slug: "ireland-island", WantSlug: "ireland-island", WantName: "Ireland (island)"},                                  // Test 5: The other.
		{Slug: "ireland-q22890", WantSlug: "ireland-island", WantName: "Ireland (island)"},                                  // Test 6: Its old address.
		{Slug: "rhodes", WantSlug: "rhodes-greece", WantName: "Rhodes, Greece"},                                             // Test 7: The most titles.
		{Slug: "rhodes-q9000001", WantSlug: "rhodes-q9000001", WantName: "Rhodes"},                                          // Test 8: Nothing says what it is.
		{Slug: "berlin-tegel-airport", WantSlug: "berlin-tegel-airport-germany", WantName: "Berlin Tegel Airport, Germany"}, // Test 9: A name of one place.
		{Slug: "berlin-q999"}, // Test 10: No such item.
	}
	for testNum, test := range tests {
		got, found, _ := a.AddressBySlug(test.Slug)
		if found != (test.WantSlug != "") || got.Slug != test.WantSlug || got.Name != test.WantName {
			t.Errorf("test %d: %s leads to %q, %q, want %q, %q", testNum, test.Slug, got.Slug, got.Name, test.WantSlug, test.WantName)
		}
	}
	var also []string
	for _, addr := range a.AlsoNamed("Q64") {
		also = append(also, addr.Slug)
	}
	if diff := cmp.Diff([]string{"berlin-ship"}, also); diff != "" {
		t.Errorf("also named mismatch (-want +got):\n%s", diff)
	}
	if got := d.hubsFor("Q821224"); len(got) != 0 {
		t.Errorf("the ship takes in %v, want none of the city's airports", got)
	}
	if got := d.hubsFor("Q64"); len(got) != 1 {
		t.Errorf("the city takes in %v, want its airport", got)
	}
}

// TestNameOwner checks which place of a shared name owns the plain name, with
// the title counts the places had on the site.
func TestNameOwner(t *testing.T) {
	t.Parallel()
	place := func(item, kind string, films int, within ...string) addressEntry {
		return addressEntry{Address: Address{Item: item, Kind: kind, Films: films}, plain: "name", within: within}
	}
	tests := []struct {
		Name       string
		Was        string
		Places     []addressEntry
		WantResult string
	}{
		{Name: "Georgia", WantResult: "Q1428",
			Places: []addressEntry{place("Q230", "country", 54), place("Q1428", "region", 818, "Q30")}},
		{Name: "San Marino", WantResult: "Q238",
			Places: []addressEntry{place("Q238", "country", 3), place("Q982525", "city", 6, "Q30")}},
		{Name: "Luxembourg", WantResult: "Q32",
			Places: []addressEntry{place("Q32", "country", 50), place("Q1842", "city", 40, "Q32")}},
		{Name: "Berlin", WantResult: "Q64",
			Places: []addressEntry{place("Q821224", "ship", 900), place("Q64", "city", 454, "Q183")}},
		{Name: "Rio de Janeiro", WantResult: "Q8678",
			Places: []addressEntry{place("Q41428", "region", 197, "Q155"), place("Q8678", "city", 176, "Q41428", "Q155")}},
		{Name: "São Paulo", WantResult: "Q174",
			Places: []addressEntry{place("Q175", "region", 148, "Q155"), place("Q174", "city", 93, "Q175", "Q155")}},
		{Name: "Tallinn", WantResult: "Q1770",
			Places: []addressEntry{place("Q4450503", "region", 31, "Q191"), place("Q1770", "city", 18, "Q4450503", "Q191")}},
		{Name: "half", WantResult: "Q2",
			Places: []addressEntry{place("Q1", "", 6), place("Q2", "town", 3, "Q1")}},
		{Name: "Leeds", WantResult: "Q774015",
			Places: []addressEntry{place("Q774015", "", 30, "Q145"), place("Q39121", "city", 5, "Q774015", "Q145")}},
		{Name: "Tokyo, a city whose wards are recorded as one too", WantResult: "Q1490",
			Places: []addressEntry{place("Q1490", "city", 202, "Q17"), place("Q7473516", "city", 166, "Q1490", "Q17")}},
		{Name: "Córdoba, neither inside the other", WantResult: "Q44210",
			Places: []addressEntry{place("Q5818", "city", 4, "Q29"), place("Q44210", "city", 10, "Q414")}},
		{Name: "Wiltshire, a district inside a county", WantResult: "Q23183",
			Places: []addressEntry{place("Q23183", "county", 20, "Q21"), place("Q21694746", "council area", 12, "Q23183", "Q21")}},
		{Name: "Rye, a tie", Was: "Q1379757", WantResult: "Q1379757",
			Places: []addressEntry{place("Q1020800", "town", 1, "Q21"), place("Q1379757", "city", 1, "Q30")}},
		{Name: "Newport, one more", Was: "Q101254", WantResult: "Q101254",
			Places: []addressEntry{place("Q54264", "city", 3, "Q30"), place("Q101254", "city", 2, "Q25")}},
		{Name: "four more", Was: "Q2", WantResult: "Q2",
			Places: []addressEntry{place("Q1", "city", 6), place("Q2", "city", 2)}},
		{Name: "five more", Was: "Q2", WantResult: "Q1",
			Places: []addressEntry{place("Q1", "city", 7), place("Q2", "city", 2)}},
		{Name: "a city keeps the name at 40 percent", Was: "Q2", WantResult: "Q2",
			Places: []addressEntry{place("Q1", "state", 100), place("Q2", "city", 40, "Q1")}},
		{Name: "and loses it below", Was: "Q2", WantResult: "Q1",
			Places: []addressEntry{place("Q1", "state", 100), place("Q2", "city", 39, "Q1")}},
		{Name: "it cannot take the name at 40", Was: "Q1", WantResult: "Q1",
			Places: []addressEntry{place("Q1", "state", 100), place("Q2", "city", 40, "Q1")}},
		{Name: "a city holds the name with its state's titles", Was: "Q2", WantResult: "Q2",
			Places: []addressEntry{place("Q3", "city", 12), place("Q1", "state", 10), place("Q2", "city", 5, "Q1")}},
		{Name: "a ship that had the name", Was: "Q2", WantResult: "Q1",
			Places: []addressEntry{place("Q2", "ship", 3), place("Q1", "town", 1)}},
		{Name: "an owner that is gone", Was: "Q9", WantResult: "Q1",
			Places: []addressEntry{place("Q1", "city", 2), place("Q2", "city", 1)}},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			slices.SortFunc(test.Places, compareOwners)
			markOwners(test.Places, map[string]string{"name": test.Was})
			if got := test.Places[0].Item; got != test.WantResult {
				t.Errorf("owner = %s, want %s", got, test.WantResult)
			}
		})
	}
}

// TestHeadings checks two places that would be headed the same: the wider or
// lesser one says what it is, in its heading, its address, and the links to it.
func TestHeadings(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Leeds", Within: []string{"Q774015", "Q21", "Q145"}, Kind: "borough"},
		{Label: "Leeds", Within: []string{"Q39121", "Q774015", "Q21", "Q145"}, Kind: "city"},
		{Label: "Vienne", Within: []string{"Q12804", "Q142"}, Kind: "department"},
		{Label: "Vienne", Within: []string{"Q26849", "Q142"}, Kind: "municipality"},
		{Label: "Tokyo", Within: []string{"Q1490", "Q17"}, Kind: "city"},
		{Label: "Tokyo", Within: []string{"Q7473516", "Q1490", "Q17"}, Kind: "city"},
		{Label: "Georgia", Within: []string{"Q230"}, Kind: "country"},
		{Label: "Georgia", Within: []string{"Q1428", "Q30"}, Kind: "state"},
	}}
	// Leeds has three titles and its city one, and the state has ten.
	shot := [][]int32{{0, 2, 4, 6, 7}, {0, 2, 4, 7}, {1, 3, 5}}
	for range 8 {
		shot = append(shot, []int32{7})
	}
	for i, spots := range shot {
		d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(i), IMDBID: fmt.Sprintf("tt%d", i), Spots: spots})
	}
	d.index()
	a := NewAtlas(New())
	a.swap(d)
	tests := []struct {
		Slug     string
		WantSlug string
		WantName string
		WantAlso string
	}{
		{Slug: "leeds", WantSlug: "leeds-borough-england", WantName: "Leeds (borough), England", WantAlso: "Leeds, the city"},                                 // Test 0: The wider one.
		{Slug: "leeds-england", WantSlug: "leeds-england", WantName: "Leeds, England", WantAlso: "Leeds, the borough"},                                        // Test 1: The city stays plain.
		{Slug: "leeds-england-q774015", WantSlug: "leeds-borough-england", WantName: "Leeds (borough), England", WantAlso: "Leeds, the city"},                 // Test 2: An old address.
		{Slug: "vienne", WantSlug: "vienne-france", WantName: "Vienne, France", WantAlso: "Vienne, the municipality"},                                         // Test 3: Neither holds the other.
		{Slug: "vienne-france-q26849", WantSlug: "vienne-municipality-france", WantName: "Vienne (municipality), France", WantAlso: "Vienne, the department"}, // Test 4: The lesser one.
		{Slug: "tokyo", WantSlug: "tokyo-japan", WantName: "Tokyo, Japan", WantAlso: "Tokyo (the 23 wards), Japan"},                                           // Test 5: No word for a kind tells them apart.
		{Slug: "tokyo-japan-q7473516", WantSlug: "tokyo-the-23-wards-japan", WantName: "Tokyo (the 23 wards), Japan", WantAlso: "Tokyo, Japan"},               // Test 6: The hand list does.
		{Slug: "georgia", WantSlug: "georgia-united-states", WantName: "Georgia, United States", WantAlso: "Georgia, the country"},                            // Test 7: A country is called one.
	}
	for testNum, test := range tests {
		got, _, _ := a.AddressBySlug(test.Slug)
		if got.Slug != test.WantSlug || got.Name != test.WantName {
			t.Errorf("test %d: %s leads to %q, %q, want %q, %q", testNum, test.Slug, got.Slug, got.Name, test.WantSlug, test.WantName)
		}
		also := a.AlsoNamed(got.Item)
		if len(also) != 1 || also[0].AlsoName(got) != test.WantAlso {
			t.Errorf("test %d: %s also names %v, want %q", testNum, test.Slug, also, test.WantAlso)
		}
	}
	for old, want := range map[string]string{
		"leeds-district-england": "leeds-england", "tokyo-region": "tokyo-japan", "vienne-historical-region-france": "vienne-france",
		"leeds-boroughs-england": "", "oslo-city": "",
	} {
		if got, found, _ := a.AddressBySlug(old); got.Slug != want || found != (want != "") {
			t.Errorf("the old address %s leads to %q, want %q", old, got.Slug, want)
		}
	}
	if got, ok, err := a.AddressFor(t.Context(), "Leeds (borough), England"); err != nil || !ok || got.Item != "Q774015" {
		t.Errorf("the borough's own name leads to %q, %v, %v", got.Item, ok, err)
	}
}

// TestOwnersKept checks a refresh starts from the owners of the copy before
// it, and a restart from the saved ones.
func TestOwnersKept(t *testing.T) {
	t.Parallel()
	copyOf := func(first, second int) *atlasData {
		d := &atlasData{Spots: []atlasSpot{
			{Label: "Dover", Within: []string{"Q1"}, Kind: "town"}, {Label: "Dover", Within: []string{"Q2"}, Kind: "town"},
		}}
		for i := range first + second {
			spot := int32(0)
			if i >= first {
				spot = 1
			}
			d.Films = append(d.Films, atlasFilm{Title: "x", IMDBID: fmt.Sprintf("tt%d", i), Spots: []int32{spot}})
		}
		return d
	}
	last := copyOf(3, 0)
	last.index()
	if len(last.Owners) != 0 {
		t.Errorf("owners = %v, want none for a name of one place", last.Owners)
	}
	next := copyOf(3, 7)
	next.Owners = last.addresses.owners(false)
	next.index()
	if diff := cmp.Diff(map[string]string{"dover": "Q1"}, next.Owners); diff != "" {
		t.Errorf("owners mismatch (-want +got):\n%s", diff)
	}
	path := filepath.Join(t.TempDir(), "atlas.json.gz")
	if err := NewAtlas(New(), WithAtlasFile(path)).save(next); err != nil {
		t.Fatal(err)
	}
	a := NewAtlas(New(), WithAtlasFile(path))
	if err := a.Load(); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := a.AddressBySlug("dover"); got.Item != "Q1" {
		t.Errorf("dover leads to %s after a restart, want Q1", got.Item)
	}
}

// TestHeadingPlaces checks places apart from one another say where they are,
// that single things all do, and that a kind still serves where no place does.
func TestHeadingPlaces(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Vienne", Within: []string{"Q12804", "Q142"}, Kind: "department"},
		{Label: "Vienne", Within: []string{"Q26849", "Q142", "Q18338206", "Q12745"}, Kind: "municipality"},
		{Label: "Isère", Within: []string{"Q12745", "Q142", "Q18338206"}, Kind: "department"},
		{Label: "Auvergne-Rhône-Alpes", Within: []string{"Q18338206", "Q142"}, Kind: "region"},
		{Label: "rue de la Paix", Within: []string{"Q3141845", "Q142", "Q90"}, Kind: "street"},
		{Label: "rue de la Paix", Within: []string{"Q23296993", "Q142", "Q647"}, Kind: "street"},
		{Label: "Paris", Within: []string{"Q90", "Q142"}, Kind: "city"},
		{Label: "Rennes", Within: []string{"Q647", "Q142"}, Kind: "municipality"},
		{Label: "Pont Neuf", Within: []string{"Q335277", "Q142", "Q90"}, Kind: "bridge"},
		{Label: "Pont Neuf", Within: []string{"Q1458421", "Q142", "Q90"}, Kind: "station"},
		{Label: "Elstree Studios", Within: []string{"Q22001022", "Q21", "Q1"}, Kind: "studio"},
		{Label: "Elstree Studios", Within: []string{"Q3501089", "Q21"}, Kind: "studio"},
		{Label: "Borehamwood", Within: []string{"Q1", "Q21"}, Kind: "town"},
		{Label: "Wernigerode", Within: []string{"Q15982", "Q183"}, Kind: "city"},
		{Label: "Wernigerode", Within: []string{"Q32753806", "Q183", "Q15982"}, Bare: true},
		{Label: "Valencia", Within: []string{"Q1319893", "Q30", "Q99"}, Kind: "town"},
		{Label: "Bonn", Within: []string{"Q110954979", "Q39"}, Kind: "town", Bare: true},
	}}
	for i := range d.Spots {
		d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(i), IMDBID: fmt.Sprintf("tt%d", i), Spots: []int32{int32(i)}})
	}
	d.Films = append(d.Films, atlasFilm{Title: "More", IMDBID: "tt99", Spots: []int32{0, 4, 8, 10}})
	d.index()
	a := NewAtlas(New())
	a.swap(d)
	tests := []struct {
		Slug     string
		WantSlug string
		WantName string
	}{
		{Slug: "vienne", WantSlug: "vienne-france", WantName: "Vienne, France"},                                                          // Test 0: The owner stays plain.
		{Slug: "vienne-france-q26849", WantSlug: "vienne-isere-france", WantName: "Vienne (Isère), France"},                              // Test 1: The smallest area.
		{Slug: "rue-de-la-paix", WantSlug: "rue-de-la-paix-paris-france", WantName: "rue de la Paix (Paris), France"},                    // Test 2: A street, owner or not.
		{Slug: "rue-de-la-paix-france-q23296993", WantSlug: "rue-de-la-paix-rennes-france", WantName: "rue de la Paix (Rennes), France"}, // Test 3: The other.
		{Slug: "pont-neuf", WantSlug: "pont-neuf-france", WantName: "Pont Neuf, France"},                                                 // Test 4: Both in one town.
		{Slug: "pont-neuf-station-france", WantSlug: "pont-neuf-station-france", WantName: "Pont Neuf (station), France"},                // Test 5: So the kind.
		{Slug: "elstree-studios", WantSlug: "elstree-studios-england", WantName: "Elstree Studios, England"},                             // Test 6: Plain by hand.
		{Slug: "elstree-studios-england-q3501089", WantSlug: "elstree-studios-all-eight-studios-england",
			WantName: "Elstree Studios (all eight studios), England"}, // Test 7: Words by hand.
		{Slug: "wernigerode-germany-q32753806", WantSlug: "wernigerode-germany", WantName: "Wernigerode, Germany"}, // Test 8: No page of its own.
		{Slug: "valencia-california-q7018101", WantSlug: "valencia-california", WantName: "Valencia, California"},  // Test 9: A spot moved.
		{Slug: "bonn", WantSlug: "bonn-switzerland", WantName: "Bonn, Switzerland"},                                // Test 10: Not described, but the only one.
		{Slug: "vienne-rennes-france", WantSlug: "vienne-france", WantName: "Vienne, France"},                      // Test 11: The words changed since.
		{Slug: "vienne-nowhere-france"}, // Test 12: Never an address.
		{Slug: "rue-de-la-paix-france", WantSlug: "rue-de-la-paix-paris-france", WantName: "rue de la Paix (Paris), France"}, // Test 13: From before the towns.
	}
	for testNum, test := range tests {
		got, found, _ := a.AddressBySlug(test.Slug)
		if got.Slug != test.WantSlug || got.Name != test.WantName || found != (test.WantSlug != "") {
			t.Errorf("test %d: %s leads to %q, %q, want %q, %q", testNum, test.Slug, got.Slug, got.Name, test.WantSlug, test.WantName)
		}
	}
	if got := a.AlsoNamed("Q15982"); len(got) != 0 {
		t.Errorf("Wernigerode also names %v, want nothing", got)
	}
	if diff := cmp.Diff([]string{"Q32753806"}, d.insideNamesake()); diff != "" {
		t.Errorf("inside a namesake mismatch (-want +got):\n%s", diff)
	}
}

// TestSpelledPlain checks an unaccented name goes to the place spelled so,
// however few its titles and whoever had it, and an accented one to its own.
func TestSpelledPlain(t *testing.T) {
	t.Parallel()
	place := func(item, label, kind string, films int) addressEntry {
		return addressEntry{Address: Address{Item: item, Label: label, Kind: kind, Films: films}, plain: "name"}
	}
	tests := []struct {
		Name       string
		Places     []addressEntry
		WantResult string
	}{
		{Name: "accent", Places: []addressEntry{place("Q1", "Mâcon", "town", 90), place("Q2", "Macon", "city", 3)}, WantResult: "Q2"},
		{Name: "ship", Places: []addressEntry{place("Q1", "Málaga", "city", 9), place("Q2", "Malaga", "ship", 1)}, WantResult: "Q1"},
		{Name: "all accented", Places: []addressEntry{place("Q1", "Córdoba", "city", 4), place("Q2", "Córdoba", "city", 10)}, WantResult: "Q2"},
	}
	for _, test := range tests {
		slices.SortFunc(test.Places, compareOwners)
		markOwners(test.Places, map[string]string{"name": "Q1"})
		if got := test.Places[0].Item; got != test.WantResult {
			t.Errorf("%s: owner = %s, want %s", test.Name, got, test.WantResult)
		}
	}
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Macon", Within: []string{"Q1", "Q30"}, Kind: "city"}, {Label: "Mâcon", Within: []string{"Q2", "Q142"}, Kind: "town"},
	}, Films: []atlasFilm{{Title: "A", IMDBID: "tt1", Spots: []int32{0, 1}}}}
	d.index()
	for name, want := range map[string]string{"Macon": "Q1", "macon": "Q1", "Mâcon": "Q2", "mâcon": "Q2", "Máçon": "Q1", "Lyon": ""} {
		if got := d.addresses.owner(name); got != want {
			t.Errorf("%s means %q, want %q", name, got, want)
		}
	}
}

// TestMarkBare checks only a spot inside its namesake that has no description
// is marked, and that a failed lookup keeps the last marks.
func TestMarkBare(t *testing.T) {
	t.Parallel()
	world := func() *atlasData {
		return &atlasData{Spots: []atlasSpot{
			{Label: "Leeds", Within: []string{"Q1"}}, {Label: "Leeds", Within: []string{"Q2", "Q1"}},
			{Label: "Leeds", Within: []string{"Q3", "Q1"}}, {Label: "Dover", Within: []string{"Q4"}},
		}}
	}
	marks := func(d *atlasData) []string {
		var out []string
		for _, s := range d.Spots {
			if s.Bare {
				out = append(out, s.Within[0])
			}
		}
		return out
	}
	status, asked := http.StatusOK, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.FormValue("query")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"results":{"bindings":[{"item":{"value":"http://www.wikidata.org/entity/Q3"}}]}}`))
	}))
	defer srv.Close()
	a := NewAtlas(New(WithEndpoint(srv.URL)))
	first := world()
	if err := a.markBare(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"Q3"}, marks(first)); diff != "" {
		t.Errorf("marks mismatch (-want +got):\n%s", diff)
	}
	if !strings.Contains(asked, "wd:Q2 wd:Q3 }") {
		t.Errorf("asked %q, want the two places inside another", asked)
	}
	a.swap(first)
	status = http.StatusInternalServerError
	second := world()
	if err := a.markBare(t.Context(), second); err == nil {
		t.Error("a failed lookup gives no error")
	}
	if diff := cmp.Diff([]string{"Q3"}, marks(second)); diff != "" {
		t.Errorf("marks after a failure mismatch (-want +got):\n%s", diff)
	}
}

// TestMovedSpot checks a title recorded at a spot by mistake counts at the
// place it was shot at, and that nothing else moves.
func TestMovedSpot(t *testing.T) {
	t.Parallel()
	p := newAtlasPulls()
	feed(t, p, "films",
		map[string]string{"film": "Q1", "imdb": "tt11252248", "links": "5", "spot": "Q7018101"},
		map[string]string{"film": "Q2", "imdb": "tt0379786", "links": "9", "spot": "Q1319893"},
	)
	feed(t, p, "film labels",
		map[string]string{"film": "Q1", "filmLabel": "Dog"}, map[string]string{"film": "Q2", "filmLabel": "Serenity"})
	feed(t, p, "spot labels",
		map[string]string{"spot": "Q7018101", "spotLabel": "Valencia"}, map[string]string{"spot": "Q1319893", "spotLabel": "Valencia"})
	data := assembleAtlas(time.Unix(0, 0), p, nil, nil, nil)
	data.index()
	if got := data.filmsAt([]string{"Q1319893"}); len(got) != 2 || len(data.Spots) != 1 {
		t.Errorf("Valencia lists %+v in %d spots, want both titles in one", got, len(data.Spots))
	}
}

// TestAddressLetters checks accented names keep every letter in their
// addresses, their first addresses still lead there, and a name with no plain
// letter lives at its item id.
func TestAddressLetters(t *testing.T) {
	t.Parallel()
	d := &atlasData{Spots: []atlasSpot{
		{Label: "Gdańsk", Within: []string{"Q1792", "Q36"}, Kind: "city"},
		{Label: "Poznań", Within: []string{"Q268", "Q36"}, Kind: "city"},
		{Label: "Plzeň", Within: []string{"Q43453", "Q213"}, Kind: "city"},
		{Label: "Český Krumlov", Within: []string{"Q189884", "Q213"}, Kind: "town"},
		{Label: "Đà Nẵng", Within: []string{"Q25282", "Q881"}, Kind: "city"},
		{Label: "Diyarbakır", Within: []string{"Q83387", "Q43"}, Kind: "city"},
		{Label: "ברודקאסט", Within: []string{"Q6722280", "Q801"}},
		{Label: "Tel", Within: []string{"Q5", "Q213"}, Kind: "town"},
		{Label: "Telč", Within: []string{"Q6", "Q213"}, Kind: "town"},
	}}
	for i := range d.Spots {
		d.Films = append(d.Films, atlasFilm{Title: fmt.Sprint(i), IMDBID: fmt.Sprintf("tt%d", i), Spots: []int32{int32(i)}})
	}
	d.index()
	a := NewAtlas(New())
	a.swap(d)
	for slug, want := range map[string]string{
		"gdansk-poland": "gdansk-poland", "gda-sk-poland": "gdansk-poland", "gdansk": "gdansk-poland", "gda-sk": "gdansk-poland",
		"pozna-poland": "poznan-poland", "plze-czech-republic": "plzen-czech-republic",
		"esky-krumlov-czech-republic": "cesky-krumlov-czech-republic", "da-nang": "da-nang-vietnam",
		"diyarbak-r-turkey": "diyarbakir-turkey", "q6722280": "q6722280", "israel-q6722280": "q6722280",
		"tel-czech-republic": "tel-czech-republic", "telc-czech-republic": "telc-czech-republic",
	} {
		if got, ok, _ := a.AddressBySlug(slug); !ok || got.Slug != want {
			t.Errorf("%s leads to %q, want %q", slug, got.Slug, want)
		}
	}
}

// TestRefusalNamesWait checks a source that turns a photo lookup away has its
// wait passed on.
func TestRefusalNamesWait(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "90")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	client := New(WithCommonsEndpoint(srv.URL))
	_, err := client.commonsPicture(t.Context(), "a.jpg")
	var refused *RefusedError
	if !errors.As(err, &refused) || !errors.Is(err, ErrRequest) || refused.Wait != 90*time.Second {
		t.Errorf("error = %v, want a refusal of 90 seconds", err)
	}
}

// TestAddressTooLong checks an address longer than any place's is no place, at
// once, however many words it has.
func TestAddressTooLong(t *testing.T) {
	t.Parallel()
	began := time.Now()
	if at, ok := (addressBook{}).at(strings.Repeat("a-", 20_000) + "a"); ok {
		t.Errorf("at = %+v, want none", at)
	}
	if took := time.Since(began); took > time.Second {
		t.Errorf("the answer took %v", took)
	}
}

// TestSpotWithinIreland checks the island of Ireland does not put the Republic
// in the United Kingdom, and that Northern Ireland stays there.
func TestSpotWithinIreland(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Spot       string
		Places     []string
		WantResult []string
	}{{ // Test 0: The island itself, recorded in both countries.
		Spot: "Q22890", Places: []string{"Q27", "Q145"}, WantResult: []string{"Q22890", "Q27"},
	}, { // Test 1: Donegal, in the Republic, through the island.
		Spot: "Q179424", Places: []string{"Q22890", "Q145", "Q27"}, WantResult: []string{"Q179424", "Q22890", "Q27"},
	}, { // Test 2: Belfast stays in the United Kingdom.
		Spot: "Q10686", Places: []string{"Q26", "Q145", "Q22890", "Q27"},
		WantResult: []string{"Q10686", "Q26", "Q145", "Q22890", "Q27"},
	}, { // Test 3: So does Northern Ireland.
		Spot: "Q26", Places: []string{"Q145", "Q22890", "Q27"}, WantResult: []string{"Q26", "Q145", "Q22890", "Q27"},
	}, { // Test 4: A sea shared by both, with no island in between, is left alone.
		Spot: "Q14202", Places: []string{"Q27", "Q145"}, WantResult: []string{"Q14202", "Q27", "Q145"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, spotWithin(test.Spot, test.Places)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAssembleOddRows checks a title recorded under two IMDB ids is listed
// once, by the lower, and that a spot recorded as unknown is no place.
func TestAssembleOddRows(t *testing.T) {
	t.Parallel()
	p := newAtlasPulls()
	feed(t, p, "films",
		map[string]string{"film": "Q1", "imdb": "tt10000001", "links": "5", "spot": "Q90"},
		map[string]string{"film": "Q1", "imdb": "tt0026564", "links": "5", "spot": "Q90"},
		map[string]string{"film": "Q2", "imdb": "tt0000002", "links": "4",
			"spot": "http://www.wikidata.org/.well-known/genid/44ce16334a67e39a"},
	)
	feed(t, p, "film labels", map[string]string{"film": "Q1", "filmLabel": "Carnival in Flanders"},
		map[string]string{"film": "Q2", "filmLabel": "Nowhere Known"})
	feed(t, p, "spot labels", map[string]string{"spot": "Q90", "spotLabel": "Paris"})
	data := assembleAtlas(time.Unix(0, 0), p, nil, nil, nil)
	if len(data.Films) != 1 || data.Films[0].IMDBID != "tt0026564" || len(data.Spots) != 1 {
		t.Errorf("films %+v at spots %+v, want one title by its lower id, in Paris", data.Films, data.Spots)
	}
}
