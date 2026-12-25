package web

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/sin"
	"github.com/dcadolph/cinatlas/internal/taste"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// sinGenreRomance is the TMDB Romance genre id, stripped from free-text sin
// reads the sexy vocabulary injected so the shelf is not all romances.
const sinGenreRomance = 10749

// sinRomanceWords are the phrases that legitimately pin the Romance genre in
// sin mode. Without one of these in the query, Romance came from the sexy
// vocabulary and would slant every search away from the thrillers.
var sinRomanceWords = []string{"romance", "romantic", "love story", "date night"}

const (
	// sinWhole is the most films a shelf shows all at once.
	sinWhole = 100
	// sinStep is how many films a longer shelf opens with, and how many each
	// press of its button adds.
	sinStep = 60
)

// sinData is everything the sin page render needs.
type sinData struct {
	// Query is the mood text echoed back into the box.
	Query string
	// Chips are the curated shelves, in display order.
	Chips []sin.Chip
	// Active is the selected chip's slug, empty on free-text searches.
	Active string
	// ActiveLabel is the selected chip's label, empty on free-text searches.
	ActiveLabel string
	// Blurb is the selected chip's pitch, empty otherwise.
	Blurb string
	// PersonID is the person whose filmography the lens covers, zero on the
	// general room.
	PersonID int
	// PersonName is the person's display name, empty on the general room.
	PersonName string
	// PersonPhoto is the person's profile image, empty when none exists.
	PersonPhoto string
	// PersonLinks are the person-level outbound references.
	PersonLinks []sin.Link
	// ShelfURL is where the page fetches its shelf once the visitor confirms
	// their age, so the first response carries no posters or titles.
	ShelfURL string
	// Results are the films shown, hottest first.
	Results []sin.Result
	// CountLine says how many films there are, empty when that is not known.
	CountLine string
	// MoreURL is the page with the next films added, empty when all are shown.
	MoreURL string
	// MoreShelfURL is where the page fetches that longer shelf.
	MoreShelfURL string
	// show is how many films a long shelf was asked to show.
	show int
	// Error is a human-readable failure to show instead of results.
	Error string
}

// handleSin renders the back room's shell: the age gate, the search box, the
// shelves, and a person's header, but no films. The shelf arrives from
// handleSinShelf only after the visitor confirms their age, so nothing racy
// loads behind the gate.
func (s *Server) handleSin(w http.ResponseWriter, r *http.Request) {
	data, _, ok := s.sinRequest(w, r)
	if !ok {
		return
	}
	s.render(w, http.StatusOK, "sin.html", data)
}

const (
	// sinShelfPath is where the back room's films load from.
	sinShelfPath = "/sin/shelf"
	// sinJammed is shown in place of films a source failed to list.
	sinJammed = "The back room is jammed. Try again."
)

// sinShelfPaths lists the back room's opening shelf and every curated one.
func sinShelfPaths() []string {
	paths := []string{sinShelfPath}
	for _, chip := range sin.Chips() {
		paths = append(paths, sinShelfPath+"?chip="+chip.Slug)
	}
	return paths
}

// handleSinShelf renders the films behind the gate for the same parameters as
// the page: curated shelves, a free-text mood read through the keyword
// scoring, a person's films, or with none of those the general shelf, so a
// visitor never lands on an empty room. Certification never selects here;
// sexual-theme tags do, so an R rating earned by violence alone cannot reach
// the shelf.
func (s *Server) handleSinShelf(w http.ResponseWriter, r *http.Request) {
	data, query, ok := s.sinRequest(w, r)
	if !ok {
		return
	}
	found, err := s.sin.Find(r.Context(), query)
	if err != nil {
		s.log.Error("sin find failed", "chip", data.Active, "query", data.Query, "err", err)
		data.Error = sinJammed
		s.render(w, http.StatusBadGateway, "sin-shelf", data)
		return
	}
	if found.Failed {
		w.Header().Set("Cache-Control", "no-store")
	}
	data.fill(found, r.URL.Query())
	s.render(w, http.StatusOK, "sin-shelf", data)
}

// fill puts the films found on the shelf: all of them up to sinWhole, else as
// many as were asked for with the way to more. params are the request's.
func (d *sinData) fill(found sin.Shelf, params url.Values) {
	total := len(found.Results)
	shown := total
	if total > sinWhole {
		shown = min(d.show, total)
	}
	d.Results = found.Results[:shown]
	if shown < total {
		more := url.Values{"show": {strconv.Itoa(shown + sinStep)}}
		for _, name := range []string{"chip", "person", "q"} {
			if v := params.Get(name); v != "" {
				more.Set(name, v)
			}
		}
		d.MoreURL, d.MoreShelfURL = "/sin?"+more.Encode(), "/sin/shelf?"+more.Encode()
	}
	switch {
	case !found.Counted:
	case shown < total:
		d.CountLine = fmt.Sprintf("Showing %d of %d", shown, total)
	case total == 1:
		d.CountLine = "1 film"
	default:
		d.CountLine = fmt.Sprintf("%d films", total)
	}
}

