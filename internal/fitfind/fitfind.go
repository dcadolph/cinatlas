// Package fitfind runs the family fit pipeline: discover popular candidates, hydrate
// each with certification, trigger flags, and availability, and keep what passes.
package fitfind

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/family"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// maxPages caps the discover pages pulled per find.
const maxPages = 2

// workers bounds the concurrent per-film hydration calls.
const workers = 8

// maxResults caps each returned list.
const maxResults = 24

// maxFavorites caps the favorite people or genres sent in one discover query, which
// keeps the request URL short.
const maxFavorites = 20

// Found is what a find turned up, best fit first in each list.
type Found struct {
	// Fits are the films checked against every limit that pass them all.
	Fits []Result `json:"fits"`
	// Unchecked are the films no limit is known to rule out, though at least
	// one could not be checked.
	Unchecked []Result `json:"unchecked"`
	// Excluded counts the candidates someone's limits ruled out.
	Excluded int `json:"excluded"`
}

// Result is one passing film with its fit outcome.
type Result struct {
	// Movie is the film with certification and availability attached.
	Movie model.Movie `json:"movie"`
	// Unverified says in plain words what could not be checked for this film.
	Unverified []string `json:"unverified,omitempty"`
	// ContentUnchecked reports the content lookup failed, so hard vetoes went unchecked.
	ContentUnchecked bool `json:"contentUnchecked,omitempty"`
	// RatingUnchecked reports the rating lookup failed, so ceilings went unchecked.
	RatingUnchecked bool `json:"ratingUnchecked,omitempty"`
	// Penalty counts soft veto hits, lower first.
	Penalty int `json:"penalty,omitempty"`
	// SubscriptionHits counts services the family already has carrying the film.
	SubscriptionHits int `json:"subscriptionHits,omitempty"`
	// Boost counts members' favorite actors and directors on the film, higher first
	// among equal penalties.
	Boost int `json:"boost,omitempty"`
	// GenreBoost counts members' liked genres on the film, higher first among equal
	// penalties and boosts.
	GenreBoost int `json:"genreBoost,omitempty"`
	// Favored names each favorite on the film and whose favorite it is.
	Favored []string `json:"favored,omitempty"`
}

// Finder discovers candidates and scores them against a family profile.
type Finder struct {
	// tmdb answers discover, certification, and availability lookups.
	tmdb *tmdb.HTTPClient
	// triggers answers content trigger lookups, nil to skip content checks.
	triggers ddd.TriggerSource
	// log receives per-film hydration failures, which are best effort.
	log *slog.Logger
}

// New returns a Finder. It panics on a nil client or logger, which are developer
// errors. A nil trigger source is allowed and leaves hard vetoes unverified.
func New(client *tmdb.HTTPClient, triggers ddd.TriggerSource, log *slog.Logger) *Finder {
	if client == nil {
		panic("fitfind.New: tmdb client required")
	}
	if log == nil {
		panic("fitfind.New: logger required")
	}
	return &Finder{tmdb: client, triggers: triggers, log: log}
}

// Viewer is how the family watches: the services they pay for and the country
// they watch in.
type Viewer struct {
	// Services are the streaming services the family subscribes to.
	Services []string
	// Region is the two-letter country availability is checked in, empty for
	// the client's default.
	Region string
}

// Find returns the films passing every member's constraints, those that could not
// be checked against all of them apart, and how many someone's limits excluded.
func (f *Finder) Find(ctx context.Context, profile family.Profile, viewer Viewer) (Found, error) {
	candidates, err := f.candidates(ctx, profile)
	if err != nil {
		return Found{}, err
	}
	return f.evaluate(ctx, profile, candidates, viewer), nil
}

