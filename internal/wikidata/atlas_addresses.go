package wikidata

import (
	"cmp"
	"context"
	"regexp"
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
	// bySlug and byItem index all. A plain name in bySlug leads to the place
	// that owns it, whatever that place's own address is.
	bySlug, byItem map[string]int32
	// byLabel indexes the places of one name, as its plain address, the owner
	// of that address first.
	byLabel map[string][]int32
}

// addressEntry is one place while the address book is being made.
type addressEntry struct {
	Address
	// plain is the place's name as an address, without its region.
	plain string
	// kind is the plain word for what the place is, empty when unknown.
	kind string
	// rank orders claims to one address, lowest first.
	rank int
	// spot is the place's position in atlasData.Spots.
	spot int32
	// within lists the items that hold the place.
	within []string
	// owner marks the place its name's plain address leads to.
	owner bool
}

const (
	// countryMargin is how many times a country's titles another place needs
	// to take the country's plain name.
	countryMargin = 10
	// cityShare is the part of the titles of a wider place, as one over it,
	// that a city inside needs to take the name they share.
	cityShare = 2
)

// nameOwner returns the position in group of the place that owns its plain
// name. The group holds every place of one name, in the order of
// compareOwners, and its first owns the name with two exceptions. A country
// gives way only to a place with countryMargin times its titles. A state or
// borough gives way to the city inside it that has cityShare of its titles.
func nameOwner(group []addressEntry) int {
	first := group[0]
	if at := slices.IndexFunc(group, func(e addressEntry) bool { return e.kind == "country" }); at >= 0 {
		if first.Films < countryMargin*group[at].Films {
			return at
		}
		return 0
	}
	if first.kind == "city" {
		return 0
	}
	at := slices.IndexFunc(group, func(e addressEntry) bool {
		return (e.kind == "city" || e.kind == "town") && slices.Contains(e.within, first.Item) &&
			cityShare*e.Films >= first.Films
	})
	return max(at, 0)
}

// markOwners marks the owner of each name and puts it ahead of the places that
// share the name. The entries come in the order of compareOwners.
func markOwners(entries []addressEntry) {
	groups := map[string][]int{}
	for i, e := range entries {
		groups[e.plain] = append(groups[e.plain], i)
	}
	for _, at := range groups {
		group := make([]addressEntry, len(at))
		for i, j := range at {
			group[i] = entries[j]
		}
		entries[at[nameOwner(group)]].owner = true
	}
	slices.SortStableFunc(entries, func(a, b addressEntry) int { return compareBool(b.owner, a.owner) })
}

// compareOwners orders the places of one name by their claim to its plain
// address. A ship, a studio, or another single thing comes after every city,
// region, and country. After that the most titles win, then the lower item id,
// which no refresh can change.
func compareOwners(a, b addressEntry) int {
	return cmp.Or(compareBool(oneThing(a.kind), oneThing(b.kind)),
		cmp.Compare(b.Films, a.Films), cmp.Compare(itemNumber(a.Item), itemNumber(b.Item)))
}

