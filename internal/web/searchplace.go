package web

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// wellKnownVotes is the TMDB votes that make a title the likelier meaning
	// of a name it shares with a place or a person.
	wellKnownVotes = 1000
	// maxSimilarPlaces caps the places offered for a misspelled one.
	maxSimilarPlaces = 3
	// minSearchTypo is the fewest letters a search needs before a place with
	// a like name is offered. A short word is too close to too many others.
	minSearchTypo = 6
	// titleTypoScore is how close a corrected title must be to the search to
	// stand beside a place whose name is closer.
	titleTypoScore = 0.7
	// placeNoteWait caps the lookups behind a place without films.
	placeNoteWait = 4 * time.Second
)

// placeHit is the place a search names, with the page that lists its films.
type placeHit struct {
	placeLink
	// Films counts its titles, zero when unknown.
	Films int
}

// placeNote answers a name that is no place on record: what else it may mean,
// or where the nearest films are.
type placeNote struct {
	// Lead says what was not found.
	Lead string
	// Similar are the places with a like name.
	Similar []wikidata.Address
	// Near is what was shot around the place, nil when it is not on the map.
	Near *nearPage
}

// searchPlace returns the place a search names and its best known titles, or
// nil when no title was shot at a place of the name.
func (s *Server) searchPlace(ctx context.Context, query string) (*placeHit, []model.Movie) {
	name := placeName(query)
	key := name
	hit := &placeHit{placeLink: placeLink{Name: name, URL: "/place?q=" + url.QueryEscape(name)}}
	if s.addresses != nil {
		addr, ok, err := s.addresses.AddressFor(ctx, name)
		if err != nil {
			s.log.Warn("place address failed", "place", name, "err", err)
			if addr, ok = s.ownPlace(name); !ok {
				slipped(ctx, err)
			}
		}
		if ok {
			key, hit = addr.Item, addressHit(addr)
		}
	}
	result, err := s.locator.At(ctx, key, locate.AtQuery{Limit: maxSimilar})
	if err != nil {
		s.log.Error("place search failed", "place", name, "err", err)
		slipped(ctx, err)
		return nil, nil
	}
	if len(result.Movies) == 0 {
		return nil, nil
	}
	return hit, result.Movies
}

// ownPlace returns the most filmed place of a name from the site's own list,
// for when the lookup that knows every other name for it did not answer.
func (s *Server) ownPlace(name string) (wikidata.Address, bool) {
	for _, addr := range s.similarPlaces(name, 1) {
		if typed := fold.Name(name); typed == fold.Name(addr.Label) || typed == fold.Name(addr.Name) {
			return addr, true
		}
	}
	return wikidata.Address{}, false
}

// addressHit is a place with its own page as a search shows it.
func addressHit(addr wikidata.Address) *placeHit {
	return &placeHit{placeLink: placeLink{Name: addr.Name, URL: addr.Path()}, Films: addr.Films}
}

// rankSearch puts what a search most likely means first. Among titles of one
// name the best known leads, and a well known one leads every other title. A
// surname leads with its people when one of them is better known than every
// title found and no well known title is named just that.
func rankSearch(query string, data *pageData) {
	leadTies(query, data.SearchMovies)
	leadTies(query, data.SearchShows)
	movie, show := exactVotes(query, data.SearchMovies), exactVotes(query, data.SearchShows)
	if movie != show && !data.PeopleFirst {
		data.ShowsFirst = show > movie
	}
	if len(data.SearchPeople) > 0 && !data.PeopleFirst {
		top := data.SearchPeople[0]
		data.PeopleFirst = strings.HasSuffix(" "+fold.Name(top.Name), " "+fold.Name(query)) &&
			top.KnownVotes > mostVoted(data) && max(movie, show) < wellKnownVotes
	}
}

// leadTies orders the titles that are named exactly what was typed by votes,
// within the positions they hold. The first of them goes to the front when it
// is well known. Every other title keeps its order.
func leadTies(query string, titles []model.Movie) {
	var at []int
	var tied []model.Movie
	for i, t := range titles {
		if sameTitle(query, t.Title) {
			at, tied = append(at, i), append(tied, t)
		}
	}
	slices.SortStableFunc(tied, func(a, b model.Movie) int { return cmp.Compare(b.Votes, a.Votes) })
	for i, t := range tied {
		titles[at[i]] = t
	}
	if len(tied) > 0 && tied[0].Votes >= wellKnownVotes {
		copy(titles[1:at[0]+1], titles[:at[0]])
		titles[0] = tied[0]
	}
}

// sameTitle reports whether a title is what was typed, whatever its spacing
// and with or without a leading "The".
func sameTitle(query, title string) bool {
	bare := func(s string) string {
		return strings.ReplaceAll(strings.TrimPrefix(fold.Name(s), "the "), " ", "")
	}
	return bare(query) != "" && bare(query) == bare(title)
}

