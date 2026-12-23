package wikidata

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// Address is one filmed place's own page on the site.
type Address struct {
	// Item is the place's Wikidata item id, which finds its films.
	Item string
	// Name is the place's name as people write it, with the state or country
	// that places it, such as "Austin, Texas".
	Name string
	// Slug is the name as an address: "austin-texas".
	Slug string
	// Films counts the titles filmed within the place, without those whose
	// articles name other places instead.
	Films int
}

// Path returns the place's page on the site.
func (a Address) Path() string {
	return "/place/" + a.Slug
}

// addressBook finds places by address and addresses by place.
type addressBook struct {
	// all lists every address, most filmed first.
	all []Address
	// spots gives the position in atlasData.Spots of each address's place.
	spots []int32
	// bySlug and byItem index all.
	bySlug, byItem map[string]int32
	// byLabel indexes the places of one folded name, most filmed first.
	byLabel map[string][]int32
}

// newAddressBook gives an address to every spot with a name and films. Two
// places that would share one are told apart by item id: a country or state
// keeps the plain address ahead of a town, and after that the lower item id
// does, which no refresh can change.
func newAddressBook(d *atlasData) addressBook {
	type entry struct {
		Address
		// label is the folded name without its region.
		label string
		// rank orders claims to one address, lowest first.
		rank int
		// spot is the place's position in atlasData.Spots.
		spot int32
	}
	var entries []entry
	for si, spot := range d.Spots {
		if spot.Label == "" || len(spot.Within) == 0 {
			continue
		}
		item := spot.Within[0]
		name, rank := spotName(spot)
		slug := fold.Slug(name)
		films := len(d.places[item]) - d.uncounted[item]
		if slug == "" || films == 0 {
			continue
		}
		entries = append(entries, entry{
			Address: Address{Item: item, Name: name, Slug: slug, Films: films},
			label:   fold.Name(spot.Label), rank: rank, spot: int32(si),
		})
	}
	slices.SortFunc(entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(itemNumber(a.Item), itemNumber(b.Item)))
	})
	taken := make(map[string]bool, len(entries))
	for i := range entries {
		e := &entries[i]
		if taken[e.Slug] {
			e.Slug += "-" + strings.ToLower(e.Item)
		}
		taken[e.Slug] = true
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return cmp.Compare(b.Films, a.Films) })

	book := addressBook{
		all: make([]Address, len(entries)), spots: make([]int32, len(entries)),
		bySlug: make(map[string]int32, len(entries)), byItem: make(map[string]int32, len(entries)),
		byLabel: map[string][]int32{},
	}
	for i, e := range entries {
		at := int32(i)
		book.all[i] = e.Address
		book.spots[i] = e.spot
		book.bySlug[e.Slug] = at
		book.byItem[e.Item] = at
		book.byLabel[e.label] = append(book.byLabel[e.label], at)
	}
	return book
}

// spotName returns a spot's name with the state or country that places it,
// and its rank in a claim to an address: a country, then a state, then the
// rest. A name that already says the country, such as Mexico City, stands
// alone, and a state named like a country, Georgia, says whose it is.
func spotName(spot atlasSpot) (string, int) {
	if d, ok := divisions()[spot.Within[0]]; ok {
		if d.country == "" {
			return d.name, 0
		}
		if isCountry(d.name) {
			return d.name + ", " + divisions()[d.country].name, 1
		}
		return d.name, 1
	}
	region := regionOf(spot.Within[1:])
	label, folded := fold.Name(spot.Label), fold.Name(region)
	if region == "" || label == folded || strings.HasSuffix(label, " "+folded) ||
		strings.HasPrefix(label, folded+" ") && isCountry(region) {
		return spot.Label, 2
	}
	return spot.Label + ", " + region, 2
}

// isCountry reports whether name is a country's in the divisions table.
func isCountry(name string) bool {
	for _, d := range divisions() {
		if d.name == name && d.country == "" {
			return true
		}
	}
	return false
}

// itemNumber returns the number in a Wikidata item id, zero for anything
// else.
func itemNumber(item string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(item, "Q"))
	return n
}

