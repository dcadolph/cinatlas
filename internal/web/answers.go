package web

import (
	"context"
	"slices"
	"time"

	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// placeAnswer is a title's places and when the sources were asked for them.
type placeAnswer struct {
	// located holds the places found, marked partial when a source failed.
	located *locate.Located
	// at is when the sources were last asked.
	at time.Time
}

// locateTitle returns the places for imdbID. A remembered answer is returned
// without asking the sources, so a globe asked again costs no decoding or
// mining, and while a source is jammed each title shows what the others
// found. Once a short answer is partialRefresh old, one background lookup
// asks the sources again, and readers keep the old answer until it ends. A
// crawler's request never starts one.
// The places the atlas left out of the title are taken away on every read,
// so a remembered answer follows the atlas's latest copy. Genres are the
// title's TMDB genres, which decide the animated and documentary rules.
func (s *Server) locateTitle(ctx context.Context, imdbID string, genres []string) (*locate.Located, error) {
	if answer, ok := s.answers.Get(imdbID); ok {
		stale := s.answers.now().Sub(answer.at) >= partialRefresh
		if answer.located.Partial && stale && !httpcache.IsStoredOnly(ctx) {
			s.refreshTitle(imdbID)
		}
		return s.cleaned(imdbID, genres, answer.located), nil
	}
	located, err := s.lookupTitle(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	return s.cleaned(imdbID, genres, located), nil
}

// DropFinder names the filming places the atlas left out of a title, and
// those it keeps unconfirmed.
type DropFinder interface {
	// DroppedFor returns the places left out for the title's IMDB id.
	DroppedFor(imdbID string) []wikidata.Dropped
	// UnconfirmedFor returns the names of the title's places no source
	// confirms it was shot at rather than only set in.
	UnconfirmedFor(imdbID string) []string
	// CountryOnlyFor returns the item ids of the countries the title has
	// nothing better recorded at.
	CountryOnlyFor(imdbID string) []string
}

// UseDrops takes away, from every title's places, those drops names.
func (s *Server) UseDrops(drops DropFinder) {
	s.drops = drops
}

// cleaned returns located without the places the atlas left out of imdbID.
// A documentary is shot where its subject is, so it loses only the places on
// the wrong-pairs list and has no unconfirmed places. An animated title that
// is not one keeps only the filming places its own article confirms.
func (s *Server) cleaned(imdbID string, genres []string, located *locate.Located) *locate.Located {
	nonfiction := documentary(genres)
	if s.drops != nil {
		drops := s.drops.DroppedFor(imdbID)
		if nonfiction {
			drops = slices.DeleteFunc(slices.Clone(drops), func(d wikidata.Dropped) bool {
				return d.Why != wikidata.DropWrong
			})
		}
		located = locate.MarkCountryOnly(locate.WithoutDropped(located, drops), s.drops.CountryOnlyFor(imdbID))
		if unsure := s.drops.UnconfirmedFor(imdbID); located != nil && len(unsure) > 0 && !nonfiction {
			out := *located
			out.Unconfirmed = unsure
			located = &out
		}
	}
	if animated(genres, located) {
		located = locate.ArticleConfirmed(located)
	}
	return located
}

// lookupTitle asks the sources for imdbID's places and remembers the answer.
// An answer made from stored data alone is not remembered, since a source
// with nothing stored leaves it short.
func (s *Server) lookupTitle(ctx context.Context, imdbID string) (*locate.Located, error) {
	located, err := s.locator.Locate(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	if !httpcache.IsStoredOnly(ctx) {
		s.answers.Put(imdbID, placeAnswer{located: located, at: s.answers.now()})
	}
	return located, nil
}

// refreshTitle starts a background lookup of imdbID unless one is running.
// A failed lookup keeps the old answer and waits partialRefresh before the
// next try.
func (s *Server) refreshTitle(imdbID string) {
	s.refreshMu.Lock()
	if s.refreshing[imdbID] {
		s.refreshMu.Unlock()
		return
	}
	s.refreshing[imdbID] = true
	s.refreshMu.Unlock()
	go func() {
		defer func() {
			s.refreshMu.Lock()
			delete(s.refreshing, imdbID)
			s.refreshMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), pinsWorkTimeout)
		defer cancel()
		if _, err := s.lookupTitle(ctx, imdbID); err != nil {
			s.log.Warn("place refresh failed", "imdbId", imdbID, "err", err)
			if answer, ok := s.answers.Get(imdbID); ok {
				s.answers.Put(imdbID, placeAnswer{located: answer.located, at: s.answers.now()})
			}
		}
	}()
}

// refreshes returns how many background refreshes are running.
func (s *Server) refreshes() int {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	return len(s.refreshing)
}
