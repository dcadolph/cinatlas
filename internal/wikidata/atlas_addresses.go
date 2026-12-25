package wikidata

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// Address is one filmed place's own page on the site.
type Address struct {
	// Item is the place's Wikidata item id, which finds its films.
	Item string
	// Name is the place's name as its page is headed: its label, what it is when
	// another place would be headed the same, and the state or country that
	// places it, such as "Austin, Texas" or "Leeds (borough), England".
	Name string
	// Slug is the name as an address: "austin-texas".
	Slug string
	// Label is the place's own name, without the rest of Name.
	Label string
	// Kind is the plain word for what the place is, empty when unknown.
	Kind string
	// Where is the words in Name that say where the place is, or what it is when
	// Kind does not tell it apart, empty when Name has none.
	Where string
	// Region is the state or country in Name, empty when Name has none.
	Region string
	// Disputed names the countries a disputed place is listed under, in
	// alphabetical order. It is nil for any other place.
	Disputed []string
	// Films counts the titles filmed within the place, without those whose
	// articles name other places instead.
	Films int
}

// Path returns the place's page on the site.
func (a Address) Path() string {
	return "/place/" + a.Slug
}

// AlsoName returns what the page of another place calls this one, which has
// the same label: what it is when that alone tells the two apart, such as
// "Leeds, the city", and else its name, as for one whose name says where it is.
// A country is always called one.
func (a Address) AlsoName(page Address) string {
	twin := a.Label == page.Label && a.Region == page.Region && a.Kind != page.Kind && a.Where == ""
	if a.Kind != "" && (twin || a.Kind == countryKind) {
		return a.Label + ", the " + a.Kind
	}
	return a.Name
}

// say puts words that tell the place apart into its name and its address.
func (a *Address) say(words string) {
	a.Name = a.Label + " (" + words + ")"
	if a.Region != "" {
		a.Name += ", " + a.Region
	}
	a.Slug = fold.Slug(a.Name)
}

// addressBook finds places by address and addresses by place.
type addressBook struct {
	// all lists every address, most filmed first.
	all []Address
	// spots gives the position in atlasData.Spots of each address's place.
	spots []int32
	// bySlug and byItem index all. A plain name in bySlug leads to the place
	// that owns it, whatever that place's own address is, and so does an address
	// without the words that now tell its places apart. A place with no page
	// of its own leads in byItem to the one that has its titles.
	bySlug, byItem map[string]int32
	// byLabel indexes the places of one name, as its plain address, the owner
	// of that address first.
	byLabel map[string][]int32
}

// addressEntry is one place while the address book is being made.
type addressEntry struct {
	Address
	// plain is the place's label as an address, without its region.
	plain string
	// unsaid is the place's address before any words that tell it apart.
	unsaid string
	// rank orders claims to one address, lowest first.
	rank int
	// spot is the place's position in atlasData.Spots.
	spot int32
	// within lists the items that hold the place.
	within []string
	// bare marks a place Wikidata does not describe.
	bare bool
	// owner marks the place its name's plain address leads to.
	owner bool
}

// inside reports whether the place lies in another.
func (e addressEntry) inside(outer addressEntry) bool {
	return slices.Contains(e.within, outer.Item)
}

// unsaidName returns the place's name without any words that tell it apart.
func (e addressEntry) unsaidName() string {
	if e.Region == "" {
		return e.Label
	}
	return e.Label + ", " + e.Region
}

// unreadable reports whether a name's address has none of its letters, as for
// a name in another script.
func unreadable(slug, name string) bool {
	return !spelledPlain(name) && !strings.ContainsFunc(slug, func(r rune) bool { return r >= 'a' && r <= 'z' })
}

const (
	// countryKind is the word for a country.
	countryKind = "country"
	// cityKind is the word for a city.
	cityKind = "city"
	// countryMargin is how many times a country's titles another place needs
	// to take the country's plain name.
	countryMargin = 10
	// ownerMargin is how many more titles than a name's owner another place
	// needs to take the name, so names do not change hands from night to night.
	ownerMargin = 5
	// takeShare is the percentage of the titles of a wider place that a city
	// inside needs to take the name they share.
	takeShare = 50
	// keepShare is the percentage the city needs to keep that name.
	keepShare = 40
)

