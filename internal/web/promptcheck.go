package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/throttle"
)

// Each slot's minimum: what a subject's page must show for the subject to
// be picked.
const (
	// minPlaceFilms is how many films a place page must list.
	minPlaceFilms = 8
	// minDoubles is how many different places a stand-ins page must name.
	minDoubles = 5
	// minPersonTitles is how many titles with located pins a person's globe
	// must show.
	minPersonTitles = 8
	// minPersonCountries is how many countries those pins must span.
	minPersonCountries = 3
	// minTitlePlaces is how many filming places a title page must list.
	minTitlePlaces = 3
	// minTitleStandIns is how many filming places on a title page must have
	// played somewhere other than themselves.
	minTitleStandIns = 1
)

const (
	// promptCheckPause spaces prompt checks apart, as warm pages are, so a
	// check never bursts the sources it reads.
	promptCheckPause = time.Second
	// promptCheckHour is the hour of the prompt day the nightly check runs,
	// so the next day's pick follows a fresh check.
	promptCheckHour = 23
	// promptBusyWait is how long a check turned away by a busy source waits
	// before it asks again. A busy source says nothing about the page, so a
	// subject never sits out for one.
	promptBusyWait = 30 * time.Second
	// promptBusyTries is how many times a check asks a busy source before it
	// gives up on the subject for the night.
	promptBusyTries = 6
)

// CountryFinder names the countries a set of titles was filmed in.
type CountryFinder interface {
	// FilmingCountries returns the country item ids that the titles, given
	// as IMDB ids, were filmed in, joined with the countries of the place
	// items.
	FilmingCountries(ctx context.Context, imdbIDs, items []string) ([]string, error)
}

// promptVerdict is what one subject's page showed when checked.
type promptVerdict struct {
	// Pass reports whether the page met the slot's minimum.
	Pass bool
	// Score is the page's main count, which ranks candidates when pools are
	// built.
	Score int
	// Detail says what the page showed, for the log.
	Detail string
}

// UseCountries sets the country source the person prompt check counts
// countries with. Without one, every person prompt fails its check.
func (s *Server) UseCountries(countries CountryFinder) {
	s.countries = countries
}

// UsePromptHistory loads the home prompt history from path and saves it
// there from now on.
func (s *Server) UsePromptHistory(path string) error {
	return s.prompts.useFile(path)
}

// RunPrompts checks every home prompt subject now and again each night at
// promptCheckHour in the prompt time zone, until ctx ends.
func (s *Server) RunPrompts(ctx context.Context) {
	for {
		s.CheckPrompts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(nextPromptCheck(time.Now(), s.prompts.zone))):
		}
	}
}

// nextPromptCheck returns the first promptCheckHour after now in zone.
func nextPromptCheck(now time.Time, zone *time.Location) time.Time {
	local := now.In(zone)
	next := time.Date(local.Year(), local.Month(), local.Day(), promptCheckHour, 0, 0, 0, zone)
	if !next.After(local) {
		next = time.Date(local.Year(), local.Month(), local.Day()+1, promptCheckHour, 0, 0, 0, zone)
	}
	return next
}

// CheckPrompts audits the curated places, then checks every subject in every
// slot against live data, one at a time, and hands the board the ones that
// passed. A subject that fails is
// logged and sits out until the next check. It stays in its pool.
func (s *Server) CheckPrompts(ctx context.Context) {
	start := time.Now()
	s.auditPlaces(ctx)
	var passed [promptSlots]map[string]bool
	for slot, entries := range s.prompts.pools {
		passed[slot] = make(map[string]bool, len(entries))
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			verdict, err := s.checkPromptPatiently(ctx, slot, e, promptBusyWait)
			switch {
			case err != nil:
				s.log.Warn("prompt check failed", "slot", homePromptSlots[slot].Key,
					"subject", e.Name, "err", err)
			case !verdict.Pass:
				s.log.Info("prompt sits out", "slot", homePromptSlots[slot].Key,
					"subject", e.Name, "shows", verdict.Detail)
			default:
				passed[slot][e.Name] = true
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(promptCheckPause):
			}
		}
	}
	s.prompts.setPassed(passed)
	s.log.Info("prompts checked", "place", len(passed[0]), "stood_in", len(passed[1]),
		"played_by", len(passed[2]), "person", len(passed[3]), "title", len(passed[4]),
		"took", time.Since(start).Round(time.Second))
}

