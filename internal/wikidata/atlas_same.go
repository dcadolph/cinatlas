package wikidata

import (
	"slices"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/sameplace"
)

// mergeSame moves everything at a spot that is a second record of one place to
// the record that stays. A title at both counts once, and is in doubt only when
// both records leave it so. The place lies within all that either record says.
// A copy already merged comes out unchanged.
func (d *atlasData) mergeSame(pairs []sameplace.Pair) {
	spotOf := make(map[string]int32, len(d.Spots))
	for i, s := range d.Spots {
		if len(s.Within) > 0 {
			spotOf[s.Within[0]] = int32(i) //nolint:gosec // Far below the limit.
		}
	}
	for _, p := range pairs {
		for i, s := range d.Spots {
			if at := slices.Index(s.Within, p.Goes); at > 0 {
				within := slices.Clone(s.Within)
				within[at] = p.Stays
				d.Spots[i].Within = spotWithin(within[0], within[1:])
			}
		}
		from, ok := spotOf[p.Goes]
		if !ok {
			continue
		}
		gone := d.Spots[from]
		to, ok := spotOf[p.Stays]
		if !ok {
			// The spot itself becomes the record that stays.
			at := atlasPoint{p.Lat, p.Lon}
			d.Spots[from] = atlasSpot{Label: p.Name, Within: spotWithin(p.Stays, gone.Within[1:]), At: &at, Kind: gone.Kind}
			spotOf[p.Stays] = from
			continue
		}
		stays := &d.Spots[to]
		stays.Within = spotWithin(p.Stays, append(slices.Clone(stays.Within[1:]), gone.Within[1:]...))
		if stays.At == nil {
			stays.At = gone.At
		}
		stays.Kind = betterKind(stays.Kind, gone.Kind)
		d.moveSpot(from, to)
		// Nothing points at the spot now, so it has no name and no page.
		d.Spots[from] = atlasSpot{}
	}
}

// townKinds lists the kinds of spot that can stand in for a home.
var townKinds = []string{"city", "town", "municipality", "village"}

// hideHomes moves everything at a private home to its town, so that no page
// names or pins the home. The town keeps its own point and lies only within what
// it did before, since a home's district is narrower than the town. A spot named
// by a street address nobody has checked goes to the town it lies in, and loses
// its name and point when the atlas has none.
func (d *atlasData) hideHomes(homes []sameplace.Pair) {
	town := make(map[string]sameplace.Pair, len(homes))
	for _, p := range homes {
		town[p.Goes] = p
	}
	spotOf := make(map[string]int32, len(d.Spots))
	for i, s := range d.Spots {
		if len(s.Within) > 0 {
			spotOf[s.Within[0]] = int32(i) //nolint:gosec // Far below the limit.
		}
	}
	for i := range d.Spots {
		s := d.Spots[i]
		if len(s.Within) == 0 {
			continue
		}
		from := int32(i) //nolint:gosec // Far below the limit.
		p, listed := town[s.Within[0]]
		if !listed && !sameplace.HomeAddress(s.Within[0], s.Label) {
			if slices.ContainsFunc(s.Within, func(id string) bool { return town[id].Goes != "" }) {
				d.Spots[i].Within = slices.DeleteFunc(slices.Clone(s.Within), func(id string) bool { return town[id].Goes != "" })
			}
			continue
		}
		to, ok := spotOf[p.Stays]
		if !listed {
			for _, id := range s.Within[1:] {
				if to, ok = spotOf[id]; ok && slices.Contains(townKinds, d.Spots[to].Kind) {
					break
				}
				ok = false
			}
		}
		switch {
		case ok:
			d.moveSpot(from, to)
			d.Spots[i] = atlasSpot{}
		case listed:
			at := atlasPoint{p.Lat, p.Lon}
			d.Spots[i] = atlasSpot{Label: p.Name, Within: spotWithin(p.Stays, s.Within[1:]), At: &at, Kind: "town"}
			spotOf[p.Stays] = from
		default:
			d.Spots[i] = atlasSpot{Within: s.Within}
		}
	}
}

// moveSpot moves the titles, doubts, and drops at one spot to another.
func (d *atlasData) moveSpot(from, to int32) {
	const atFrom, atTo = 1, 2
	has := map[string]int{}
	for i, f := range d.Films {
		if slices.Contains(f.Spots, to) {
			has[f.IMDBID] |= atTo
		}
		at := slices.Index(f.Spots, from)
		if at < 0 {
			continue
		}
		has[f.IMDBID] |= atFrom
		spots := slices.Clone(f.Spots)
		if has[f.IMDBID]&atTo != 0 {
			spots = slices.Delete(spots, at, at+1)
		} else {
			spots[at] = to
		}
		d.Films[i].Spots = spots
	}
	unsure := map[string]int{}
	for _, u := range d.Unconfirmed {
		switch u.Spot {
		case from:
			unsure[u.IMDBID] |= atFrom
		case to:
			unsure[u.IMDBID] |= atTo
		}
	}
	mildest := map[string]int{}
	for _, u := range d.Unconfirmed {
		if u.Spot != from && u.Spot != to {
			continue
		}
		why := slices.Index(doubts, u.Why)
		if was, ok := mildest[u.IMDBID]; !ok || why < was {
			mildest[u.IMDBID] = why
		}
	}
	seen := map[string]bool{}
	d.Unconfirmed = slices.DeleteFunc(d.Unconfirmed, func(u atlasDrop) bool {
		if u.Spot != from && u.Spot != to {
			return false
		}
		if has[u.IMDBID] != unsure[u.IMDBID] || seen[u.IMDBID] || slices.Index(doubts, u.Why) != mildest[u.IMDBID] {
			return true
		}
		seen[u.IMDBID] = true
		return false
	})
	for i, u := range d.Unconfirmed {
		if u.Spot == from {
			d.Unconfirmed[i].Spot = to
		}
	}
	dropped := map[atlasDrop]bool{}
	for _, drop := range d.Dropped {
		dropped[drop] = true
	}
	d.Dropped = slices.DeleteFunc(d.Dropped, func(drop atlasDrop) bool {
		return drop.Spot == from && dropped[atlasDrop{IMDBID: drop.IMDBID, Spot: to, Why: drop.Why}]
	})
	for i, drop := range d.Dropped {
		if drop.Spot == from {
			d.Dropped[i].Spot = to
		}
	}
}

// addSame leads the addresses, the names, and the item of each record that goes
// to the page of the record that stays. An address another place has stays its.
func (b *addressBook) addSame(pairs []sameplace.Pair) {
	for _, p := range pairs {
		at, ok := b.byItem[p.Stays]
		if !ok {
			continue
		}
		b.byItem[p.Goes] = at
		slugs := slices.Clone(p.Slugs)
		for _, name := range p.Names {
			slugs = append(slugs, fold.Slug(name))
		}
		for _, slug := range slugs {
			if _, taken := b.bySlug[slug]; !taken {
				b.bySlug[slug] = at
			}
		}
	}
}
