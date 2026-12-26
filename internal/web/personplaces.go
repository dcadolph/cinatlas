package web

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// maxPersonPlaces caps the places a person's page lists.
	maxPersonPlaces = 8
	// maxPersonPlaceTitles caps the titles each of those places names.
	maxPersonPlaceTitles = 3
	// noPersonPlaces is said of someone none of whose titles has a place.
	noPersonPlaces = "No filming places recorded yet for the titles they worked on."
)

// TitlePlacer finds the places titles were shot at.
type TitlePlacer interface {
	// PlacesOf returns the places of the titles with any of the IMDB ids, taken
	// as one title, and false while no places are loaded.
	PlacesOf(imdbIDs ...string) ([]wikidata.TitlePlace, bool)
}

// UseTitlePlacer sets where a person's page finds the places of their titles.
// Without it the page says nothing of places.
func (s *Server) UseTitlePlacer(p TitlePlacer) {
	s.titlePlaces = p
}

// TitleKeeper tells which IMDB id a title with several goes by.
type TitleKeeper interface {
	// KeptID returns the id the title goes by, the one given for most.
	KeptID(imdbID string) string
}

// UseTitleKeeper sets where an address by IMDB id finds the id its title goes
// by.
func (s *Server) UseTitleKeeper(k TitleKeeper) {
	s.titleIDs = k
}

// workCard is one title on a person's page.
type workCard struct {
	model.Credit
	// Place is the title's main place, nil when none is recorded.
	Place *placeLink
	// MorePlaces is how many more places the title was shot at, a studio and
	// its city counting once.
	MorePlaces int
}

// placeTally is one place a person's titles were shot at.
type placeTally struct {
	wikidata.TitlePlace
	// Count is how many of the titles were shot there.
	Count int
	// Titles names the best known of them.
	Titles []string
}

// NamesLine lists the named titles as a sentence does, saying how many more there are.
func (t placeTally) NamesLine() string {
	names := t.Titles
	if more := t.Count - len(names); more > 0 {
		names = append(slices.Clone(names), model.FormatCount(more)+" more")
	}
	return listNames(names)
}

// personPlaces is where a person's titles were shot. It never says the person
// was there, which no record tells.
type personPlaces struct {
	// Did says what they did in the titles looked at, such as "directed".
	Did string
	// Counted is how many titles were looked at, and Placed how many of them
	// have a place.
	Counted, Placed int
	// Countries is how many countries the places are in.
	Countries int
	// Places lists every place, the one with the most titles first.
	Places []placeTally
}

// actedOrDirected reports whether a credit is for acting in or directing a
// title, the ones a person's places are counted from.
func actedOrDirected(c model.Credit) bool { return c.Acted || c.Directed }

// workedOn reports whether a credit is for any work on a title.
func workedOn(c model.Credit) bool { return c.Worked }

// personPlacesOf counts the places of the titles they acted in or directed, or
// of all they worked on when none of those has a place. Credits come most
// famous first. PlacesOf gives one credit's places.
func personPlacesOf(credits []model.Credit, placesOf func(model.Credit) []wikidata.TitlePlace) personPlaces {
	out := countPlaces(credits, actedOrDirected, placesOf)
	if out.Placed == 0 {
		out = countPlaces(credits, workedOn, placesOf)
		out.Did = "worked on"
		return out
	}
	acted := slices.ContainsFunc(credits, func(c model.Credit) bool { return c.Acted })
	directed := slices.ContainsFunc(credits, func(c model.Credit) bool { return c.Directed })
	switch {
	case acted && directed:
		out.Did = "acted in or directed"
	case acted:
		out.Did = "acted in"
	default:
		out.Did = "directed"
	}
	return out
}