// firstOwners gives the owners of shared names that a copy saved without
// owners starts from, where the most titles alone would pick another place by
// less than ownerMargin.
var firstOwners = map[string]string{
	"brentwood": "Q909993", "cartagena": "Q657461", "charlestown": "Q1756813", "columbus": "Q16567",
	"covington": "Q1193960", "glencoe": "Q1924173", "greenwich": "Q179385", "lancaster": "Q320514",
	"lenno": "Q47633", "middletown": "Q1013038", "moosach": "Q525036",
	"newport": "Q101254", "rye": "Q1379757", "saint-michel": "Q3463005", "silverton": "Q947353",
	"st-charles": "Q773432", "trinity-church": "Q866896", "wembley-stadium": "Q128468", "woodstock": "Q991162",
}

// nameOwner returns the position in group of the place that owns its plain
// name. The group holds every place of one name in the order of compareOwners,
// and was is the item that owned the name until now, if any. The rules apply
// in this order:
//
// A single thing never beats a place that holds others. A country gives way
// only to a place with countryMargin times its titles. Of the rest, the most
// titles win, except that the owner until now gives way only to a place with
// ownerMargin more. Places inside one another count as one there, and the
// widest then gives way to the city inside it that has takeShare of its titles,
// or keepShare when the city has the name already.
func nameOwner(group []addressEntry, was string) int {
	places := group
	if n := slices.IndexFunc(group, func(e addressEntry) bool { return oneThing(e.Kind) }); n > 0 {
		places = group[:n]
	}
	if at := slices.IndexFunc(places, func(e addressEntry) bool { return e.Kind == countryKind }); at >= 0 {
		if places[0].Films < countryMargin*places[at].Films {
			return at
		}
		return 0
	}
	widest := func(at int) int {
		if outer := slices.IndexFunc(places, places[at].inside); outer >= 0 {
			return outer
		}
		return at
	}
	head := widest(0)
	if at := slices.IndexFunc(places, func(e addressEntry) bool { return e.Item == was }); at >= 0 {
		if held := widest(at); places[head].Films < places[held].Films+ownerMargin {
			head = held
		}
	}
	if places[head].Kind == cityKind {
		return head
	}
	for i, e := range places {
		share := takeShare
		if e.Item == was {
			share = keepShare
		}
		if (e.Kind == cityKind || e.Kind == "town") && e.inside(places[head]) &&
			100*e.Films >= share*places[head].Films {
			return i
		}
	}
	return head
}

// spelledPlain reports whether a name is spelled as its plain address is, with
// no accent or other letter outside ASCII.
func spelledPlain(name string) bool {
	return !strings.ContainsFunc(name, func(r rune) bool { return r > unicode.MaxASCII })
}

// markOwners marks the owner of each name and puts it ahead of the places that
// share the name. A place spelled as the plain name beats one spelled with
// accents, whatever their titles, so Macon is not Mâcon, but no single thing
// beats a place that holds others. The entries come in the order of compareOwners, and was maps
// each plain name to the item that owned it until now.
func markOwners(entries []addressEntry, was map[string]string) {
	groups := map[string][]int{}
	for i, e := range entries {
		groups[e.plain] = append(groups[e.plain], i)
	}
	for plain, all := range groups {
		at := slices.DeleteFunc(slices.Clone(all), func(i int) bool {
			return !spelledPlain(entries[i].Label) || oneThing(entries[i].Kind) != oneThing(entries[all[0]].Kind)
		})
		if len(at) == 0 {
			at = all
		}
		group := make([]addressEntry, len(at))
		for i, j := range at {
			group[i] = entries[j]
		}
		entries[at[nameOwner(group, cmp.Or(was[plain], firstOwners[plain]))]].owner = true
	}
	slices.SortStableFunc(entries, func(a, b addressEntry) int { return compareBool(b.owner, a.owner) })
}

// plainHeading returns the position in group of the place that needs no word
// for what it is. The group holds the places that would be headed the same, in
// the order markOwners leaves. That is the country, else the city, town, or
// municipality inside another of them that is no city itself, else the first.
func plainHeading(group []addressEntry) int {
	if at := slices.IndexFunc(group, func(e addressEntry) bool { return e.Kind == countryKind }); at >= 0 {
		return at
	}
	return max(0, slices.IndexFunc(group, func(e addressEntry) bool {
		return (e.Kind == cityKind || e.Kind == "town" || e.Kind == "municipality") &&
			slices.ContainsFunc(group, func(outer addressEntry) bool { return outer.Kind != cityKind && e.inside(outer) })
	}))
}

