package wikidata

import (
	"context"
	"slices"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// TitleFinder tells whether TMDB has a title under an IMDB id.
type TitleFinder interface {
	// HasTitle reports whether TMDB has the title. An error means it could
	// not be asked.
	HasTitle(ctx context.Context, imdbID string) (bool, error)
}

// TitleFinderFunc adapts a function to the TitleFinder interface.
type TitleFinderFunc func(ctx context.Context, imdbID string) (bool, error)

// HasTitle calls f.
func (f TitleFinderFunc) HasTitle(ctx context.Context, imdbID string) (bool, error) {
	return f(ctx, imdbID)
}

// WithTitleFinder lets a title with several IMDB ids go by one TMDB has, so its
// page can be drawn.
func WithTitleFinder(f TitleFinder) AtlasOption {
	return func(a *Atlas) { a.titles = f }
}

// KeptID returns the IMDB id a title goes by in the atlas: another one when
// Wikidata records several for it, else the id given.
func (a *Atlas) KeptID(imdbID string) string {
	if data := a.loaded(); data != nil && data.Same[imdbID] != "" {
		return data.Same[imdbID]
	}
	return imdbID
}

// leaveOutMusicVideos takes the music videos out of the films pulled, and
// returns how many there were.
func (p *atlasPulls) leaveOutMusicVideos() int {
	out := map[string]bool{}
	p.films = slices.DeleteFunc(p.films, func(row pulledFilm) bool {
		if p.musicVideos[row.film] {
			out[row.film] = true
		}
		return p.musicVideos[row.film]
	})
	return len(out)
}

// keepIDs chooses the IMDB id each item with several goes by: the lowest one
// TMDB has, or the lowest of all when it has none. An id another item has too
// is chosen only when the item has none of its own, so two titles never become
// one. When TMDB cannot be asked, the id the last copy went by stands.
func (a *Atlas) keepIDs(ctx context.Context, p *atlasPulls) {
	of, owners := map[string][]string{}, map[string]map[string]bool{}
	for _, row := range p.films {
		if row.imdbID == "" {
			continue
		}
		if !slices.Contains(of[row.film], row.imdbID) {
			of[row.film] = append(of[row.film], row.imdbID)
		}
		if owners[row.imdbID] == nil {
			owners[row.imdbID] = map[string]bool{}
		}
		owners[row.imdbID][row.film] = true
	}
	p.kept, p.same = map[string]string{}, map[string]string{}
	for film, ids := range of {
		if _, episode := p.series[film]; episode || len(ids) < 2 {
			continue
		}
		slices.SortFunc(ids, func(a, b string) int {
			if lowerID(a, b) {
				return -1
			}
			return 1
		})
		own := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return len(owners[id]) > 1 })
		if len(own) == 0 {
			own = ids
		}
		kept := a.keptOf(ctx, own)
		p.kept[film] = kept
		for _, id := range ids {
			// An id another item has too is that title's own.
			if id != kept && len(owners[id]) == 1 {
				p.same[id] = kept
			}
		}
	}
}

// keptOf returns the one of a title's ids, given lowest first, it goes by.
func (a *Atlas) keptOf(ctx context.Context, ids []string) string {
	if a.titles == nil {
		return ids[0]
	}
	for _, id := range ids {
		has, err := a.titles.HasTitle(ctx, id)
		if err != nil {
			logutil.FromContext(ctx).Warn("atlas title lookup failed: keeping the last id", "imdb", id, "err", err)
			return a.lastID(ids)
		}
		if has {
			return id
		}
	}
	return ids[0]
}

// lastID returns the one of ids the loaded copy goes by, else the first.
func (a *Atlas) lastID(ids []string) string {
	if data := a.loaded(); data != nil {
		for _, id := range ids {
			if _, ok := data.filmAt[id]; ok && data.Same[id] == "" {
				return id
			}
		}
	}
	return ids[0]
}