// candidates pulls popular films at or under the profile's lowest ceiling, deduped,
// led by the most popular films starring any member's favorite actors, then those by
// any favorite director, then those in any liked genre. The first popular page must
// succeed; the favorites pages and later pages are best effort.
func (f *Finder) candidates(ctx context.Context, profile family.Profile) ([]model.Movie, error) {
	ceiling := profile.LowestCeiling()
	var movies []model.Movie
	for _, pull := range f.favoritePulls(ctx, profile, ceiling) {
		favs, err := f.tmdb.Discover(ctx, pull.query)
		if err != nil {
			f.log.Error("fit favorites discover failed", "kind", pull.kind, "err", err)
		}
		movies = append(movies, favs...)
	}
	popular, err := f.tmdb.Discover(ctx, tmdb.DiscoverQuery{CertificationLTE: ceiling})
	if err != nil {
		return nil, err
	}
	movies = append(movies, popular...)
	for page := 2; page <= maxPages; page++ {
		more, err := f.tmdb.Discover(ctx, tmdb.DiscoverQuery{CertificationLTE: ceiling, Page: page})
		if err != nil {
			f.log.Error("fit discover page failed", "page", page, "err", err)
			break
		}
		movies = append(movies, more...)
	}
	seen := make(map[int]bool, len(movies))
	unique := movies[:0]
	for _, m := range movies {
		if seen[m.TMDBID] {
			continue
		}
		seen[m.TMDBID] = true
		unique = append(unique, m)
	}
	return unique, nil
}

// evaluate hydrates and scores every candidate concurrently, returning the passing
// films ranked best first and up to maxResults in each list.
func (f *Finder) evaluate(ctx context.Context, profile family.Profile,
	candidates []model.Movie, viewer Viewer) Found {
	var mu sync.Mutex
	var results []Result
	var found Found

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
			result, ok := f.score(ctx, profile, m, viewer)
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				found.Excluded++
				return
			}
			results = append(results, result)
		}(candidate)
	}
	wg.Wait()

	// Films arrive in the order their lookups end, so ties need an order of their own.
	sort.Slice(results, func(i, j int) bool { return results[i].Movie.TMDBID < results[j].Movie.TMDBID })
	sort.SliceStable(results, func(i, j int) bool {
		return family.Less(ranked(results[i]), ranked(results[j]))
	})
	for _, r := range results {
		list := &found.Fits
		if len(r.Unverified) > 0 {
			list = &found.Unchecked
		}
		if len(*list) < maxResults {
			*list = append(*list, r)
		}
	}
	return found
}

// favoritePull is one best-effort discover query seeded by members' favorites.
type favoritePull struct {
	// kind names the favorite kind for logs.
	kind string
	// query is the discover query to run.
	query tmdb.DiscoverQuery
}

// favoritePulls returns a discover query for each favorite kind the profile uses:
// actors, directors, and liked genres.
func (f *Finder) favoritePulls(ctx context.Context, profile family.Profile, ceiling string) []favoritePull {
	var pulls []favoritePull
	if ids := favoriteIDs(profile, func(m family.Member) []family.Favorite { return m.Favorites }); len(ids) > 0 {
		pulls = append(pulls, favoritePull{kind: "actors",
			query: tmdb.DiscoverQuery{CertificationLTE: ceiling, WithAnyCast: ids}})
	}
	if ids := favoriteIDs(profile, func(m family.Member) []family.Favorite { return m.Directors }); len(ids) > 0 {
		pulls = append(pulls, favoritePull{kind: "directors",
			query: tmdb.DiscoverQuery{CertificationLTE: ceiling, WithAnyCrew: ids}})
	}
	if names := favoriteGenres(profile); len(names) > 0 {
		if ids := f.tmdb.MovieGenreIDs(ctx, names); len(ids) > 0 {
			pulls = append(pulls, favoritePull{kind: "genres",
				query: tmdb.DiscoverQuery{CertificationLTE: ceiling, WithAnyGenres: ids}})
		}
	}
	return pulls
}

// favoriteIDs returns the person ids pick takes from each member, once each, in
// profile order, capped at maxFavorites.
func favoriteIDs(profile family.Profile, pick func(family.Member) []family.Favorite) []int {
	seen := map[int]bool{}
	var ids []int
	for _, m := range profile.Members {
		for _, fav := range pick(m) {
			if fav.ID == 0 || seen[fav.ID] || len(ids) == maxFavorites {
				continue
			}
			seen[fav.ID] = true
			ids = append(ids, fav.ID)
		}
	}
	return ids
}

