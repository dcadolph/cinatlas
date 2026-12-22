package web

import (
	"context"
	"fmt"

	"github.com/dcadolph/cinatlas/internal/sin"
)

// explicitTitle reports whether a title is too explicit for the general
// pages: it is on the hand list by its IMDB id, or the explicit rule reads it
// so from its themes. id is the title's TMDB id.
func (s *Server) explicitTitle(ctx context.Context, id int, imdbID string) (bool, error) {
	if imdbID != "" && s.explicitHand[imdbID] {
		return true, nil
	}
	themes, err := s.tmdb.MovieThemes(ctx, id)
	if err != nil {
		return false, fmt.Errorf("title themes fetch failed: %w", err)
	}
	return s.explicitHand[themes.IMDBID] || sin.Explicit(id, themes), nil
}