// exactVotes returns the votes of the best known title that is named exactly
// what was typed.
func exactVotes(query string, titles []model.Movie) int {
	most := 0
	for _, t := range titles {
		if sameTitle(query, t.Title) {
			most = max(most, t.Votes)
		}
	}
	return most
}

// mostVoted returns the votes of the best known title a search found.
func mostVoted(data *pageData) int {
	most := 0
	for _, t := range slices.Concat(data.SearchMovies, data.SearchShows) {
		most = max(most, t.Votes)
	}
	return most
}

// namesOther reports whether a search is the full name of a person or of a
// well known title, so no place needs offering for it. Someone who goes by one
// word has to be well known too.
func namesOther(query string, data *pageData) bool {
	name := fold.Name(query)
	return slices.ContainsFunc(data.SearchPeople, func(p model.Person) bool {
		return fold.Name(p.Name) == name && (strings.Contains(name, " ") || p.KnownVotes >= wellKnownVotes)
	}) || max(exactVotes(query, data.SearchMovies), exactVotes(query, data.SearchShows)) >= wellKnownVotes
}

// placeLeads reports whether the place a search names goes above the titles
// and people. A place with few films gives way to any well known title that
// holds its name.
func placeLeads(query string, data *pageData) bool {
	if data.PlaceHit == nil || data.PlaceHit.Films == 0 || namesOther(query, data) {
		return false
	}
	return data.PlaceHit.Films >= floorPlaceFilms || mostVoted(data) < wellKnownVotes
}

// placeNoteFor returns what to say of a name no film was shot at, or nil when
// there is nothing to offer. On a search page a name that is a person or a
// well known title says nothing of places.
func (s *Server) placeNoteFor(ctx context.Context, name string) *placeNote {
	ctx, cancel := context.WithTimeout(ctx, placeNoteWait)
	defer cancel()
	note := &placeNote{Similar: s.similarPlaces(name, 1)}
	mark, found := s.landmark(ctx, name)
	switch {
	case found && mark.Path != "":
		note.Lead = fmt.Sprintf("No films are recorded at %q. The nearest match is on its own page.", name)
		note.Similar = append([]wikidata.Address{{Name: mark.Name, Slug: strings.TrimPrefix(mark.Path, "/place/")}},
			note.Similar...)
	case found && (mark.Wide || !s.near.PointsKnown()):
		note.Lead = fmt.Sprintf("No films are recorded in %s.", mark.Name)
	case found:
		note.Lead = fmt.Sprintf("No films are recorded in %s itself.", mark.Name)
		note.Near = &nearPage{}
		s.fillNear(ctx, note.Near, mark.Lat, mark.Lon, mark.Name)
	default:
		note.Lead = fmt.Sprintf("We could not find a place called %q.", name)
	}
	return note
}

// searchNote is placeNoteFor on a search page, where the name may not be meant
// as a place. It is nil unless a place is a likely meaning.
func (s *Server) searchNote(ctx context.Context, query string, data *pageData) *placeNote {
	if namesOther(query, data) {
		return nil
	}
	name := placeName(query)
	if mostVoted(data) < wellKnownVotes && !data.PeopleFirst {
		if note := s.placeNoteFor(ctx, name); note.Near != nil {
			return note
		}
	}
	if utf8.RuneCountInString(fold.Name(name)) < minSearchTypo {
		return nil
	}
	// Beside other results only a place worth the detour is offered.
	atLeast := floorPlaceFilms
	if !data.hasSearchResults() {
		atLeast = 1
	}
	if similar := s.similarPlaces(name, atLeast); len(similar) > 0 {
		return &placeNote{Similar: similar}
	}
	return nil
}

// similarPlaces returns the places with at least atLeast titles whose names
// are a slip away from a typed one.
func (s *Server) similarPlaces(name string, atLeast int) []wikidata.Address {
	if s.addresses == nil {
		return nil
	}
	return s.addresses.Similar(name, atLeast, maxSimilarPlaces)
}

// landmark returns the place on the map a name means. The lookup's nearest
// guess for a name it does not know is no answer, so the names must agree. A
// region typed with the name is kept.
func (s *Server) landmark(ctx context.Context, name string) (wikidata.Landmark, bool) {
	if s.near == nil {
		return wikidata.Landmark{}, false
	}
	mark, found, err := s.near.Landmark(ctx, name)
	if err != nil {
		s.log.Warn("place lookup failed", "place", name, "err", err)
		return wikidata.Landmark{}, false
	}
	head, _, qualified := strings.Cut(name, ",")
	if !found || !strings.HasPrefix(fold.Name(mark.Name)+" ", fold.Name(head)+" ") {
		return wikidata.Landmark{}, false
	}
	if qualified {
		mark.Name = name
	}
	return mark, true
}
