package wikidata

import (
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

// NearPlace is a filmed place near another one.
type NearPlace struct {
	Address
	// KM is the distance between the two in kilometers.
	KM float64
}

// lastPoints returns where the spots of the copy in use are, by item id, for
// a refresh whose own pull of them failed.
func (a *Atlas) lastPoints() map[string]atlasPoint {
	out := map[string]atlasPoint{}
	data := a.loaded()
	if data == nil {
		return out
	}
	for _, s := range data.Spots {
		if s.At != nil && len(s.Within) > 0 {
			out[s.Within[0]] = *s.At
		}
	}
	return out
}

// Nearby returns up to n places within km of the place with the given item
// id that have at least atLeast titles, most filmed first. Countries, states,
// studios, and places that are mostly one smaller place are left out, and no
// place returned holds another. It returns none for a country or a state,
// whose middle is near nothing in particular.
func (a *Atlas) Nearby(item string, atLeast int, km float64, n int) []NearPlace {
	data := a.loaded()
	if data == nil {
		return nil
	}
	at, ok := data.addresses.byItem[item]
	_, isDivision := divisions()[item]
	if !ok || isDivision || data.spotOf(at).At == nil {
		return nil
	}
	from := *data.spotOf(at).At
	hulls := data.hulls()
	taken, holding := map[string]bool{}, map[string]bool{}
	var out []NearPlace
	for i, addr := range data.addresses.all {
		if len(out) == n || addr.Films < atLeast {
			break
		}
		spot := data.spotOf(int32(i)) //nolint:gosec // Far below the limit.
		_, isDivision := divisions()[addr.Item]
		if addr.Item == item || spot.At == nil || isDivision || formerStates[addr.Item] || hulls[int32(i)] ||
			holding[addr.Item] || isStudio(addr.Name) ||
			slices.ContainsFunc(spot.Within, func(outer string) bool { return taken[outer] }) {
			continue
		}
		away := model.DistanceKM(from[0], from[1], spot.At[0], spot.At[1])
		if away > km {
			continue
		}
		taken[addr.Item] = true
		for _, outer := range spot.Within {
			holding[outer] = true
		}
		out = append(out, NearPlace{Address: addr, KM: away})
	}
	return out
}

// isStudio reports whether a place's name is a studio's.
func isStudio(name string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc(studioWords, func(word string) bool { return strings.Contains(name, word) })
}
