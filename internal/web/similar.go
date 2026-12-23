package web

import (
	"context"
	"errors"
	"sync"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// similarWorkers bounds the id lookups behind one more-like-this row.
const similarWorkers = 6

// PlaceCounter counts a title's filming places smaller than a state without
// asking anyone. It reports false while it cannot tell.
type PlaceCounter interface {
	PrecisePlaces(imdbID string) (int, bool)
}

// UsePlaceCounter sets what ranks the more-like-this row by what is mapped.
// Without it the row keeps TMDB's order.
func (s *Server) UsePlaceCounter(c PlaceCounter) {
	s.placeCounter = c
}

// mappedFirst picks the more-like-this row from recs: the titles that meet the
// title floor, then those with fewer precise places, each in the given order.
// A title with none is left out. It reports true when a title could not be
// checked, so the page is not kept.
func (s *Server) mappedFirst(ctx context.Context, recs []model.Movie) ([]model.Movie, bool) {
	if s.placeCounter == nil {
		return recs[:min(len(recs), maxSimilar)], false
	}
	counts := make([]int, len(recs))
	unsure := make([]bool, len(recs))
	sem := make(chan struct{}, similarWorkers)
	var wg sync.WaitGroup
	for i, rec := range recs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			unsure[i] = true
			continue
		}
		wg.Add(1)
		go func(at int, m model.Movie) {
			defer wg.Done()
			defer func() { <-sem }()
			id, err := s.tmdb.IMDBID(ctx, m.Media, m.TMDBID)
			if err != nil {
				if !errors.Is(err, tmdb.ErrNotFound) {
					s.log.Error("similar title lookup failed", "id", m.TMDBID, "err", err)
					unsure[at] = true
				}
				return
			}
			if id == "" {
				return
			}
			n, known := s.placeCounter.PrecisePlaces(id)
			counts[at], unsure[at] = n, !known
		}(i, rec)
	}
	wg.Wait()
	var full, some []model.Movie
	short := false
	for i, m := range recs {
		short = short || unsure[i]
		switch {
		case counts[i] >= floorTitlePlaces:
			full = append(full, m)
		case counts[i] > 0:
			some = append(some, m)
		}
	}
	out := append(full, some...)
	return out[:min(len(out), maxSimilar)], short
}
