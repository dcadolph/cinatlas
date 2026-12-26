package web

import (
	"cmp"
	"context"
	"encoding/json"
	"html/template"
	"slices"
	"sort"
	"time"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// nestWait bounds the lookup of how a title's places sit inside one another.
// Without it the page lists them flat.
const nestWait = 4 * time.Second

// PlaceNester says how places sit inside one another.
type PlaceNester interface {
	// Nest returns which of the items hold others of them, and which are
	// cities or towns.
	Nest(ctx context.Context, items []string) (wikidata.Nest, error)
}

// UsePlaceNester groups a title's places by the city or country that holds
// them. Without it they are listed flat.
func (s *Server) UsePlaceNester(n PlaceNester) {
	s.nester = n
}

// nestPlaces records on a title's places which hold which and which are
// cities or towns. It reports whether a failed source left that out.
func (s *Server) nestPlaces(ctx context.Context, m *model.Movie) bool {
	var items []string
	for _, l := range m.Locations {
		if l.Item != "" {
			items = append(items, l.Item)
		}
	}
	if s.nester == nil || len(items) < 2 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, nestWait)
	defer cancel()
	nest, err := s.nester.Nest(ctx, items)
	if err != nil {
		s.log.Warn("place nesting failed", "imdbId", m.IMDBID, "err", err)
		return true
	}
	// The places are shared with every other reader of the title.
	m.Locations = slices.Clone(m.Locations)
	for i := range m.Locations {
		l := &m.Locations[i]
		l.Within, l.City, l.Town = nest.Within[l.Item], nest.Cities[l.Item], nest.Towns[l.Item]
	}
	return false
}

// placeGroup is a filming place and the title's places inside it.
type placeGroup struct {
	model.Location
	// Inside lists the places this one holds, none of them inside another.
	Inside []*placeGroup
}

// size counts the places the group holds at any depth.
func (g *placeGroup) size() int {
	n := len(g.Inside)
	for _, in := range g.Inside {
		n += in.size()
	}
	return n
}

// groupPlaces puts each place under the smallest other one that holds it.
// Groups lead, largest first, and the rest keep their order.
func groupPlaces(places []model.Location) []*placeGroup {
	all := make([]*placeGroup, len(places))
	byItem := make(map[string]*placeGroup, len(places))
	for i, l := range places {
		all[i] = &placeGroup{Location: l}
		if l.Item != "" && byItem[l.Item] == nil {
			byItem[l.Item] = all[i]
		}
	}
	var top []*placeGroup
	for _, g := range all {
		// A holder sits inside everything that holds it, so the smallest is
		// the one with the most around it. Two places recorded as inside each
		// other have equal counts, and neither takes the other.
		var under *placeGroup
		for _, item := range g.Within {
			h := byItem[item]
			if h == nil || h == g || len(h.Within) >= len(g.Within) {
				continue
			}
			if under == nil || len(h.Within) > len(under.Within) {
				under = h
			}
		}
		if under == nil {
			top = append(top, g)
		} else {
			under.Inside = append(under.Inside, g)
		}
	}
	for _, g := range all {
		sortGroups(g.Inside)
	}
	sortGroups(top)
	return top
}

// sortGroups puts the groups that hold the most first.
func sortGroups(groups []*placeGroup) {
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].size() > groups[j].size() })
}

// filmedNames names each place a title was filmed once, the best backed first.
// Places the filming section of its article names lead, in the order it names
// them, a place that holds one of them counting as named with it. Those two
// sources record come next, then the rest. Within each of these two come the
// ones a reader would name first: cities by how many of the title's places they hold, then
// towns, then spots in none of these, then the rest, then states and
// countries. A state or country that holds another of the places is left out,
// since that place says more, and so is a country that only paid for the
// title. Places that may be only the story's are named only when nothing else
// is known, and those only a category or a bare country record gives never are.
func filmedNames(m *model.Movie) []string {
	if names := rankedNames(m.Locations, false); len(names) > 0 {
		return names
	}
	return rankedNames(m.Locations, true)
}

// rankedNames names rankedPlaces.
func rankedNames(places []model.Location, unconfirmed bool) []string {
	ranked := rankedPlaces(places, unconfirmed)
	names := make([]string, len(ranked))
	for i, l := range ranked {
		names[i] = l.Name
	}
	return names
}

