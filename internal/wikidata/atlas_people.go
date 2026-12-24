package wikidata

import (
	"slices"
	"strings"
	"sync"
)

// TitlePlace is one place a title was shot at that has a page.
type TitlePlace struct {
	Address
	// Within lists the item ids of the places that hold it.
	Within []string
	// Wide marks a place as large as a state or a county.
	Wide bool
	// Smallest reports that it holds none of the title's other places, so
	// counting only these counts a studio and its city once.
	Smallest bool
	// Country is the item id of the country it is in, empty when it is in none
	// or in two.
	Country string
}

// IsCity reports whether the place is a city.
func (p TitlePlace) IsCity() bool { return p.Kind == cityKind }

// IsTown reports whether the place is a town, village, or municipality.
func (p TitlePlace) IsTown() bool {
	return p.Kind == "town" || p.Kind == "village" || p.Kind == "municipality"
}

// continents holds the name of every continent a country is on.
var continents = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, d := range divisions() {
		if d.continent != "" {
			out[d.continent] = true
		}
	}
	return out
})

// asLargeAsCountry reports whether a spot is a country, one that no longer
// exists, or a continent, which says little about where a title was shot.
func asLargeAsCountry(spot atlasSpot) bool {
	return IsCountry(spot.Within[0], "") || formerStates[spot.Within[0]] || continents()[spot.Label]
}

// PlacesOf returns the places the titles with any of the IMDB ids were shot at,
// taken as one title. Left out are the places a source leaves in doubt, those
// with no page, and a country, unless it is confirmed by hand. It reports false
// while no copy is loaded.
func (a *Atlas) PlacesOf(imdbIDs ...string) ([]TitlePlace, bool) {
	data := a.loaded()
	if data == nil {
		return nil, false
	}
	var out []TitlePlace
	for _, imdbID := range imdbIDs {
		at, ok := data.filmAt[imdbID]
		if !ok {
			continue
		}
		unsure := data.unconfirmedFor[imdbID]
		for _, si := range data.Films[at].Spots {
			if int(si) >= len(data.Spots) || whyUnsure(unsure, si) != "" {
				continue
			}
			spot := data.Spots[si]
			// A spot recorded with no value has the address of a blank node.
			if spot.Label == "" || len(spot.Within) == 0 || strings.Contains(spot.Label, "://") ||
				asLargeAsCountry(spot) && !slices.Contains(a.confirmed[imdbID], spot.Within[0]) {
				continue
			}
			page, ok := data.addresses.byItem[spot.Within[0]]
			if !ok {
				continue
			}
			addr := data.addresses.all[page]
			if slices.ContainsFunc(out, func(p TitlePlace) bool { return p.Item == addr.Item }) {
				continue
			}
			country, _ := countryOf(spot.Within)
			out = append(out, TitlePlace{Address: addr, Within: spot.Within[1:],
				Wide: tooWide(addr.Item, addr.Label), Country: country})
		}
	}
	for i, p := range out {
		// Two places recorded as inside each other both stay.
		out[i].Smallest = !slices.ContainsFunc(out, func(q TitlePlace) bool {
			return slices.Contains(q.Within, p.Item) && !slices.Contains(p.Within, q.Item)
		})
	}
	return out, true
}