// favoriteGenres returns every member's liked genre names once each, case
// insensitive, in profile order, capped at maxFavorites.
func favoriteGenres(profile family.Profile) []string {
	seen := map[string]bool{}
	var names []string
	for _, m := range profile.Members {
		for _, g := range m.Genres {
			key := strings.ToLower(strings.TrimSpace(g))
			if key == "" || seen[key] || len(names) == maxFavorites {
				continue
			}
			seen[key] = true
			names = append(names, g)
		}
	}
	return names
}

// personIDs returns the TMDB person ids of people.
func personIDs(people []model.Person) []int {
	ids := make([]int, len(people))
	for i, p := range people {
		ids[i] = p.TMDBID
	}
	return ids
}

// ranked rebuilds the ranking inputs from a scored result.
func ranked(r Result) family.Ranked {
	return family.Ranked{
		Facts: family.FilmFacts{
			SubscriptionHits: r.SubscriptionHits,
			Popularity:       r.Movie.Popularity,
		},
		Result: family.FitResult{Penalty: r.Penalty, Boost: r.Boost, GenreBoost: r.GenreBoost},
	}
}

// score hydrates one candidate, returning it when it passes the profile.
func (f *Finder) score(ctx context.Context, profile family.Profile, m model.Movie,
	viewer Viewer) (Result, bool) {
	cert, err := f.tmdb.Certification(ctx, m.TMDBID)
	if err != nil {
		f.log.Error("certification fetch failed", "id", m.TMDBID, "err", err)
	}
	facts := family.FilmFacts{
		Title:                m.Title,
		Certification:        cert,
		CertificationMissing: err != nil,
		Genres:               m.Genres,
		Popularity:           m.Popularity,
	}
	// A film over someone's rating ceiling fails whatever its content, so it spends
	// none of the content lookup budget.
	if !family.Fit(profile, facts).Passed {
		return Result{}, false
	}
	if f.triggers != nil && profile.HasHardVetoes() {
		facts.Triggers, err = f.triggers.TriggersFor(ctx,
			ddd.Film{TMDBID: m.TMDBID, Title: m.Title, Year: m.Year})
		switch {
		case errors.Is(err, ddd.ErrRateLimited):
			f.log.Debug("trigger fetch rate limited", "title", m.Title)
			facts.TriggersMissing = true
		case err != nil:
			f.log.Error("trigger fetch failed", "title", m.Title, "err", err)
			facts.TriggersMissing = true
		}
	}
	fit := family.Fit(profile, facts)
	if !fit.Passed {
		return Result{}, false
	}
	m.Certification = cert
	if full, err := f.tmdb.Movie(ctx, m.TMDBID); err != nil {
		f.log.Error("fit movie fetch failed", "id", m.TMDBID, "err", err)
	} else {
		full.Certification = cert
		full.Genres = m.Genres
		full.Popularity = m.Popularity
		m = *full
	}
	if viewer.Region != "" && viewer.Region != f.tmdb.Region() {
		m.WatchRegion = viewer.Region
		if watch, err := f.tmdb.WatchProviders(ctx, "", m.TMDBID, viewer.Region); err != nil {
			f.log.Error("fit watch fetch failed", "id", m.TMDBID, "region", viewer.Region, "err", err)
			m.Availability, m.WatchURL, m.WatchUnknown = nil, "", true
		} else {
			m.Availability, m.WatchURL, m.WatchUnknown = watch.Availability, watch.URL, false
		}
	}
	hits := model.TagOwnership(m.Availability, viewer.Services...)
	boost, genreBoost, favored := family.Favored(profile, family.FilmFacts{
		Genres:    m.Genres,
		Cast:      personIDs(m.Cast),
		Directors: personIDs(m.Directors),
	})
	unverified := fit.Unverified
	for _, topic := range fit.Unanswered {
		unverified = append(unverified, "Nobody has said whether "+ddd.Whether(topic))
	}
	return Result{
		Movie:            m,
		Unverified:       unverified,
		ContentUnchecked: facts.TriggersMissing,
		RatingUnchecked:  facts.CertificationMissing,
		Penalty:          fit.Penalty,
		SubscriptionHits: hits,
		Boost:            boost,
		GenreBoost:       genreBoost,
		Favored:          favored,
	}, true
}
