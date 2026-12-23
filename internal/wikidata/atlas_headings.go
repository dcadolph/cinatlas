package wikidata

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// headingWords gives by item the words in parentheses for places whose own
// records do not tell them from another of the same heading: the town a
// church stands in when the atlas has no name for it, or what the place is.
// An empty entry keeps the place plain.
var headingWords = map[string]string{
	"Q22001022": "", "Q3501089": "all eight studios", // Elstree Studios.
	"Q7473516":  "the 23 wards",                    // Tokyo.
	"Q33317398": "Sudice", "Q38090595": "Radomyšl", // Church of Saint John the Baptist.
	"Q6670230": "London", "Q7587016": "Coventry", // The Charterhouse.
	"Q746063":  "Tivoli",            // Villa d'Este.
	"Q1032842": "station",           // Canary Wharf, whose district is in London too.
	"Q15878":   "historical region", // Normandy, which takes in Jersey and Guernsey.
}

// movedSpots maps a filming spot recorded by mistake to the place the titles
// were shot at. Dog (2022) was shot in today's Valencia, not at the old
// settlement of the name beside it.
var movedSpots = map[string]string{"Q7018101": "Q1319893"}

// tellApart gives every place its own heading and address where words can do
// that. The entries come in the order markOwners leaves. Of two places inside
// one another, the wider says what it is. Of two apart, the lesser says where
// it is, or what it is when no known place tells them apart. Single things all
// say their town. A place that would live at a plain address another place owns
// says what it is there.
func tellApart(entries []addressEntry, spots []atlasSpot) {
	groups := map[string][]int{}
	for i, e := range entries {
		groups[e.Slug] = append(groups[e.Slug], i)
	}
	spotOf := make(map[string]int, len(spots))
	for i, s := range spots {
		if len(s.Within) > 0 {
			spotOf[s.Within[0]] = i
		}
	}
	for _, at := range groups {
		group := make([]addressEntry, len(at))
		for i, j := range at {
			group[i] = entries[j]
		}
		plain := plainHeading(group)
		words := headingPlaces(group, plain, spots, spotOf)
		said := map[string]bool{group[plain].Kind: true}
		for i, j := range at {
			e := &entries[j]
			lost := e.Slug == e.plain && !e.owner
			switch {
			case words[i] != "":
				e.Where = words[i]
				e.say(e.Where)
			case i == plain && !lost:
			case i == plain && e.Kind == countryKind:
				e.Slug += "-" + e.Kind
			case e.Kind != "" && (i == plain || !said[e.Kind]):
				said[e.Kind] = true
				e.say(e.Kind)
			case lost:
				e.Slug += "-" + strings.ToLower(e.Item)
			}
		}
	}
}

// headingPlaces returns for each place of a group the words that say where it
// is, empty for one that says what it is or nothing. The place at plain says
// where it is only when the whole group is single things in towns of their own.
func headingPlaces(group []addressEntry, plain int, spots []atlasSpot, spotOf map[string]int) []string {
	words := make([]string, len(group))
	if len(group) == 1 {
		return words
	}
	every := true
	for i, e := range group {
		word, byHand := headingWords[e.Item]
		if !byHand {
			word = whereIn(e, group, spots, spotOf)
		}
		words[i] = word
		every = every && word != "" && oneThing(e.Kind)
	}
	if _, byHand := headingWords[group[plain].Item]; !every && !byHand {
		words[plain] = ""
	}
	return words
}

// whereIn returns the name of the town a place lies in, else of the smallest
// area, that holds no other place of its group. It is empty when the atlas
// knows none, and for a place inside another of the group or around one.
func whereIn(e addressEntry, group []addressEntry, spots []atlasSpot, spotOf map[string]int) string {
	if slices.ContainsFunc(group, func(o addressEntry) bool { return e.inside(o) || o.inside(e) }) {
		return ""
	}
	var best atlasSpot
	for _, item := range e.within {
		at, ok := spotOf[item]
		if !ok || slices.ContainsFunc(group, func(o addressEntry) bool {
			return o.Item != e.Item && slices.Contains(o.within, item)
		}) {
			continue
		}
		s := spots[at]
		if s.Label == "" || s.Label == e.Region || fold.Slug(s.Label) == e.plain ||
			s.Kind == countryKind || s.Kind == "historical region" || kindRank[s.Kind] == 0 {
			continue
		}
		if best.Label == "" || compareWhere(s, best) < 0 {
			best = s
		}
	}
	return best.Label
}

// compareWhere orders the places that could say where another is: a city, a
// town, a municipality, then the area inside the most others.
func compareWhere(a, b atlasSpot) int {
	town := func(s atlasSpot) int {
		if s.Kind == cityKind || s.Kind == "town" || s.Kind == "municipality" {
			return kindRank[s.Kind]
		}
		return len(kindRank) + 1
	}
	return cmp.Or(cmp.Compare(town(a), town(b)), cmp.Compare(len(b.Within), len(a.Within)),
		cmp.Compare(itemNumber(a.Within[0]), itemNumber(b.Within[0])))
}

// foldBare takes out every place with no description inside another of its
// name, since its page would tell a visitor nothing. It returns the rest and
// the place each one's address leads to instead. The entries come in the order
// of compareOwners.
func foldBare(entries []addressEntry) ([]addressEntry, map[string]string) {
	into := map[string]string{}
	named := map[string][]addressEntry{}
	for _, e := range entries {
		if !e.bare {
			named[e.plain] = append(named[e.plain], e)
		}
	}
	kept := slices.DeleteFunc(entries, func(e addressEntry) bool {
		at := slices.IndexFunc(named[e.plain], e.inside)
		if !e.bare || at < 0 {
			return false
		}
		into[e.Item] = named[e.plain][at].Item
		return true
	})
	return kept, into
}

// insideNamesake returns the items of the spots inside another of their name.
func (d *atlasData) insideNamesake() []string {
	names := make(map[string]string, len(d.Spots))
	for _, s := range d.Spots {
		if len(s.Within) > 0 && s.Label != "" {
			names[s.Within[0]] = fold.Slug(s.Label)
		}
	}
	var out []string
	for _, s := range d.Spots {
		if len(s.Within) == 0 || s.Label == "" {
			continue
		}
		if name := names[s.Within[0]]; slices.ContainsFunc(s.Within[1:], func(o string) bool { return names[o] == name }) {
			out = append(out, s.Within[0])
		}
	}
	return out
}

// markBare marks the spots inside another of their name that Wikidata does
// not describe in English. When the lookup fails, the marks of the copy in use
// stay.
func (a *Atlas) markBare(ctx context.Context, data *atlasData) error {
	items := data.insideNamesake()
	if len(items) == 0 {
		return nil
	}
	bare := map[string]bool{}
	rows, err := a.lookupRows(ctx, `SELECT ?item WHERE {
  VALUES ?item { wd:`+strings.Join(items, " wd:")+` }
  FILTER NOT EXISTS { ?item schema:description ?about . FILTER(LANG(?about) = "en") }
}`)
	if last := a.loaded(); err != nil && last != nil {
		for _, s := range last.Spots {
			if s.Bare {
				bare[s.Within[0]] = true
			}
		}
	}
	for _, row := range rows {
		bare[itemID(row["item"])] = true
	}
	for i, s := range data.Spots {
		data.Spots[i].Bare = len(s.Within) > 0 && bare[s.Within[0]]
	}
	if err != nil {
		return fmt.Errorf("descriptions: %w", err)
	}
	return nil
}