// compareOwners orders the places of one name by their claim to its plain
// address. A ship, a studio, or another single thing comes after every city,
// region, and country. After that the most titles win, then the lower item id,
// which no refresh can change.
func compareOwners(a, b addressEntry) int {
	return cmp.Or(compareBool(oneThing(a.Kind), oneThing(b.Kind)),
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
// plain address of a name leads to the place nameOwner picks. Two places that
// would still share an address are told apart by item id, which the owner of
// the name never needs.
func newAddressBook(d *atlasData) addressBook {
	var entries []addressEntry
	for si, spot := range d.Spots {
		if spot.Label == "" || len(spot.Within) == 0 {
			continue
		}
		addr := Address{Item: spot.Within[0], Kind: spot.Kind, Disputed: listedUnder(spot.Within)}
		var rank int
		addr.Label, addr.Region, rank = spotName(spot)
		addr.Name = addr.Label
		if addr.Region != "" {
			addr.Name += ", " + addr.Region
		}
		addr.Slug = fold.Slug(addr.Name)
		plain := fold.Slug(spot.Label)
		if unreadable(plain, spot.Label) || len(addr.Slug) == 1 {
			addr.Slug = strings.ToLower(addr.Item)
			plain = addr.Slug
		}
		addr.Films = len(d.places[addr.Item]) - d.uncounted[addr.Item]
		if addr.Slug == "" || addr.Films == 0 {
			continue
		}
		entries = append(entries, addressEntry{
			Address: addr, plain: plain, unsaid: addr.Slug, rank: rank, spot: int32(si), within: spot.Within[1:], bare: spot.Bare,
		})
	}
	slices.SortFunc(entries, compareOwners)
	entries, led := foldBare(entries)
	markOwners(entries, d.Owners)
	tellApart(entries, d.Spots)
	claims := make([]int, len(entries))
	for i := range claims {
		claims[i] = i
	}
	slices.SortStableFunc(claims, func(i, j int) int {
		a, b := entries[i], entries[j]
		return cmp.Or(compareBool(b.owner && b.Slug == b.plain, a.owner && a.Slug == a.plain),
			compareBool(b.owner, a.owner), cmp.Compare(a.rank, b.rank),
			cmp.Compare(itemNumber(a.Item), itemNumber(b.Item)))
	})
	taken := make(map[string]bool, len(entries))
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
		for _, slug := range []string{e.plain, e.unsaid} {
			if _, ok := book.bySlug[slug]; !ok {
				book.bySlug[slug] = at
			}
		}
	}
	for _, e := range entries {
		for _, name := range []string{e.Name, e.unsaidName(), e.Label} {
			slug := fold.FirstSlug(name)
			if _, ok := book.bySlug[slug]; !ok && slug != "" {
				book.bySlug[slug] = book.byItem[e.Item]
			}
		}
	}
	for _, m := range []map[string]string{led, movedSpots} {
		for from, to := range m {
			at, ok := book.byItem[to]
			if _, taken := book.byItem[from]; ok && !taken {
				book.byItem[from] = at
			}
		}
	}
	return book
}

// spotName returns a spot's name, the state or country that places it, and
// its rank in a claim to an address: a country, then a state, then the rest. A
// name that already says the country, such as Mexico City, has no region, and
// a state named like a country, Georgia, says whose it is.
func spotName(spot atlasSpot) (string, string, int) {
	if d, ok := divisions()[spot.Within[0]]; ok {
		if d.country == "" {
			return d.name, "", 0
		}
		if isCountry(d.name) {
			return d.name, divisions()[d.country].name, 1
		}
		return d.name, "", 1
	}
	region := regionOf(spot.Within[1:])
	label, folded := fold.Name(spot.Label), fold.Name(region)
	if region == "" || label == folded || strings.HasSuffix(label, " "+folded) ||
		strings.HasPrefix(label, folded+" ") && isCountry(region) {
		return spot.Label, "", 2
	}
	return spot.Label, region, 2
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

// owners maps the plain name of every place, or only of those that share one,
// to the item that owns it.
func (b addressBook) owners(shared bool) map[string]string {
	out := make(map[string]string)
	for plain, at := range b.byLabel {
		if !shared || len(at) > 1 {
			out[plain] = b.all[at[0]].Item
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
// several share the name, and "" otherwise. A name typed just as one of them is
// written, such as Mâcon, means that one.
func (b addressBook) owner(name string) string {
	at := b.byLabel[fold.Slug(name)]
	if len(at) < 2 {
		return ""
	}
	if i := slices.IndexFunc(at, func(i int32) bool { return strings.EqualFold(b.all[i].Label, name) }); i >= 0 {
		return b.all[at[i]].Item
	}
	return b.all[at[0]].Item
}

// hasPage reports whether item is a place with a page of its own.
func (b addressBook) hasPage(item string) bool {
	at, ok := b.byItem[item]
	return ok && b.all[at].Item == item
}

// bestKnown reports whether item owns the plain address of its label.
func (b addressBook) bestKnown(item, label string) bool {
	at := b.byLabel[fold.Slug(label)]
	return len(at) > 0 && b.all[at[0]].Item == item
}

// maxSlug is more bytes than any place's address has. A longer one is no
// place, and looking for one inside it takes time that grows with its length.
const maxSlug = 200

// itemSuffix matches the item id at the end of an address.
var itemSuffix = regexp.MustCompile(`-(q[0-9]+)$`)

// at returns the place an address leads to. An address told apart by item id
// still leads to its place after the place gets a better one, and one that says
// what or where the place is still leads to the name once those words change.
func (b addressBook) at(slug string) (Address, bool) {
	if at, ok := b.bySlug[slug]; ok {
		return b.all[at], true
	}
	if len(slug) > maxSlug {
		return Address{}, false
	}
	m := itemSuffix.FindStringSubmatch(slug)
	if m == nil {
		for _, word := range kindSlugs() {
			name, region, ok := strings.Cut(slug, "-"+word)
			if at, found := b.bySlug[name+region]; ok && found && (region == "" || region[0] == '-') {
				return b.all[at], true
			}
		}
		return b.withoutWhere(slug)
	}
	at, ok := b.byItem[strings.ToUpper(m[1])]
	if !ok {
		return Address{}, false
	}
	return b.all[at], true
}

// withoutWhere returns the place an address leads to once the name of another
// place is taken out of its middle, as Isère is in "vienne-isere-france".
func (b addressBook) withoutWhere(slug string) (Address, bool) {
	words := strings.Split(slug, "-")
	for from := 1; from < len(words); from++ {
		for to := from + 1; to < len(words); to++ {
			if _, ok := b.byLabel[strings.Join(words[from:to], "-")]; !ok {
				continue
			}
			rest := strings.Join(words[:from], "-") + "-" + strings.Join(words[to:], "-")
			if at, ok := b.bySlug[rest]; ok {
				return b.all[at], true
			}
		}
	}
	return Address{}, false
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

// LinkedTitles returns the IMDB ids of the titles on the first page of any
// place with at least atLeast titles, a page holding perPage of them. The most
// famous comes first, each once. It is empty until a copy loads.
func (a *Atlas) LinkedTitles(atLeast, perPage int) []string {
	data := a.loaded()
	if data == nil {
		return nil
	}
	linked := make([]bool, len(data.Films))
	for _, addr := range a.CurrentAddresses(atLeast) {
		films := make([]int32, 0, len(data.places[addr.Item]))
		for _, hit := range data.places[addr.Item] {
			films = append(films, hit.film)
		}
		slices.Sort(films)
		films = slices.Compact(films)
		for _, film := range films[:min(perPage, len(films))] {
			linked[film] = true
		}
	}
	seen := map[string]bool{}
	var out []string
	for i, film := range data.Films {
		if linked[i] && film.IMDBID != "" && !seen[film.IMDBID] {
			seen[film.IMDBID] = true
			out = append(out, film.IMDBID)
		}
	}
	return out
}

// FamousTitles returns the IMDB ids of the first n titles, most famous first,
// each once, or every title when there are fewer. It is empty until a copy
// loads.
func (a *Atlas) FamousTitles(n int) []string {
	data := a.loaded()
	if data == nil {
		return nil
	}
	n = min(n, len(data.Films))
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