// countPlaces counts the places of the credits that counts picks.
func countPlaces(credits []model.Credit, counts func(model.Credit) bool,
	placesOf func(model.Credit) []wikidata.TitlePlace) personPlaces {
	var out personPlaces
	at := map[string]int{}
	countries := map[string]bool{}
	for _, c := range credits {
		if !counts(c) {
			continue
		}
		out.Counted++
		places := placesOf(c)
		if len(places) > 0 {
			out.Placed++
		}
		for _, p := range places {
			if !p.Smallest {
				continue
			}
			i, seen := at[p.Item]
			if !seen {
				i = len(out.Places)
				at[p.Item] = i
				out.Places = append(out.Places, placeTally{TitlePlace: p})
			}
			t := &out.Places[i]
			t.Count++
			if len(t.Titles) < maxPersonPlaceTitles {
				t.Titles = append(t.Titles, c.Title)
			}
			if p.Country != "" {
				countries[p.Country] = true
			}
		}
	}
	out.Countries = len(countries)
	slices.SortStableFunc(out.Places, func(a, b placeTally) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.Films, a.Films), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// Line says in one sentence how many of the titles have a place and how many
// places there are, leaving out what is zero.
func (p personPlaces) Line() string {
	if p.Placed == 0 {
		return noPersonPlaces
	}
	titles, have := model.FormatCount(p.Placed)+" of the "+model.FormatCount(p.Counted)+" titles", "have"
	if p.Counted == 1 {
		titles = "The one title"
	}
	if p.Placed == 1 {
		have = "has"
	}
	line := fmt.Sprintf("%s they %s %s a recorded filming place, across %s",
		titles, p.Did, have, countNoun(len(p.Places), "place", "places"))
	if p.Countries > 0 {
		line += " in " + countNoun(p.Countries, "country", "countries")
	}
	return line + "."
}

// Most lists the places with the most titles, or none when no place has two.
func (p personPlaces) Most() []placeTally {
	if len(p.Places) == 0 || p.Places[0].Count < 2 {
		return nil
	}
	return p.Places[:min(len(p.Places), maxPersonPlaces)]
}

// Description is the page's one line for search engines and shared links.
func (p personPlaces) Description() string {
	line := p.Line()
	if p.Placed == 0 {
		return line
	}
	most := p.Places[0].Count > 1
	var names []string
	for _, t := range p.Places[:min(len(p.Places), describeNames)] {
		if !most || t.Count > 1 {
			// Its label alone, since a state after a comma reads as one more place.
			names = append(names, withThe(t.Label))
		}
	}
	lead := " Their titles were filmed in "
	if most {
		lead = " Their titles were filmed most in "
	} else if len(p.Places) > len(names) {
		lead = " Their titles were filmed in places such as "
	}
	return line + lead + listNames(names) + "."
}

// countNoun writes a count with its noun.
func countNoun(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return model.FormatCount(n) + " " + many
}

// mainPlace returns the place that leads a title's own page, by the same
// rule, out of the places PlacesOf gives.
func mainPlace(places []wikidata.TitlePlace) *placeLink {
	locations := make([]model.Location, len(places))
	for i, p := range places {
		locations[i] = model.Location{Name: p.Label, Item: p.Item, Within: p.Within,
			Wide: p.Wide, City: p.IsCity(), Town: p.IsTown()}
	}
	ranked := rankedPlaces(locations, false)
	if len(ranked) == 0 {
		return nil
	}
	i := slices.IndexFunc(places, func(p wikidata.TitlePlace) bool { return p.Item == ranked[0].Item })
	return &placeLink{Name: places[i].Label, URL: places[i].Path()}
}

// morePlaces returns how many places a title has beside its main one, counting
// the smallest place of each shoot.
func morePlaces(places []wikidata.TitlePlace) int {
	smallest := 0
	for _, p := range places {
		if p.Smallest {
			smallest++
		}
	}
	return max(0, smallest-1)
}

// creditPlaces returns the places of a credited title, none for one that is
// not out or is adult.
func (s *Server) creditPlaces(c model.Credit) []wikidata.TitlePlace {
	if !c.Out {
		return nil
	}
	ids := s.tmdb.TitlesNumbered(c.Kind, c.TMDBID)
	if len(ids) == 0 {
		return nil
	}
	places, _ := s.titlePlaces.PlacesOf(ids...)
	return places
}

// workCards returns the cards of the credits, each with its main place.
func (s *Server) workCards(credits []model.Credit) []workCard {
	out := make([]workCard, len(credits))
	for i, c := range credits {
		out[i].Credit = c
		if s.titlePlaces != nil {
			places := s.creditPlaces(c)
			out[i].Place, out[i].MorePlaces = mainPlace(places), morePlaces(places)
		}
	}
	return out
}

// describePerson fills in what a person's page says of where their titles were
// shot, with its title, its description, and its address when it has one.
func (s *Server) describePerson(w http.ResponseWriter, data *pageData, person *model.Person) {
	data.Title = person.Name + " filming locations"
	data.Description = "Filming locations of the films and series of " + person.Name + "."
	if p, listed := listedPeople()[person.TMDBID]; listed {
		data.Canonical = siteURL + p.path()
	}
	if s.titlePlaces == nil {
		return
	}
	if _, ready := s.titlePlaces.PlacesOf(); !ready {
		// A page drawn before the places load would say there are none.
		w.Header().Set("Cache-Control", "no-store")
		return
	}
	places := personPlacesOf(person.Credits, s.creditPlaces)
	if places.Placed == 0 && slices.ContainsFunc(person.Credits,
		func(c model.Credit) bool { return len(s.creditPlaces(c)) > 0 }) {
		// Only a series they were in for one episode has places, and its poster
		// names one, so the page must not say there are none.
		return
	}
	data.PersonPlaces = &places
	data.Description = places.Description()
}