// sinShow reads how many films a long shelf is asked to show, in whole steps
// and at least one.
func sinShow(params url.Values) int {
	asked, err := strconv.Atoi(params.Get("show"))
	if err != nil || asked <= sinStep || asked > math.MaxInt32 {
		return sinStep
	}
	return (asked + sinStep - 1) / sinStep * sinStep
}

// sinRequest reads the back room parameters shared by the page and its shelf
// into page data and a runnable query. It answers a bad chip or person with a
// 404 itself and reports false, so the caller stops.
func (s *Server) sinRequest(w http.ResponseWriter, r *http.Request) (sinData, sin.Query, bool) {
	ctx := r.Context()
	data := sinData{Chips: sin.Chips(), show: sinShow(r.URL.Query())}
	slug := strings.TrimSpace(r.URL.Query().Get("chip"))
	data.Query = strings.TrimSpace(r.URL.Query().Get("q"))
	shelf := url.Values{}

	var query sin.Query
	switch {
	case r.URL.Query().Get("person") != "":
		personID, err := strconv.Atoi(r.URL.Query().Get("person"))
		if err != nil {
			s.handleNotFound(w, r)
			return sinData{}, sin.Query{}, false
		}
		person, err := s.tmdb.Person(ctx, personID)
		if err != nil {
			s.log.Error("sin person fetch failed", "id", personID, "err", err)
			if r.URL.Path == sinShelfPath && !errors.Is(err, tmdb.ErrNotFound) {
				s.render(w, http.StatusBadGateway, "sin-shelf", sinData{Error: sinJammed})
				return sinData{}, sin.Query{}, false
			}
			s.renderMissing(w, r, laterPerson, err)
			return sinData{}, sin.Query{}, false
		}
		data.PersonID = person.TMDBID
		data.PersonName = person.Name
		data.PersonPhoto = person.PhotoURL
		data.PersonLinks = sin.PersonLinks(person.Name)
		shelf.Set("person", strconv.Itoa(personID))
		query = sin.PersonQuery(personID)
	case slug != "":
		chip, ok := sin.ChipBySlug(slug)
		if !ok {
			s.handleNotFound(w, r)
			return sinData{}, sin.Query{}, false
		}
		data.Active, data.ActiveLabel, data.Blurb = chip.Slug, chip.Label, chip.Blurb
		shelf.Set("chip", chip.Slug)
		query = chip.Query()
	case data.Query != "":
		shelf.Set("q", data.Query)
		query = s.sinQuery(ctx, &data)
	default:
		query = sin.RoomQuery()
	}
	if data.show > sinStep {
		shelf.Set("show", strconv.Itoa(data.show))
	}
	data.ShelfURL = sinShelfPath
	if len(shelf) > 0 {
		data.ShelfURL += "?" + shelf.Encode()
	}
	return data, query, true
}

// sinQuery reads a free-text sin mood into a runnable query. The lexicon shapes
// genres, era, and quality; every anchor tag joins the
// keyword OR so selection always requires a sexual-theme tag; and the score
// gate relaxes to rank-only when the mood named its own themes, so an
// asked-for subject is never culled for running cool.
func (s *Server) sinQuery(ctx context.Context, data *sinData) sin.Query {
	intent := taste.Parse(data.Query)
	minScore := sin.DefaultMinScore
	if len(intent.Keywords) > 0 {
		minScore = 0
	}
	discover := tmdb.DiscoverQuery{
		WithGenres:     sinGenres(data.Query, intent.Genres),
		WithoutGenres:  intent.ExcludeGenres,
		VoteAverageGTE: intent.MinRating,
		VoteCountGTE:   intent.MinVotes,
		SortBy:         intent.Sort,
	}
	if intent.YearFrom > 0 {
		discover.ReleaseDateGTE = fmt.Sprintf("%04d-01-01", intent.YearFrom)
	}
	if intent.YearTo > 0 {
		discover.ReleaseDateLTE = fmt.Sprintf("%04d-12-31", intent.YearTo)
	}
	return sin.Query{
		Terms:    append(sin.AnchorTerms(), intent.Keywords...),
		Discover: discover,
		MinScore: minScore,
	}
}

// sinGenres strips the Romance genre from a sin read unless the query asked
// for romance in its own words.
func sinGenres(query string, genres []int) []int {
	lowered := strings.ToLower(query)
	for _, word := range sinRomanceWords {
		if strings.Contains(lowered, word) {
			return genres
		}
	}
	kept := make([]int, 0, len(genres))
	for _, g := range genres {
		if g != sinGenreRomance {
			kept = append(kept, g)
		}
	}
	return kept
}
