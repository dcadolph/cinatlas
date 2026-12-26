package wikidata

import (
	"cmp"
	"math"
	"slices"
)

const (
	// hullShare is the part of a place's titles that one smaller place inside
	// it must hold for the larger to be that place by another name, as
	// Los Angeles County is Los Angeles.
	hullShare = 0.6
	// coverTitles is how many of a place's best known titles its card's title
	// is picked from.
	coverTitles = 60
	// coverFame is added to a title's fame rank before it is weighed, so the
	// very best known titles do not beat every other by rank alone.
	coverFame = 150
	// coverChoices is how many titles a place's card may choose from.
	coverChoices = 20
)

// coverShares is how many of the cards each continent gets, by its part of
// coverWhole. They lean toward the continents with the most filmed places.
var coverShares = []struct {
	// continent is the continent's name.
	continent string
	// cards is its part.
	cards int
}{
	{"Europe", 7}, {"North America", 7}, {"Asia", 4},
	{"South America", 2}, {"Africa", 2}, {"Oceania", 2},
}

// coverWhole is the sum of coverShares.
const coverWhole = 24

// coverCountry is the most cards one country gets.
const coverCountry = 4

// studioWords mark a place that is a studio, where a film's setting is built
// and not found.
var studioWords = []string{"studio", "stage", "backlot", "cinecitt"}

// PlaceCover is a place worth a card, with the titles its card may name.
type PlaceCover struct {
	Address
	// Titles are well-known titles shot there, the best fit first. A title
	// shot in few other places fits best.
	Titles []Film
}

// CountryPlaces is a country and the places in it.
type CountryPlaces struct {
	// Name is the country's name.
	Name string
	// Country is the country's own address. Its Slug is empty when it has
	// none.
	Country Address
	// Places lists the places in the country, most filmed first.
	Places []Address
}

// ContinentPlaces is a continent and its countries.
type ContinentPlaces struct {
	// Name is the continent's name, empty for the places in no one country.
	Name string
	// Countries lists its countries by name.
	Countries []CountryPlaces
}

// spotOf returns the spot behind an address.
func (d *atlasData) spotOf(at int32) atlasSpot {
	return d.Spots[d.addresses.spots[at]]
}

// hulls marks, by position in the address book, the places whose titles are
// mostly in one smaller place inside them.
func (d *atlasData) hulls() map[int32]bool {
	out := map[int32]bool{}
	for i, addr := range d.addresses.all {
		for _, item := range d.spotOf(int32(i)).Within[1:] {
			outer, ok := d.addresses.byItem[item]
			if ok && outer != int32(i) &&
				float64(addr.Films) >= hullShare*float64(d.addresses.all[outer].Films) {
				out[outer] = true
			}
		}
	}
	return out
}

// coverFilms returns the titles a place's card may name, best fit first: well
// known, confirmed there, and shot in few other places. Held maps an IMDB id to
// the places it may not be named for.
func (d *atlasData) coverFilms(item string, held map[string][]string) []Film {
	type weighed struct {
		film   Film
		weight float64
	}
	var found []weighed
	hits := d.places[item]
	for _, hit := range hits[:min(len(hits), coverTitles)] {
		f := d.Films[hit.film]
		if why, _ := d.doubtAt(f, []string{item}); why != "" || slices.Contains(held[f.IMDBID], item) {
			continue
		}
		found = append(found, weighed{
			film:   Film{Title: f.Title, Year: f.Year, IMDBID: f.IMDBID},
			weight: float64(hit.film+coverFame) * math.Sqrt(float64(len(f.Spots))),
		})
	}
	slices.SortStableFunc(found, func(a, b weighed) int { return cmp.Compare(a.weight, b.weight) })
	out := make([]Film, 0, coverChoices)
	for _, w := range found[:min(len(found), coverChoices)] {
		out = append(out, w.film)
	}
	return out
}

// Covers returns up to n places worth a card, most filmed first: cities and
// sights, never a country, a state, a studio, a disputed place, or a place that
// is mostly one smaller place. Each continent gets its share, no country gets more than
// coverCountry, and no card's place lies inside another's.
func (a *Atlas) Covers(n int) []PlaceCover {
	data := a.loaded()
	if data == nil {
		return nil
	}
	left := map[string]int{}
	for _, share := range coverShares {
		left[share.continent] = int(math.Ceil(float64(n*share.cards) / coverWhole))
	}
	hulls := data.hulls()
	taken := map[string]bool{}
	holding := map[string]bool{}
	perCountry := map[string]int{}
	out := make([]PlaceCover, 0, n)
	for i, addr := range data.addresses.all {
		if len(out) == n {
			break
		}
		within := data.spotOf(int32(i)).Within
		country, continent := countryOf(within)
		_, isDivision := divisions()[addr.Item]
		if isDivision || country == "" || disputed(within) || left[continent] == 0 || perCountry[country] == coverCountry ||
			hulls[int32(i)] || holding[addr.Item] || formerStates[addr.Item] ||
			slices.ContainsFunc(within, func(item string) bool { return taken[item] }) ||
			isStudio(addr.Name) {
			continue
		}
		titles := data.coverFilms(addr.Item, a.held)
		if len(titles) == 0 {
			continue
		}
		taken[addr.Item] = true
		for _, item := range within {
			holding[item] = true
		}
		left[continent]--
		perCountry[country]++
		out = append(out, PlaceCover{Address: addr, Titles: titles})
	}
	return out
}

// Directory returns every place with at least atLeast titles by continent and
// country, each in order of name with the places in no one country last.
func (a *Atlas) Directory(atLeast int) []ContinentPlaces {
	data := a.loaded()
	if data == nil {
		return nil
	}
	type key struct{ continent, country string }
	places := map[key][]Address{}
	for _, addr := range a.CurrentAddresses(atLeast) {
		at, ok := data.addresses.byItem[addr.Item]
		if !ok {
			continue
		}
		country, continent := countryOf(data.spotOf(at).Within)
		k := key{continent: continent, country: country}
		if addr.Item != country {
			places[k] = append(places[k], addr)
		} else if _, ok := places[k]; !ok {
			places[k] = nil
		}
	}
	byContinent := map[string][]CountryPlaces{}
	for k, list := range places {
		c := CountryPlaces{Name: divisions()[k.country].name, Places: list}
		if at, ok := data.addresses.byItem[k.country]; ok {
			c.Country = data.addresses.all[at]
		}
		byContinent[k.continent] = append(byContinent[k.continent], c)
	}
	out := make([]ContinentPlaces, 0, len(byContinent))
	for name, countries := range byContinent {
		slices.SortFunc(countries, func(a, b CountryPlaces) int { return cmp.Compare(a.Name, b.Name) })
		out = append(out, ContinentPlaces{Name: name, Countries: countries})
	}
	slices.SortFunc(out, func(a, b ContinentPlaces) int {
		if (a.Name == "") != (b.Name == "") {
			return cmp.Compare(b.Name, a.Name)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}
