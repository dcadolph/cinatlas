package wikidata

import (
	"regexp"
	"slices"
)

var (
	// titleIDPattern matches what is an IMDB title id and nothing else.
	titleIDPattern = regexp.MustCompile(`^tt\d+$`)
	// insideIDPattern finds IMDB title ids inside a longer text.
	insideIDPattern = regexp.MustCompile(`\btt\d{7,}\b`)
)

// titleID returns the IMDB title id a recorded value stands for. Wikidata's
// field also holds companies, events, and addresses copied with extra text: an
// address naming exactly one title stands for it, and anything else is no film
// or series and gives "".
func titleID(recorded string) string {
	if titleIDPattern.MatchString(recorded) {
		return recorded
	}
	found := insideIDPattern.FindAllString(recorded, -1)
	slices.Sort(found)
	if found = slices.Compact(found); len(found) == 1 {
		return found[0]
	}
	return ""
}

// cleanIDs gives every title in a saved copy the id titleID reads from it. One
// with none is left out, and one whose title is already listed joins it.
func (d *atlasData) cleanIDs() {
	odd := map[string]string{}
	at := make(map[string]int, len(d.Films))
	for i, f := range d.Films {
		if id := titleID(f.IMDBID); id != f.IMDBID {
			odd[f.IMDBID] = id
			continue
		}
		at[f.IMDBID] = i
	}
	if len(odd) == 0 {
		return
	}
	// known holds the pairs a title had before an odd one joined it, which keep
	// their own standing.
	known := map[atlasDrop]bool{}
	for i, f := range d.Films {
		id, isOdd := odd[f.IMDBID]
		if !isOdd || id == "" {
			continue
		}
		to, listed := at[id]
		if !listed {
			d.Films[i].IMDBID, at[id] = id, i
			continue
		}
		for _, spot := range f.Spots {
			if slices.Contains(d.Films[to].Spots, spot) {
				known[atlasDrop{IMDBID: id, Spot: spot}] = true
				continue
			}
			d.Films[to].Spots = append(slices.Clone(d.Films[to].Spots), spot)
		}
	}
	d.Films = slices.DeleteFunc(d.Films, func(f atlasFilm) bool { _, isOdd := odd[f.IMDBID]; return isOdd })
	rename := func(drops []atlasDrop) []atlasDrop {
		return slices.DeleteFunc(drops, func(p atlasDrop) bool {
			id, isOdd := odd[p.IMDBID]
			return isOdd && (id == "" || known[atlasDrop{IMDBID: id, Spot: p.Spot}])
		})
	}
	d.Unconfirmed, d.Dropped = rename(d.Unconfirmed), rename(d.Dropped)
	for _, drops := range [][]atlasDrop{d.Unconfirmed, d.Dropped} {
		for i, p := range drops {
			if id, isOdd := odd[p.IMDBID]; isOdd {
				drops[i].IMDBID = id
			}
		}
	}
}
