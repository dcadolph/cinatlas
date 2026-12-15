package web

import (
	"context"
	"time"

	"github.com/dcadolph/cinatlas/internal/locate"
)

// shortAnswer is a title's places as found while a source failed, and when
// they were found.
type shortAnswer struct {
	// located holds the places the working sources gave.
	located *locate.Located
	// at is when the sources were last asked.
	at time.Time
}

// locateTitle returns the places for imdbID. A remembered short answer is
// returned without waiting on the sources, so while one is jammed each title
// shows what the others found. Once the answer is partialRefresh old, one
// background lookup asks the sources again, and readers keep the old answer
// until it ends.
func (s *Server) locateTitle(ctx context.Context, imdbID string) (*locate.Located, error) {
	if short, ok := s.partials.Get(imdbID); ok {
		if s.partials.now().Sub(short.at) >= partialRefresh {
			s.refreshTitle(imdbID)
		}
		return short.located, nil
	}
	return s.lookupTitle(ctx, imdbID)
}

// lookupTitle asks the sources for imdbID's places, remembering a short
// answer and forgetting any earlier one once the answer is complete.
func (s *Server) lookupTitle(ctx context.Context, imdbID string) (*locate.Located, error) {
	located, err := s.locator.Locate(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	if located.Partial {
		s.partials.Put(imdbID, shortAnswer{located: located, at: s.partials.now()})
	} else {
		s.partials.Delete(imdbID)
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
			if short, ok := s.partials.Get(imdbID); ok {
				s.partials.Put(imdbID, shortAnswer{located: short.located, at: s.partials.now()})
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