// checkPromptPatiently checks one subject, asking again after wait each time
// a throttled source turns the check away as too busy, up to promptBusyTries
// times.
func (s *Server) checkPromptPatiently(ctx context.Context, slot int, e promptEntry,
	wait time.Duration) (promptVerdict, error) {
	for try := 1; ; try++ {
		verdict, err := s.checkPrompt(ctx, slot, e)
		if !errors.Is(err, throttle.ErrBusy) || try == promptBusyTries {
			return verdict, err
		}
		select {
		case <-ctx.Done():
			return promptVerdict{}, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// checkPrompt measures one subject's page against its slot's minimum.
func (s *Server) checkPrompt(ctx context.Context, slot int, e promptEntry) (promptVerdict, error) {
	switch homePromptSlots[slot].Key {
	case "place":
		return s.checkPlace(ctx, e.query())
	case "stood_in":
		return s.checkDoubles(ctx, e.query(), false)
	case "played_by":
		return s.checkDoubles(ctx, e.query(), true)
	case "person":
		return s.checkPerson(ctx, e.query())
	case "title":
		return s.checkTitle(ctx, e.query())
	}
	return promptVerdict{}, fmt.Errorf("unknown prompt slot %d", slot)
}

// checkPlace counts the films the place page lists.
func (s *Server) checkPlace(ctx context.Context, query string) (promptVerdict, error) {
	result, err := s.locator.At(ctx, placeName(query), locate.AtQuery{Limit: 1})
	if err != nil {
		return promptVerdict{}, fmt.Errorf("place lookup failed: %w", err)
	}
	return promptVerdict{
		Pass:   result.Total >= minPlaceFilms,
		Score:  result.Total,
		Detail: fmt.Sprintf("%d films", result.Total),
	}, nil
}

// checkDoubles counts the different places the stand-ins page names: the
// places the subject played, or with reverse, the places that played it.
func (s *Server) checkDoubles(ctx context.Context, query string, reverse bool) (promptVerdict, error) {
	stands, err := s.locator.Doubles(ctx, placeName(query), reverse)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("doubles lookup failed: %w", err)
	}
	places := make(map[string]bool, len(stands))
	for _, st := range stands {
		if reverse {
			places[st.Shot] = true
		} else {
			places[st.Played] = true
		}
	}
	return promptVerdict{
		Pass:   len(places) >= minDoubles,
		Score:  len(places),
		Detail: fmt.Sprintf("%d places", len(places)),
	}, nil
}

// checkPerson counts the titles on the person's focused globe that have a
// located pin, and the countries those titles were filmed in, as Wikidata
// records their filming places and the pins that name a place item. It
// resolves the person
// and the credits the way the globe page does, but waits for every lookup.
func (s *Server) checkPerson(ctx context.Context, query string) (promptVerdict, error) {
	if s.countries == nil {
		return promptVerdict{}, fmt.Errorf("no country source")
	}
	req := &http.Request{URL: &url.URL{RawQuery: url.Values{"q": {query}}.Encode()}}
	id, ok := s.resolveGlobePerson(ctx, req)
	if !ok {
		return promptVerdict{Detail: "no person found"}, nil
	}
	person, err := s.tmdb.Person(ctx, id)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("person fetch failed: %w", err)
	}
	credits := personGlobeCredits(person.Credits)
	credits = credits[:min(len(credits), focusedTitleCap)]

	var mu sync.Mutex
	titles := 0
	var imdbIDs, items []string
	sem := make(chan struct{}, globeWorkers)
	var wg sync.WaitGroup
	for _, credit := range credits {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		wg.Add(1)
		go func(c model.Credit) {
			defer wg.Done()
			defer func() { <-sem }()
			located, imdbID, ok := s.creditLocated(ctx, c)
			if !ok || located == nil {
				return
			}
			var found []string
			pinned := false
			for _, loc := range located.Filming {
				if loc.Resolved {
					pinned = true
					if loc.Item != "" {
						found = append(found, loc.Item)
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if pinned {
				titles++
				imdbIDs = append(imdbIDs, imdbID)
				items = append(items, found...)
			}
		}(credit)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return promptVerdict{}, err
	}

	countries, err := s.countries.FilmingCountries(ctx, imdbIDs, items)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("country lookup failed: %w", err)
	}
	return promptVerdict{
		Pass:   titles >= minPersonTitles && len(countries) >= minPersonCountries,
		Score:  titles,
		Detail: fmt.Sprintf("%d titles in %d countries", titles, len(countries)),
	}, nil
}

// checkTitle counts the filming places the title page lists and those that
// played somewhere else. It resolves the title the way the movie page does.
// A title not yet released sits out, whatever its page shows.
func (s *Server) checkTitle(ctx context.Context, query string) (promptVerdict, error) {
	data := pageData{Query: query}
	id, ok := s.resolveMovieID(ctx, &http.Request{URL: &url.URL{}}, &data)
	if !ok {
		return promptVerdict{Detail: "no title found"}, nil
	}
	movie, err := s.tmdb.Movie(ctx, id)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("title fetch failed: %w", err)
	}
	if movie.IMDBID == "" {
		return promptVerdict{Detail: "no IMDB id"}, nil
	}
	today := time.Now().In(s.prompts.zone).Format(time.DateOnly)
	if movie.ReleaseDate == "" || movie.ReleaseDate > today {
		return promptVerdict{Detail: "not released"}, nil
	}
	if animated(movie.Genres) {
		return promptVerdict{Detail: "animated"}, nil
	}
	located, err := s.locateTitle(ctx, movie.IMDBID)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("title places lookup failed: %w", err)
	}
	return promptVerdict{
		Pass:   len(located.Filming) >= minTitlePlaces && len(located.StandIns) >= minTitleStandIns,
		Score:  len(located.Filming),
		Detail: fmt.Sprintf("%d places, %d stand-ins", len(located.Filming), len(located.StandIns)),
	}, nil
}
