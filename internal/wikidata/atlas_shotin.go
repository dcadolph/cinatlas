package wikidata

import (
	"cmp"
	"fmt"
	"io"

	"github.com/dcadolph/cinatlas/internal/shotin"
)

// WithShotIn adds the filming places Wikipedia's categories record. open
// returns the data from its start, and is called once a refresh, so the data
// is read a line at a time and never held.
func WithShotIn(open func() io.Reader) AtlasOption {
	return func(a *Atlas) { a.shotIn = open }
}

// shotInTally counts what the categories added, for the log.
type shotInTally struct {
	// pairs counts the pairs of title and place added.
	pairs int
	// known counts the pairs Wikidata already has, or has a place inside.
	known int
	// confirmed counts the doubtful pairs a category settled.
	confirmed int
	// animated counts the titles left out as animated.
	animated int
}

// addShotIn folds the categories' places into the pulls, after the rows
// Wikidata gave, so a title both know keeps its Wikidata name and fame. A
// category place at or within a doubtful place takes the doubt out of drops.
// One that is, or holds, a place the title already has for sure adds nothing.
// A place its article does not back is added with that doubt, and one whose
// article names other places instead settles no doubt.
// A category for the country itself backs a record that had only the country.
// Wrong pairs still win, since they apply when the copy is put together.
func (a *Atlas) addShotIn(p *atlasPulls, drops map[string]string) (shotInTally, error) {
	var tally shotInTally
	if a.shotIn == nil {
		return tally, nil
	}
	rows := map[string][]int32{}
	for i, row := range p.films {
		id := row.imdbID
		if s, ok := p.series[row.film]; ok {
			id = s.imdbID
		}
		rows[id] = append(rows[id], int32(i)) //nolint:gosec // Far below the limit.
	}
	var head shotin.Header
	err := shotin.Read(a.shotIn(), func(h shotin.Header) error {
		head = h
		for _, place := range h.Places {
			if readableLabel(p.spotLabels[place.Item]) == "" {
				p.spotLabels[place.Item] = place.Name
			}
			if len(p.ancestry[place.Item]) == 0 {
				p.ancestry[place.Item] = place.Within
			}
			if _, ok := p.spotPoints[place.Item]; !ok {
				p.spotPoints[place.Item] = atlasPoint{place.Lat, place.Lon}
			}
			if p.spotKinds[place.Item] == "" {
				for _, kind := range place.Kinds {
					p.spotKinds[place.Item] = betterKind(p.spotKinds[place.Item], kinds()[kind])
				}
			}
		}
		return nil
	}, func(t shotin.Title) error {
		known := rows[t.IMDBID]
		// A title with several IMDB ids is listed under the one it goes by.
		id := cmp.Or(p.same[t.IMDBID], t.IMDBID)
		for _, i := range known {
			if film := p.films[i].film; p.animated[film] && !p.mixed[film] {
				tally.animated++
				return nil
			}
		}
		best := map[string]shotin.Backing{}
		var spots []string
		for i, si := range t.Sources {
			spot := head.Places[head.Sources[si].Place].Item
			if was, ok := best[spot]; !ok {
				spots = append(spots, spot)
				best[spot] = t.BackingOf(i)
			} else {
				best[spot] = min(was, t.BackingOf(i))
			}
		}
		for _, spot := range spots {
			covered := false
			for _, i := range known {
				row := p.films[i]
				key := pairKey(row.film, row.spot)
				if row.spot == spot && best[spot] != shotin.Elsewhere {
					delete(p.countryOnly, key)
				}
				if drops[key] == DropSet && best[spot] != shotin.Elsewhere && placeIn(spot, p.ancestry[spot], []string{row.spot}) {
					delete(drops, key)
					tally.confirmed++
				}
				if drops[key] == "" && !placeIn(row.spot, p.ancestry[row.spot], a.wrong[t.IMDBID]) &&
					placeIn(row.spot, p.ancestry[row.spot], []string{spot}) {
					covered = true
				}
			}
			if covered {
				tally.known++
				continue
			}
			tally.pairs++
			p.films = append(p.films, pulledFilm{film: id, spot: spot, imdbID: id, links: t.Links,
				doubt: backingDoubt(best[spot])})
		}
		p.filmLabels[id] = t.Name
		if t.Year != 0 {
			p.released[id] = t.Year
		}
		return nil
	})
	if err != nil {
		return tally, fmt.Errorf("shot-in categories: %w", err)
	}
	return tally, nil
}

// backingDoubt returns the doubt a category's place carries, empty when the
// title's article backs it.
func backingDoubt(b shotin.Backing) string {
	switch b {
	case shotin.Silent:
		return DropCategory
	case shotin.Elsewhere:
		return DropElsewhere
	}
	return ""
}
