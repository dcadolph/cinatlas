package web

import (
	"context"
	"time"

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
// asks the sources again, and readers keep the old answer until it ends.
// The places the atlas left out of the title are taken away on every read,
// so a remembered answer follows the atlas's latest copy.
func (s *Server) locateTitle(ctx context.Context, imdbID string) (*locate.Located, error) {
	if answer, ok := s.answers.Get(imdbID); ok {
		if answer.located.Partial && s.answers.now().Sub(answer.at) >= partialRefresh {
			s.refreshTitle(imdbID)
		}
		return s.withoutDropped(imdbID, answer.located), nil
	}
	located, err := s.lookupTitle(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	return s.withoutDropped(imdbID, located), nil
}

// DropFinder names the filming places the atlas left out of a title.
type DropFinder interface {
	// DroppedFor returns the places left out for the title's IMDB id.
	DroppedFor(imdbID string) []wikidata.Dropped
}

// UseDrops takes away, from every title's places, those drops names.
func (s *Server) UseDrops(drops DropFinder) {
	s.drops = drops
}

// withoutDropped returns located without the places the atlas left out of
// imdbID.
func (s *Server) withoutDropped(imdbID string, located *locate.Located) *locate.Located {
	if s.drops == nil {
		return located
	}
	return locate.WithoutDropped(located, s.drops.DroppedFor(imdbID))
}

// lookupTitle asks the sources for imdbID's places and remembers the answer.
func (s *Server) lookupTitle(ctx context.Context, imdbID string) (*locate.Located, error) {
	located, err := s.locator.Locate(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	s.answers.Put(imdbID, placeAnswer{located: located, at: s.answers.now()})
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