// alsoNamed returns the addresses of the other places that share the name
// of the place at an address, most filmed first.
func (b addressBook) alsoNamed(item, label string) []Address {
	var out []Address
	for _, at := range b.byLabel[fold.Name(label)] {
		if b.all[at].Item != item {
			out = append(out, b.all[at])
		}
	}
	return out
}

// named returns the item ids of the places with a name, most filmed first and
// at most limit.
func (b addressBook) named(name string, limit int) []string {
	at := b.byLabel[fold.Name(name)]
	items := make([]string, 0, min(len(at), limit))
	for _, i := range at[:min(len(at), limit)] {
		items = append(items, b.all[i].Item)
	}
	return items
}

// bestKnown reports whether item is the most filmed place of its label.
func (b addressBook) bestKnown(item, label string) bool {
	at := b.byLabel[fold.Name(label)]
	return len(at) > 0 && b.all[at[0]].Item == item
}

// spotLabel returns the label of the spot that is item, or "".
func (d *atlasData) spotLabel(item string) string {
	for _, s := range d.Spots {
		if len(s.Within) > 0 && s.Within[0] == item {
			return s.Label
		}
	}
	return ""
}

// loaded returns the copy in use, nil until one loads.
func (a *Atlas) loaded() *atlasData {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.data
}

// AddressBySlug returns the place at an address. Ready is false until a copy
// is loaded, when no address can be known.
func (a *Atlas) AddressBySlug(slug string) (addr Address, found, ready bool) {
	data := a.loaded()
	if data == nil {
		return Address{}, false, false
	}
	at, ok := data.addresses.bySlug[slug]
	if !ok {
		return Address{}, false, true
	}
	return data.addresses.all[at], true, true
}

// AddressFor returns the address of the one place a name means. It reports
// false when the name means none, several, or a place with no address.
func (a *Atlas) AddressFor(ctx context.Context, name string) (Address, bool, error) {
	data := a.loaded()
	if data == nil || strings.TrimSpace(name) == "" {
		return Address{}, false, nil
	}
	choice, err := a.choosePlace(ctx, data, name)
	if err != nil || len(choice.main) != 1 {
		return Address{}, false, err
	}
	at, ok := data.addresses.byItem[choice.main[0]]
	if !ok {
		return Address{}, false, nil
	}
	return data.addresses.all[at], true, nil
}

// AlsoNamed returns the other places that share the name of the place with
// the given item id, most filmed first.
func (a *Atlas) AlsoNamed(item string) []Address {
	data := a.loaded()
	if data == nil {
		return nil
	}
	return data.addresses.alsoNamed(item, data.spotLabel(item))
}

// Addresses returns every place with at least atLeast titles, most filmed
// first.
func (a *Atlas) Addresses(atLeast int) []Address {
	data := a.loaded()
	if data == nil {
		return nil
	}
	all := data.addresses.all
	n, _ := slices.BinarySearchFunc(all, atLeast, func(addr Address, least int) int {
		if addr.Films >= least {
			return -1
		}
		return 1
	})
	return slices.Clone(all[:n])
}

// formerStates are the states that no longer exist and hold enough titles, or
// nearly, to be listed: Kingdom of Italy, Soviet Union, Yugoslavia, United
// Arab Republic, Byelorussian SSR, and West Berlin. Their pages still answer.
var formerStates = map[string]bool{
	"Q172579": true, "Q15180": true, "Q36704": true,
	"Q170468": true, "Q2895": true, "Q56036": true,
}

// CurrentAddresses is Addresses without the states that no longer exist.
func (a *Atlas) CurrentAddresses(atLeast int) []Address {
	return slices.DeleteFunc(a.Addresses(atLeast), func(addr Address) bool {
		return formerStates[addr.Item]
	})
}

// FamousTitles returns the IMDB ids of the first n titles, most famous first,
// each once. It is empty until a copy loads.
func (a *Atlas) FamousTitles(n int) []string {
	data := a.loaded()
	if data == nil {
		return nil
	}
	seen := make(map[string]bool, n)
	out := make([]string, 0, n)
	for _, film := range data.Films {
		if len(out) >= n {
			break
		}
		if film.IMDBID != "" && !seen[film.IMDBID] {
			seen[film.IMDBID] = true
			out = append(out, film.IMDBID)
		}
	}
	return out
}
