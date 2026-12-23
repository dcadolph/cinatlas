package wikidata

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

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
		{Slug: "tokyo", WantSlug: "tokyo-japan", WantName: "Tokyo, Japan", WantAlso: "Tokyo, Japan"},                                                          // Test 5: No word tells them apart.
		{Slug: "tokyo-japan-q7473516", WantSlug: "tokyo-japan-q7473516", WantName: "Tokyo, Japan", WantAlso: "Tokyo, Japan"},                                  // Test 6: The item id does.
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
