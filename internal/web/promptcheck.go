package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/throttle"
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
		s.shelves.subjectsChecked()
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
		key := s.prompts.slots[slot].Key
		// A slot asking the same question as an earlier one draws on the same
		// subjects, so its check is already done.
		if same := slices.IndexFunc(s.prompts.slots[:slot], func(sl promptSlot) bool { return sl.Key == key }); same >= 0 {
			passed[slot] = passed[same]
			continue
		}
		passed[slot] = make(map[string]bool, len(entries))
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			verdict, err := s.checkPromptPatiently(ctx, key, e, promptBusyWait)
			switch {
			case err != nil:
				s.log.Warn("prompt check failed", "slot", key,
					"subject", e.Name, "err", err)
			case !verdict.Pass:
				s.log.Info("prompt sits out", "slot", key,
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
func (s *Server) checkPromptPatiently(ctx context.Context, key string, e promptEntry,
	wait time.Duration) (promptVerdict, error) {
	for try := 1; ; try++ {
		verdict, err := s.checkPrompt(ctx, key, e)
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

// checkPrompt measures one subject's page against the minimum of the slot
// key names.
func (s *Server) checkPrompt(ctx context.Context, key string, e promptEntry) (promptVerdict, error) {
	switch key {
	case "place":
		return s.checkPlace(ctx, e.query())
	case "stood_in":
		return s.checkDoubles(e.query(), false), nil
	case "played_by":
		return s.checkDoubles(e.query(), true), nil
	case "person":
		return s.checkPerson(ctx, e.query())
	case "title":
		return s.checkTitle(ctx, e.query())
	}
	return promptVerdict{}, fmt.Errorf("unknown prompt slot %q", key)
}

// checkPlace counts the films the place page lists that a source confirms
// were shot there.
func (s *Server) checkPlace(ctx context.Context, query string) (promptVerdict, error) {
	result, err := s.locator.At(ctx, placeName(query), locate.AtQuery{Limit: 1})
	if err != nil {
		return promptVerdict{}, fmt.Errorf("place lookup failed: %w", err)
	}
	return promptVerdict{
		Pass:   placeMeetsFloor(result.Confirmed),
		Score:  result.Confirmed,
		Detail: fmt.Sprintf("%d films", result.Confirmed),
	}, nil
}

// checkDoubles counts the proven pairs the stand-ins page shows for a place:
// those filmed there, or with reverse, those set there.
func (s *Server) checkDoubles(query string, reverse bool) promptVerdict {
	pairs := s.stands.Count(placeName(query), reverse)
	return promptVerdict{
		Pass:   standInsMeetFloor(pairs),
		Score:  pairs,
		Detail: fmt.Sprintf("%d proven pairs", pairs),
	}
}

// checkPerson counts the titles on the person's focused globe that have a
// located pin at a confirmed place, and the countries those titles were
// filmed in, as Wikidata records their filming places and the pins that name
// a place item. It resolves the person and the credits the way the globe page
// does, but waits for every lookup.
func (s *Server) checkPerson(ctx context.Context, query string) (promptVerdict, error) {
	if s.countries == nil {
		return promptVerdict{}, fmt.Errorf("no country source")
	}
	req := &http.Request{URL: &url.URL{RawQuery: url.Values{"q": {query}}.Encode()}}
	id, err := s.resolveGlobePerson(ctx, req)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("person search failed: %w", err)
	}
	if id <= 0 {
		return promptVerdict{Detail: "no person found"}, nil
	}
	person, err := s.tmdb.Person(ctx, id)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("person fetch failed: %w", err)
	}
	credits := personGlobeCredits(person.Credits, actedOrDirected)
	credits = credits[:min(len(credits), focusedTitleCap)]

	var mu sync.Mutex
	titles, failed := 0, 0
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
			located, imdbID, err := s.creditLocated(ctx, c)
			if err != nil {
				mu.Lock()
				failed++
				mu.Unlock()
			}
			if located == nil {
				return
			}
			located = locate.Confirmed(located)
			var found []string
			pinned := false
			for _, loc := range located.Filming {
				if loc.Exact() {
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
	pass := personMeetsFloor(titles, len(countries))
	if !pass && failed > 0 {
		return promptVerdict{}, fmt.Errorf("%w: %d of %d titles", errLookupFailed, failed, len(credits))
	}
	return promptVerdict{
		Pass:   pass,
		Score:  titles,
		Detail: fmt.Sprintf("%d titles in %d countries", titles, len(countries)),
	}, nil
}

// checkTitle counts the confirmed filming places the title page lists and its
// proven stand-ins. It resolves the title the way the movie page does.
// A title not yet released or too explicit for the general pages sits out,
// whatever its page shows.
func (s *Server) checkTitle(ctx context.Context, query string) (promptVerdict, error) {
	data := pageData{Query: query}
	id, err := s.resolveMovieID(ctx, &http.Request{URL: &url.URL{}}, &data)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("title search failed: %w", err)
	}
	if id == 0 {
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
	explicit, err := s.explicitTitle(ctx, id, movie.IMDBID)
	if err != nil {
		return promptVerdict{}, err
	}
	if explicit {
		s.log.Info("prompt title explicit", "title", movie.Title)
		return promptVerdict{Detail: "explicit"}, nil
	}
	located, err := s.locateTitle(ctx, movie.IMDBID, movie.Genres)
	if err != nil {
		return promptVerdict{}, fmt.Errorf("title places lookup failed: %w", err)
	}
	located = locate.Confirmed(located)
	proven := len(s.stands.For(movie.IMDBID))
	return promptVerdict{
		Pass:   titleMeetsFloor(located) && proven > 0,
		Score:  len(located.Filming),
		Detail: fmt.Sprintf("%d places, %d stand-ins", len(located.Filming), proven),
	}, nil
}
