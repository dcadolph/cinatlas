package standins

import (
	"cmp"
	"slices"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// Double is one place that played another, with every title that proves it.
type Double struct {
	// Shot is the place the camera was at.
	Shot Place `json:"shot"`
	// Story is the place it played.
	Story Place `json:"story"`
	// KM is the great-circle distance between the two.
	KM float64 `json:"km"`
	// Titles lists the titles that made the swap, most voted first.
	Titles []Entry `json:"titles"`
}

// at returns the pairs shot at the named place, or with reverse, the pairs
// whose story is set there.
func (s *Set) at(name string, reverse bool) []Pair {
	items := s.Find(name)
	if len(items) == 0 {
		return nil
	}
	if reverse {
		return s.StoryAt(items...)
	}
	return s.ShotAt(items...)
}

// Count returns how many proven pairs the named place has: as the filming
// place, or with reverse, as the story's.
func (s *Set) Count(name string, reverse bool) int {
	return len(s.at(name, reverse))
}

// Doubles returns what the named place has pretended to be, or with reverse,
// what has pretended to be it. The double with the most voted title comes
// first.
func (s *Set) Doubles(name string, reverse bool) []Double {
	return grouped(s.at(name, reverse))
}

// greatPerPlace is the most of the great stand-ins one place shows up in on
// either side.
const greatPerPlace = 2

// greatKM is how far apart the two places of a great stand-in are at least.
const greatKM = 100

// weight ranks a stand-in by fame: its titles' votes, counted again for each
// title, so a place that made the same swap twice leads one that did it once.
func (d Double) weight() int {
	votes := 0
	for _, t := range d.Titles {
		votes += t.Votes
	}
	return votes * len(d.Titles)
}

// Great returns up to n stand-ins from every place at least greatKM apart,
// the best known first, with no place on more than greatPerPlace of them and no
// title leading two.
func (s *Set) Great(n int) []Double {
	var out []Double
	shot, story, led := map[string]int{}, map[string]int{}, map[string]bool{}
	all := grouped(s.pairs)
	slices.SortStableFunc(all, func(a, b Double) int { return cmp.Compare(b.weight(), a.weight()) })
	for _, d := range all {
		if len(out) == n {
			break
		}
		lead := d.Titles[0].IMDBID
		if d.KM < greatKM || shot[d.Shot.Item] == greatPerPlace || story[d.Story.Item] == greatPerPlace || led[lead] {
			continue
		}
		shot[d.Shot.Item]++
		story[d.Story.Item]++
		led[lead] = true
		out = append(out, d)
	}
	return out
}

// grouped joins the pairs of the same two places, in the order each first
// comes.
func grouped(pairs []Pair) []Double {
	var out []Double
	index := map[[2]string]int{}
	for _, p := range pairs {
		key := [2]string{p.Shot, p.Story}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, Double{Shot: p.ShotPlace, Story: p.StoryPlace, KM: p.KM})
		}
		out[i].Titles = append(out[i].Titles, p.Entry)
	}
	return out
}

// Unproven returns the stands recorded for the named place without the films
// whose proven pair there says the same thing. Reverse reads as it does in
// Doubles. A stand left with no films drops out.
func (s *Set) Unproven(stands []wikidata.Stand, name string, reverse bool) []wikidata.Stand {
	proven := map[string][]Place{}
	for _, p := range s.at(name, reverse) {
		far := p.StoryPlace
		if reverse {
			far = p.ShotPlace
		}
		proven[p.IMDBID] = append(proven[p.IMDBID], far)
	}
	var out []wikidata.Stand
	for _, st := range stands {
		label := st.Played
		if reverse {
			label = st.Shot
		}
		items := s.Find(label)
		films := slices.DeleteFunc(slices.Clone(st.Films), func(f wikidata.Film) bool {
			return slices.ContainsFunc(proven[f.IMDBID], func(far Place) bool {
				return far.in(items) || slices.ContainsFunc(items, func(item string) bool {
					return s.places[item].in([]string{far.Item})
				})
			})
		})
		if len(films) > 0 {
			st.Films = films
			out = append(out, st)
		}
	}
	return out
}

// Attach gives a title its proven stand-ins, and adds to its filming places
// any that a stand-in was shot at and the list lacks. The title's own list is
// copied before it changes, since answers are shared between readers.
func (s *Set) Attach(movie *model.Movie) {
	pairs := s.For(movie.IMDBID)
	movie.StandIns = nil
	if len(pairs) == 0 {
		return
	}
	// A story's city leads over the state or country around it.
	slices.SortStableFunc(pairs, func(a, b Pair) int {
		return cmp.Or(cmp.Compare(len(b.StoryPlace.Within), len(a.StoryPlace.Within)), cmp.Compare(b.KM, a.KM))
	})
	movie.Locations = slices.Clone(movie.Locations)
	for _, p := range pairs {
		shot := model.ResolvedLocation(p.ShotPlace.Name, "wikipedia", p.ShotPlace.Lat, p.ShotPlace.Lon)
		shot.Item, shot.SourceURL = p.Shot, p.Article
		at := slices.IndexFunc(movie.Locations, p.ShotPlace.is)
		switch {
		case at < 0:
			movie.Locations = append(movie.Locations, shot)
		case movie.Locations[at].Resolved:
			shot = movie.Locations[at]
		default:
			shot.Name = movie.Locations[at].Name
			movie.Locations[at] = shot
		}
		played := model.ResolvedLocation(p.StoryPlace.Name, "wikipedia", p.StoryPlace.Lat, p.StoryPlace.Lon)
		played.Item = p.Story
		movie.StandIns = append(movie.StandIns, model.StandIn{Shot: shot, Played: played, KM: p.KM, Article: p.Article, Leads: p.Leads})
	}
}

// is reports whether loc names this place, by item id or by any of its names.
func (p Place) is(loc model.Location) bool {
	if loc.Item != "" {
		return loc.Item == p.Item
	}
	key := fold.Name(loc.Name)
	return key == fold.Name(p.Name) || slices.ContainsFunc(p.Aliases, func(alias string) bool {
		return fold.Name(alias) == key
	})
}
