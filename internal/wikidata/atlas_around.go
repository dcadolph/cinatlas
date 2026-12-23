package wikidata

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

// NearFilm is a title shot near a point.
type NearFilm struct {
	Film
	// KM is how far its nearest filming place is, in kilometers.
	KM float64
}

// Landmark is a named place and where it is.
type Landmark struct {
	// Name is the place's readable name.
	Name string
	// Path is the page that lists its films, empty when it has none.
	Path string
	// Lat and Lon are its coordinates in decimal degrees.
	Lat, Lon float64
	// Wide reports a country or a state, whose middle is near nothing in
	// particular.
	Wide bool
}

// PointsKnown reports whether the copy in use knows where its places are. A
// copy saved by an older version does not until it is refreshed.
func (a *Atlas) PointsKnown() bool {
	data := a.loaded()
	return data != nil && slices.ContainsFunc(data.Spots, func(s atlasSpot) bool { return s.At != nil })
}

// Around returns every title shot within km of a point, most famous first,
// each with its nearest filming place. A country, a state, a county, or
// anything else whose middle says little counts for nothing, and so does a
// place that may be only where the story is set.
func (a *Atlas) Around(lat, lon, km float64) []NearFilm {
	data := a.loaded()
	if data == nil {
		return nil
	}
	hulls := data.hullItems()
	away := map[int32]float64{}
	for i, s := range data.Spots {
		if s.At == nil || len(s.Within) == 0 || s.Label == "" || hulls[s.Within[0]] || tooWide(s.Within[0], s.Label) {
			continue
		}
		if d := model.DistanceKM(lat, lon, s.At[0], s.At[1]); d <= km {
			away[int32(i)] = d //nolint:gosec // Far below the limit.
		}
	}
	if len(away) == 0 {
		return nil
	}
	var out []NearFilm
	for _, f := range data.Films {
		unsure := data.unconfirmedFor[f.IMDBID]
		nearest, found := int32(0), false
		for _, si := range f.Spots {
			d, ok := away[si]
			if !ok || slices.Contains(unsure, si) || found && d >= away[nearest] {
				continue
			}
			nearest, found = si, true
		}
		if !found {
			continue
		}
		out = append(out, NearFilm{KM: away[nearest], Film: Film{
			Title: f.Title, Year: f.Year, IMDBID: f.IMDBID, Place: data.Spots[nearest].Label,
		}})
	}
	return out
}

// PrecisePlaces counts a title's filming places smaller than a state, without
// the ones no source confirms. It reports false while no copy is loaded.
func (a *Atlas) PrecisePlaces(imdbID string) (int, bool) {
	data := a.loaded()
	if data == nil {
		return 0, false
	}
	at, ok := data.filmAt[imdbID]
	if !ok {
		return 0, true
	}
	unsure := data.unconfirmedFor[imdbID]
	n := 0
	for _, si := range data.Films[at].Spots {
		s := data.Spots[si]
		if s.Label != "" && len(s.Within) > 0 && !tooWide(s.Within[0], s.Label) && !slices.Contains(unsure, si) {
			n++
		}
	}
	return n, true
}

// PlacesAround returns up to n places within km of a point that have at
// least atLeast titles, most filmed first, under Nearby's rules.
func (a *Atlas) PlacesAround(lat, lon, km float64, atLeast, n int) []NearPlace {
	data := a.loaded()
	if data == nil {
		return nil
	}
	return data.placesAround(atlasPoint{lat, lon}, "", atLeast, km, n)
}

// Landmark returns where the place a name means is, false when no place has
// the name. A place with films wins over one without, and among those
// without, the best known wins.
func (a *Atlas) Landmark(ctx context.Context, name string) (Landmark, bool, error) {
	data := a.loaded()
	if data == nil || strings.TrimSpace(name) == "" {
		return Landmark{}, false, nil
	}
	choice, err := a.choosePlace(ctx, data, name)
	if err != nil || len(choice.main) == 0 {
		return Landmark{}, false, err
	}
	if at, ok := data.addresses.byItem[choice.main[0]]; ok {
		addr := data.addresses.all[at]
		mark := Landmark{Name: addr.Name, Path: addr.Path(), Wide: tooWide(addr.Item, addr.Name)}
		if p := data.spotOf(at).At; p != nil {
			mark.Lat, mark.Lon = p[0], p[1]
			return mark, true, nil
		}
		if mark.Wide {
			return mark, true, nil
		}
		mark.Lat, mark.Lon, ok, err = a.client.Point(ctx, addr.Item)
		return mark, ok, err
	}
	if tooWide(choice.main[0], name) {
		return Landmark{Name: name, Wide: true}, true, nil
	}
	facts, err := a.client.placeFacts(ctx, choice.main)
	if err != nil {
		return Landmark{}, false, err
	}
	items := slices.Clone(choice.main)
	slices.SortStableFunc(items, func(x, y string) int { return cmp.Compare(facts[y].links, facts[x].links) })
	for _, item := range items {
		lat, lon, ok, err := a.client.Point(ctx, item)
		if err != nil {
			return Landmark{}, false, err
		}
		if !ok {
			continue
		}
		fact := facts[item]
		mark := Landmark{Name: cmp.Or(fact.label, name), Lat: lat, Lon: lon, Wide: tooWide(item, fact.label)}
		if fact.country != "" && fact.country != mark.Name {
			mark.Name += ", " + fact.country
		}
		return mark, true, nil
	}
	return Landmark{}, false, nil
}

// hullItems returns the item ids of the places that are mostly one smaller
// place.
func (d *atlasData) hullItems() map[string]bool {
	out := map[string]bool{}
	for i := range d.hulls() {
		out[d.addresses.all[i].Item] = true
	}
	return out
}

// tooWide reports a country, a state, or a county, whose coordinates are the
// middle of something too large to be near.
func tooWide(item, name string) bool {
	if _, ok := divisions()[item]; ok || formerStates[item] {
		return true
	}
	name, _, _ = strings.Cut(name, ",")
	return strings.HasSuffix(name, " County") || strings.HasPrefix(name, "County ") ||
		strings.HasSuffix(name, " Province")
}
