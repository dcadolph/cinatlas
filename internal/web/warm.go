package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// warmPause spaces warm pages apart so a warm pass never bursts the
	// sources it reads, which turn a burst away. Nobody waits on it, so slow
	// is fine.
	warmPause = 2 * time.Second
	// warmIdleCheck is how often a warm pass checks whether a globe's title
	// lookups have finished.
	warmIdleCheck = time.Second
)

// warmPages lists the pages a first-time visitor reaches in one click: the
// home page, the day's prompts, the place behind every pin the home globe
// carries as of now, the stand-ins examples, and the back room's shelves. None
// of them asks the content warning service, whose monthly quota is small.
func warmPages(now time.Time, prompts []homePrompt) []string {
	pages := []string{
		"/",
		"/doubles?q=Berlin",
		"/doubles?q=Toronto",
	}
	for _, p := range prompts {
		pages = append(pages, p.URL)
	}
	for _, spot := range buildHomePins(now, nil).Spots {
		pages = append(pages, spot.Place)
	}
	return append(pages, sinShelfPaths()...)
}

// warmPeople lists the names the search boxes suggest, matching hints.js, so
// their person pages and filming globes are ready before anyone asks.
func warmPeople() []string {
	return []string{
		"Steve Carell", "Bryan Cranston", "Leonardo DiCaprio", "Christian Bale",
		"Natalie Portman", "Margot Robbie", "Cillian Murphy", "Emma Stone",
	}
}

// Warm builds the warm pages and the suggested people's pages and globes once
// now and again every interval until ctx ends, so the response cache already
// holds what a first visit needs after a deploy empties it. Pages are built one
// at a time through the site's own routes, never over the network.
func (s *Server) Warm(ctx context.Context, interval time.Duration) {
	routes := s.Routes()
	for {
		start := time.Now()
		built := s.warmOnce(ctx, routes, warmPause)
		s.log.Info("cache warmed", "pages", built, "took", time.Since(start).Round(time.Second))
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// promptPersonSlot is the home prompt slot that names a person, whose globe
// is warmed with the suggested people's.
const promptPersonSlot = 3

// warmOnce builds every warm page once, waiting pause between pages, and
// returns how many answered OK.
func (s *Server) warmOnce(ctx context.Context, routes http.Handler, pause time.Duration) int {
	prompts := s.prompts.today(time.Now())
	paths := warmPages(time.Now(), prompts)
	names := warmPeople()
	if person := prompts[promptPersonSlot].Subject; !slices.Contains(names, person) {
		names = append(names, person)
	}
	for _, name := range names {
		people, err := s.tmdb.SearchPerson(ctx, name)
		if err != nil || len(people) == 0 {
			s.log.Warn("warm person search failed", "name", name, "err", err)
			continue
		}
		id := people[0].TMDBID
		paths = append(paths, personPath(id), "/globe/pins?person="+strconv.Itoa(id))
	}
	built := 0
	for i, path := range paths {
		if i > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
		}
		if ctx.Err() != nil {
			return built
		}
		rec := warmGet(ctx, routes, path)
		if to := rec.Header().Get("Location"); rec.Code == http.StatusMovedPermanently && to != "" {
			rec = warmGet(ctx, routes, to)
		}
		if strings.HasPrefix(path, "/globe/pins") {
			s.waitIdle(ctx, pinsWorkTimeout, warmIdleCheck)
		}
		if rec.Code != http.StatusOK {
			s.log.Warn("warm page failed", "path", path, "status", rec.Code)
			continue
		}
		built++
	}
	return built
}

// warmGet asks the site's own routes for one page.
func warmGet(ctx context.Context, routes http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
	return rec
}

// waitIdle waits until no title lookup or refresh is running, checking every
// interval, so a warm pass lets one globe's lookups finish before the next
// globe starts its own. It returns early when ctx ends or limit passes.
func (s *Server) waitIdle(ctx context.Context, limit, every time.Duration) {
	deadline := time.Now().Add(limit)
	for s.titleLookups.inFlight() > 0 || s.refreshes() > 0 {
		if !time.Now().Before(deadline) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