// compareBool orders false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// newAddressBook gives an address to every spot with a name and films. The
// plain address of a name leads to the place nameOwner picks. Another place whose address would be that plain name gets one that says what it is,
// such as "berlin-ship". Two places that would still share an address are told
// apart by item id.
func newAddressBook(d *atlasData) addressBook {
	var entries []addressEntry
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
		entries = append(entries, addressEntry{
			Address: Address{Item: item, Name: name, Slug: slug, Films: films},
			plain:   fold.Slug(spot.Label), kind: spot.Kind, rank: rank, spot: int32(si), within: spot.Within[1:],
		})
	}
	slices.SortFunc(entries, compareOwners)
	markOwners(entries)
	owned := make(map[string]bool, len(entries))
	for i := range entries {
		e := &entries[i]
		switch {
		case !owned[e.plain] || e.Slug != e.plain:
		case e.kind == "":
			e.Slug += "-" + strings.ToLower(e.Item)
		default:
			e.Slug += "-" + e.kind
			// A country's name needs no more said, and its page is known by it.
			if e.kind != "country" {
				e.Name += " (" + e.kind + ")"
			}
		}
		owned[e.plain] = true
	}
	claims := make([]int, len(entries))
	for i := range claims {
		claims[i] = i
	}
	slices.SortStableFunc(claims, func(i, j int) int {
		a, b := entries[i], entries[j]
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(itemNumber(a.Item), itemNumber(b.Item)))
	})
	taken := make(map[string]bool, len(entries))
	first := map[string]bool{}
	for i, e := range entries {
		if !first[e.plain] && e.Slug == e.plain {
			taken[e.Slug] = true
			claims = slices.DeleteFunc(claims, func(at int) bool { return at == i })
		}
		first[e.plain] = true
	}
	for _, i := range claims {
		e := &entries[i]
		if taken[e.Slug] {
			e.Slug += "-" + strings.ToLower(e.Item)
		}
		taken[e.Slug] = true
	}

	order := slices.Clone(entries)
	slices.SortStableFunc(order, func(a, b addressEntry) int {
		return cmp.Or(cmp.Compare(b.Films, a.Films), cmp.Compare(a.rank, b.rank),
			cmp.Compare(itemNumber(a.Item), itemNumber(b.Item)))
	})
	book := addressBook{
		all: make([]Address, len(order)), spots: make([]int32, len(order)),
		bySlug: make(map[string]int32, 2*len(order)), byItem: make(map[string]int32, len(order)),
		byLabel: make(map[string][]int32, len(order)),
	}
	for i, e := range order {
		at := int32(i)
		book.all[i] = e.Address
		book.spots[i] = e.spot
		book.bySlug[e.Slug] = at
		book.byItem[e.Item] = at
	}
	for _, e := range entries {
		at := book.byItem[e.Item]
		book.byLabel[e.plain] = append(book.byLabel[e.plain], at)
		if _, ok := book.bySlug[e.plain]; !ok {
			book.bySlug[e.plain] = at
		}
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
// of the place at an address, the name's owner first.
func (b addressBook) alsoNamed(item, label string) []Address {
	var out []Address
	for _, at := range b.byLabel[fold.Slug(label)] {
		if b.all[at].Item != item {
			out = append(out, b.all[at])
		}
	}
	return out
}

// named returns the item ids of the places with a name, its owner first and
// at most limit.
func (b addressBook) named(name string, limit int) []string {
	at := b.byLabel[fold.Slug(name)]
	items := make([]string, 0, min(len(at), limit))
	for _, i := range at[:min(len(at), limit)] {
		items = append(items, b.all[i].Item)
	}
	return items
}

// owner returns the item id of the place a name's plain address leads to when
// several share the name, and "" otherwise.
func (b addressBook) owner(name string) string {
	at := b.byLabel[fold.Slug(name)]
	if len(at) < 2 {
		return ""
	}
	return b.all[at[0]].Item
}

// bestKnown reports whether item owns the plain address of its label.
func (b addressBook) bestKnown(item, label string) bool {
	at := b.byLabel[fold.Slug(label)]
	return len(at) > 0 && b.all[at[0]].Item == item
}

// itemSuffix matches the item id at the end of an address.
var itemSuffix = regexp.MustCompile(`-(q[0-9]+)$`)

// at returns the place an address leads to. An address told apart by item id
// still leads to its place after the place gets a better one.
func (b addressBook) at(slug string) (Address, bool) {
	if at, ok := b.bySlug[slug]; ok {
		return b.all[at], true
	}
	m := itemSuffix.FindStringSubmatch(slug)
	if m == nil {
		return Address{}, false
	}
	at, ok := b.byItem[strings.ToUpper(m[1])]
	if !ok {
		return Address{}, false
	}
	return b.all[at], true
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

// AddressBySlug returns the place an address leads to, whose own address may
// be another: a plain name leads to the place that owns it. Ready is false
// until a copy is loaded, when no address can be known.
func (a *Atlas) AddressBySlug(slug string) (addr Address, found, ready bool) {
	data := a.loaded()
	if data == nil {
		return Address{}, false, false
	}
	addr, found = data.addresses.at(slug)
	return addr, found, true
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
// the given item id, the name's owner first.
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
