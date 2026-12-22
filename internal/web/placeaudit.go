package web

import (
	"context"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// PlaceAudit answers, for a curated place, the titles its page lists, each
// marked when unconfirmed, and how many titles the atlas left out of it, by
// reason.
type PlaceAudit interface {
	// FilmsAt returns the titles the place's page lists.
	FilmsAt(ctx context.Context, place string) ([]wikidata.Film, error)
	// DroppedAt counts the titles left out of the place, by reason.
	DroppedAt(ctx context.Context, place string) (map[string]int, error)
}

// UsePlaceAudit sets the source the nightly check audits curated places
// with. Without one, no place is audited and every pin shows its films.
func (s *Server) UsePlaceAudit(audit PlaceAudit) {
	s.audit = audit
}

// Namesaker names the other places that share a place's name.
type Namesaker interface {
	// Namesakes returns the other places with films named as place is.
	Namesakes(ctx context.Context, place string) ([]wikidata.Namesake, error)
}

// UseNamesakes sets the source of the "Also" line on place pages. Without
// one, a place page names no other place.
func (s *Server) UseNamesakes(n Namesaker) {
	s.namesakes = n
}

// placeAlso returns the other places that share place's name, best effort.
func (s *Server) placeAlso(ctx context.Context, place string) []wikidata.Namesake {
	if s.namesakes == nil {
		return nil
	}
	also, err := s.namesakes.Namesakes(ctx, place)
	if err != nil {
		s.log.Warn("place namesakes failed", "place", place, "err", err)
		return nil
	}
	return also
}

// pinGaps holds, for each home pin, the films its place page no longer
// lists, so the globe stops naming them.
type pinGaps struct {
	// mu guards gaps.
	mu sync.RWMutex
	// gaps maps a pin's name to the normalized titles it must not show.
	gaps map[string]map[string]bool
}

// set replaces every pin's gaps.
func (g *pinGaps) set(gaps map[string]map[string]bool) {
	g.mu.Lock()
	g.gaps = gaps
	g.mu.Unlock()
}

// hidden reports whether the pin must not show the film. A nil set hides
// nothing.
func (g *pinGaps) hidden(spot, film string) bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.gaps[spot][titleKey(film)]
}

// titleKey folds a title for matching across sources that write it
// differently, such as an en dash where another has a hyphen.
func titleKey(title string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// withoutGaps keeps, in each spot, only the films gaps does not hide, and
// drops the spots left with none.
func withoutGaps(pool []homeSpot, gaps *pinGaps) []homeSpot {
	out := make([]homeSpot, 0, len(pool))
	for _, spot := range pool {
		kept := spot
		kept.Films, kept.Released = nil, nil
		for i, film := range spot.Films {
			if !gaps.hidden(spot.Name, film) {
				kept.Films = append(kept.Films, film)
				kept.Released = append(kept.Released, spot.Released[i])
			}
		}
		if len(kept.Films) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

// auditPlaces logs, for every curated place, how many titles its page
// lists as confirmed, how many it lists unconfirmed, and how many the atlas
// left out, by reason, and records the pin films its page no longer lists
// as confirmed or finds too explicit for the general pages. A pin whose page falls below the place
// floor hides every film, so the globe drops it. A place whose lookup fails keeps the gaps
// it had.
func (s *Server) auditPlaces(ctx context.Context) {
	if s.audit == nil {
		return
	}
	gaps := map[string]map[string]bool{}
	s.pinGaps.mu.RLock()
	for spot, films := range s.pinGaps.gaps {
		gaps[spot] = films
	}
	s.pinGaps.mu.RUnlock()

	seen := map[string]bool{}
	audit := func(place string) ([]wikidata.Film, bool) {
		films, err := s.audit.FilmsAt(ctx, place)
		if err != nil {
			s.log.Warn("place audit failed", "place", place, "err", err)
			return nil, false
		}
		dropped, err := s.audit.DroppedAt(ctx, place)
		if err != nil {
			s.log.Warn("place audit failed", "place", place, "err", err)
		}
		confirmed := slices.DeleteFunc(slices.Clone(films), func(f wikidata.Film) bool { return f.Unconfirmed })
		if !seen[place] {
			seen[place] = true
			s.log.Info("place audited", "place", place, "films", len(confirmed),
				"unconfirmed", len(films)-len(confirmed), "animated", dropped[wikidata.DropAnimated],
				"wrong", dropped[wikidata.DropWrong])
		}
		return confirmed, true
	}
	for _, spot := range homePool() {
		if ctx.Err() != nil {
			return
		}
		films, ok := audit(spot.Name)
		if !ok {
			continue
		}
		listed := make(map[string]bool, len(films))
		for _, f := range films {
			listed[titleKey(f.Title)] = true
		}
		thin := !placeMeetsFloor(len(films))
		if thin {
			s.log.Info("pin below its place floor", "place", spot.Name, "films", len(films))
		}
		missing := map[string]bool{}
		for _, film := range spot.Films {
			switch {
			case thin:
				missing[titleKey(film)] = true
			case !listed[titleKey(film)]:
				missing[titleKey(film)] = true
				s.log.Info("pin film not on its place page", "place", spot.Name, "film", film)
			case s.pinFilmExplicit(ctx, film):
				missing[titleKey(film)] = true
				s.log.Info("pin film explicit", "place", spot.Name, "film", film)
			}
		}
		gaps[spot.Name] = missing
	}
	for _, e := range s.prompts.pools[0] {
		if ctx.Err() != nil {
			return
		}
		if place := placeName(e.query()); !seen[place] {
			audit(place)
		}
	}
	s.pinGaps.set(gaps)
}

// pinFilmExplicit reports whether a pin's film is too explicit for the
// general pages. It reads the first title a search for the film's name
// finds, and only when that title carries the name exactly, so a pin never
// loses a film over a namesake. A failed lookup keeps the film.
func (s *Server) pinFilmExplicit(ctx context.Context, film string) bool {
	found, err := s.tmdb.SearchMovie(ctx, film)
	if err != nil {
		s.log.Warn("pin film explicit check failed", "film", film, "err", err)
		return false
	}
	if len(found) == 0 || found[0].Title != film {
		return false
	}
	explicit, err := s.explicitTitle(ctx, found[0].TMDBID, found[0].IMDBID)
	if err != nil {
		s.log.Warn("pin film explicit check failed", "film", film, "err", err)
		return false
	}
	return explicit
}
