package web

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/model"
)

// twinWorkers is how many directors are looked up at once.
const twinWorkers = 4

// markTwins marks each title of a list that shares its name and year with
// another in it. A title without a year has no twin.
func markTwins(list []model.Movie) {
	key := func(m model.Movie) string { return fold.Name(m.Title) + "|" + strconv.Itoa(m.Year) }
	count := map[string]int{}
	for _, m := range list {
		if m.Year != 0 {
			count[key(m)]++
		}
	}
	for i, m := range list {
		if count[key(m)] > 1 {
			list[i].Twin = true
		}
	}
}

// nameDirectors gives each film marked as a twin its directors, so a list can
// tell it from the other. A film whose director is unknown, or cannot be
// looked up, is left as it is.
func (s *Server) nameDirectors(ctx context.Context, list []model.Movie) {
	sem := make(chan struct{}, twinWorkers)
	var wg sync.WaitGroup
	for i, m := range list {
		if !m.Twin || m.IsTV() || m.TMDBID <= 0 {
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			detail, err := s.tmdb.Movie(ctx, m.TMDBID)
			switch {
			case errors.Is(err, httpcache.ErrNotStored):
			case err != nil:
				s.log.Warn("director lookup failed", "title", m.Title, "id", m.TMDBID, "err", err)
			default:
				list[i].DirectedBy = listNames(detail.DirectorNames())
			}
		})
	}
	wg.Wait()
}

// tellApart marks the twins in each list and names their directors.
func (s *Server) tellApart(ctx context.Context, lists ...[]model.Movie) {
	for _, list := range lists {
		markTwins(list)
		s.nameDirectors(ctx, list)
	}
}
