package sin

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/imdb"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// maxPages caps the discover pages pulled per query, a buffer for culling.
const maxPages = 2

// maxAllPages caps the discover pages pulled for a query that wants every
// passing film, twice what the opening shelf needs today.
const maxAllPages = 16

// workers bounds the concurrent per-film theme hydrations.
const workers = 8

// maxResults caps the returned shelf, unless the query wants every film.
const maxResults = 24

// Query is one runnable sin search.
type Query struct {
	// Terms are keyword terms discovery ORs together, resolved to ids once and
	// cached for the process lifetime.
	Terms []string
	// Discover carries the other discovery filters: genres, era, votes, sort.
	// Resolved term ids append to its WithKeywords.
	Discover tmdb.DiscoverQuery
	// MinScore culls films scoring below it; zero keeps every candidate and
	// lets the score order the shelf instead of gating it.
	MinScore int
	// Strong also culls films whose score does not rest on one anchor of
	// weight strongAnchor or more, two different anchors, or a hand list entry.
	Strong bool
	// All looks through every candidate and returns every film that passes,
	// instead of a short shelf from the best known candidates.
	All bool
}

// Result is one passing film with its heat and outbound references.
type Result struct {
	// Movie is the film with certification and IMDB link attached.
	Movie model.Movie
	// Score is the film's heat against the vocabulary.
	Score int
	// Links are the outbound references for the film.
	Links []Link
	// peak is the film's strongest single anchor weight, the first score
	// tiebreak.
	peak int
	// votes breaks remaining ties by fame without exposing a display field.
	votes int
}

// termID is one cached keyword resolution, including known misses.
type termID struct {
	// id is the resolved TMDB keyword id.
	id int
	// ok reports whether the term resolved at all.
	ok bool
}

// Finder runs sin discovery against TMDB.
type Finder struct {
	// tmdb answers discover, keyword, and theme lookups.
	tmdb *tmdb.HTTPClient
	// log receives per-film hydration failures, which are best effort.
	log *slog.Logger
	// mu guards ids.
	mu sync.Mutex
	// ids caches term resolutions; TMDB keyword ids never change.
	ids map[string]termID
}

// New returns a Finder. It panics on a nil client or logger, which are
// developer errors.
func New(client *tmdb.HTTPClient, log *slog.Logger) *Finder {
	if client == nil {
		panic("sin.New: tmdb client required")
	}
	if log == nil {
		panic("sin.New: logger required")
	}
	return &Finder{tmdb: client, log: log, ids: make(map[string]termID)}
}

// Find runs one sin query: discover candidates on the resolved terms, hydrate
// each film's tags, score, cull, and rank hottest first, then by strongest
// tag, then by votes.
func (f *Finder) Find(ctx context.Context, query Query) ([]Result, error) {
	discover := query.Discover
	discover.WithKeywords = append(discover.WithKeywords, f.resolveTerms(ctx, query.Terms)...)
	if len(discover.WithKeywords) == 0 {
		return nil, ErrNoAnchors
	}
	if !slices.Contains(discover.WithoutGenres, genreFamily) {
		discover.WithoutGenres = append(discover.WithoutGenres, genreFamily)
	}
	candidates, err := f.candidates(ctx, discover, query.All)
	if err != nil {
		return nil, err
	}
	results := f.evaluate(ctx, candidates, query)
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].peak != results[j].peak {
			return results[i].peak > results[j].peak
		}
		return results[i].votes > results[j].votes
	})
	if query.All {
		return results, nil
	}
	return results[:min(len(results), maxResults)], nil
}

// resolveTerms maps terms to keyword ids through the cache, dropping terms
// that resolve to nothing.
func (f *Finder) resolveTerms(ctx context.Context, terms []string) []int {
	var ids []int
	for _, term := range terms {
		f.mu.Lock()
		cached, done := f.ids[term]
		f.mu.Unlock()
		if !done {
			var durable bool
			cached, durable = f.lookup(ctx, term)
			if durable {
				f.mu.Lock()
				f.ids[term] = cached
				f.mu.Unlock()
			}
		}
		if cached.ok {
			ids = append(ids, cached.id)
		}
	}
	return ids
}

// lookup resolves one term against the keyword search, preferring the
// exact-name match over TMDB's first suggestion. It also reports whether the
// answer is durable; network failures are not, so a later query can retry.
func (f *Finder) lookup(ctx context.Context, term string) (termID, bool) {
	matches, err := f.tmdb.Keyword(ctx, term)
	if err != nil {
		f.log.Error("sin keyword resolve failed", "term", term, "err", err)
		return termID{}, false
	}
	for _, m := range matches {
		if strings.EqualFold(m.Name, term) {
			return termID{id: m.ID, ok: true}, true
		}
	}
	if len(matches) > 0 {
		return termID{id: matches[0].ID, ok: true}, true
	}
	return termID{}, true
}

// candidates pulls discovery pages for the query, deduped by id, stopping at
// the page cap or the first page with nothing new. The first page must
// succeed; later pages are best effort.
func (f *Finder) candidates(ctx context.Context, query tmdb.DiscoverQuery, all bool) ([]model.Movie, error) {
	pages := maxPages
	if all {
		pages = maxAllPages
	}
	seen := make(map[int]bool)
	var unique []model.Movie
	for page := 1; page <= pages; page++ {
		next := query
		if page > 1 {
			next.Page = page
		}
		movies, err := f.tmdb.Discover(ctx, next)
		if err != nil && page == 1 {
			return nil, err
		}
		if err != nil {
			f.log.Error("sin discover page failed", "page", page, "err", err)
			break
		}
		before := len(unique)
		for _, m := range movies {
			if !seen[m.TMDBID] {
				seen[m.TMDBID] = true
				unique = append(unique, m)
			}
		}
		if len(unique) == before {
			break
		}
	}
	return unique, nil
}

// evaluate hydrates and scores every candidate concurrently, keeping films
// that pass the query's bars with their links attached.
func (f *Finder) evaluate(ctx context.Context, candidates []model.Movie, query Query) []Result {
	var mu sync.Mutex
	var results []Result

	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, candidate := range candidates {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		wg.Add(1)
		go func(m model.Movie) {
			defer wg.Done()
			defer func() { <-sem }()
			result, ok := f.score(ctx, m, query)
			if !ok {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			results = append(results, result)
		}(candidate)
	}
	wg.Wait()
	return results
}

// score hydrates one candidate's themes, adds any hand list points, and
// returns it when it clears the query's bars. A hand list entry stands in for
// the strong anchor TMDB's tags lack.
func (f *Finder) score(ctx context.Context, m model.Movie, query Query) (Result, bool) {
	themes, err := f.tmdb.MovieThemes(ctx, m.TMDBID)
	if err != nil {
		f.log.Error("sin theme fetch failed", "id", m.TMDBID, "err", err)
		return Result{}, false
	}
	h := heat(themes.Keywords)
	listed, ok := overrides[m.TMDBID]
	score := h.score + listed.Points
	if score < query.MinScore || (query.Strong && !h.strong() && !ok) {
		return Result{}, false
	}
	m.Certification = themes.Certification
	m.IMDBID = themes.IMDBID
	m.IMDBURL = imdb.TitleURL(themes.IMDBID)
	return Result{
		Movie: m,
		Score: score,
		peak:  h.peak,
		Links: Links(m.Title, m.Year, themes.IMDBID),
		votes: themes.Votes,
	}, true
}