// rankedPlaces is filmedNames over the confirmed places, or over the
// unconfirmed ones, as the places themselves.
func rankedPlaces(places []model.Location, unconfirmed bool) []model.Location {
	places = namedWithin(places)
	holds := map[string]int{}
	settled := map[string]bool{}
	for _, l := range places {
		if l.CategoryOnly || l.CountryOnly || l.Unconfirmed != unconfirmed {
			continue
		}
		for _, item := range l.Within {
			holds[item]++
		}
		if l.Item != "" && (l.City || l.Town) && !l.Wide {
			settled[l.Item] = true
		}
	}
	named := map[string]bool{}
	for _, l := range places {
		if settled[l.Item] && l.Grounds() == model.GroundsArticle {
			named[l.Item] = true
		}
	}
	type ranked struct {
		place      model.Location
		tier, held int
	}
	var out []ranked
	seen := map[string]bool{}
	for _, l := range places {
		if seen[l.Name] || l.Source == "country" || l.CategoryOnly || l.CountryOnly ||
			l.Unconfirmed != unconfirmed || l.Wide && holds[l.Item] > 0 {
			continue
		}
		seen[l.Name] = true
		r := ranked{place: l, held: holds[l.Item]}
		switch {
		case l.Wide:
			r.tier = 4
		case l.Grounds() == model.GroundsArticle:
			if slices.ContainsFunc(l.Within, func(item string) bool { return named[item] }) {
				r.tier = 3
			}
		case slices.ContainsFunc(l.Within, func(item string) bool { return settled[item] }):
			r.tier = 3
		case l.City:
			r.tier = 0
		case l.Town:
			r.tier = 1
		default:
			r.tier = 2
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.place.Grounds(), b.place.Grounds()), cmp.Compare(a.tier, b.tier),
			cmp.Compare(a.place.Article, b.place.Article), cmp.Compare(b.held, a.held))
	})
	sorted := make([]model.Location, len(out))
	for i, r := range out {
		sorted[i] = r.place
	}
	return sorted
}

// namedWithin returns places with each that holds one the article's filming
// section names marked as named there too, where the first of them is.
func namedWithin(places []model.Location) []model.Location {
	first := map[string]int{}
	for _, l := range places {
		if l.Article == 0 || l.Unconfirmed || l.CategoryOnly || l.CountryOnly {
			continue
		}
		for _, item := range l.Within {
			if at := first[item]; at == 0 || l.Article < at {
				first[item] = l.Article
			}
		}
	}
	out := slices.Clone(places)
	for i, l := range out {
		if at := first[l.Item]; l.Item != "" && at > 0 && (l.Article == 0 || at < l.Article) {
			out[i].Article = at
		}
	}
	return out
}

// leadFirst returns a title's places in filmedNames order, with those it
// leaves out last.
func leadFirst(m *model.Movie) []model.Location {
	at := map[string]int{}
	for i, name := range filmedNames(m) {
		at[name] = i + 1
	}
	rank := func(l model.Location) int {
		if i := at[l.Name]; i > 0 {
			return i
		}
		return len(at) + 1
	}
	out := slices.Clone(m.Locations)
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// verdict is the one line that answers where a title was filmed, empty when
// no confirmed place is on record.
type verdict struct {
	// Story names the place on screen, set only for a stand-in marked to lead.
	Story string
	// Shot names the real places, as a sentence lists them.
	Shot string
	// Weak reports that one source alone records each of the real places.
	Weak bool
}

// titleVerdict returns a title's verdict.
func titleVerdict(m *model.Movie) verdict {
	if lead, ok := m.Lead(); ok {
		var names []string
		for _, st := range lead.Shots {
			names = append(names, st.Shot.Name)
		}
		return verdict{Story: lead.Story, Shot: listNames(firstNames(names))}
	}
	places := rankedPlaces(m.Locations, false)
	if len(places) == 0 {
		return verdict{}
	}
	return verdict{Shot: listNames(firstNames(rankedNames(m.Locations, false))),
		Weak: places[0].Grounds() == model.GroundsOne}
}

// pinsJS returns pins as JSON for a script block.
func (s *Server) pinsJS(pins []globePin) template.JS {
	raw, err := json.Marshal(pins)
	if err != nil {
		s.log.Error("pin marshal failed", "err", err)
		return "[]"
	}
	// Safe as trusted JS: json.Marshal output of typed data, with HTML
	// characters escaped by encoding/json.
	return template.JS(raw)
}
