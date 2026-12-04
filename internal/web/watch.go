package web

import (
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/model"
)

// watchMaxAge lets browsers and the edge reuse a streaming answer briefly.
// The answer is keyed by its full URL, region included, so it never crosses
// countries.
const watchMaxAge = "public, max-age=600"

// maxBadgeIDs caps the movies one badge lookup may ask about, about one
// poster shelf's worth.
const maxBadgeIDs = 24

// badgeWorkers bounds the upstream lookups one badge request runs at once.
const badgeWorkers = 6

// parseRegion normalizes a two-letter country code, reporting false for
// anything else.
func parseRegion(raw string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if len(code) != 2 {
		return "", false
	}
	for _, r := range code {
		if r < 'A' || r > 'Z' {
			return "", false
		}
	}
	return code, true
}

// handleWatchPanel renders the where-to-watch panel for one movie in one
// country, so the movie page can switch countries without a reload or a
// cookie the edge cache would ignore.
func (s *Server) handleWatchPanel(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := strconv.Atoi(q.Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "id must be a positive number", http.StatusBadRequest)
		return
	}
	region, ok := parseRegion(q.Get("region"))
	if !ok {
		http.Error(w, "region must be a two-letter country code", http.StatusBadRequest)
		return
	}
	m := model.Movie{TMDBID: id, WatchRegion: region}
	watch, err := s.tmdb.WatchProviders(r.Context(), id, region)
	if err != nil {
		s.log.Error("watch providers fetch failed", "id", id, "region", region, "err", err)
		m.WatchUnknown = true
		w.Header().Set("Cache-Control", "no-store")
	} else {
		m.Availability, m.WatchURL = watch.Availability, watch.URL
		w.Header().Set("Cache-Control", watchMaxAge)
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	s.render(w, http.StatusOK, "watchPanel", m)
}

// badgeAnswer is the badge endpoint's reply: for each movie id, the services
// whose subscription already covers it in the region.
type badgeAnswer struct {
	// Region is the two-letter country the answer applies to.
	Region string `json:"region"`
	// Movies maps a movie id to its included services. Movies with none, or
	// whose lookup failed, are absent.
	Movies map[string][]string `json:"movies"`
}

// parseIDs reads a comma-separated list of positive movie ids, deduped in
// first-seen order. It reports false for an empty list, a bad id, or more
// than maxBadgeIDs distinct ids.
func parseIDs(raw string) ([]int, bool) {
	seen := make(map[int]bool)
	ids := make([]int, 0, maxBadgeIDs)
	for _, part := range strings.Split(raw, ",") {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || id <= 0 {
			return nil, false
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) > maxBadgeIDs {
			return nil, false
		}
	}
	return ids, len(ids) > 0
}

// includedServices returns the names of the services whose subscription
// covers the title, in availability order.
func includedServices(av []model.Availability) []string {
	var names []string
	for _, a := range av {
		if a.Included() {
			names = append(names, a.Provider)
		}
	}
	return names
}

// handleWatchBadges answers which services cover each of a shelf of movies in
// one country, so poster cards can show what is on the viewer's services. The
// viewer's services never leave the browser: only ids and a country arrive,
// and the browser does the matching. Without a region the default applies.
func (s *Server) handleWatchBadges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ids, ok := parseIDs(q.Get("ids"))
	if !ok {
		http.Error(w, "ids must be 1 to 24 positive numbers, comma-separated", http.StatusBadRequest)
		return
	}
	region := s.tmdb.Region()
	if raw := q.Get("region"); raw != "" {
		if region, ok = parseRegion(raw); !ok {
			http.Error(w, "region must be a two-letter country code", http.StatusBadRequest)
			return
		}
	}
	ctx := r.Context()
	answer := badgeAnswer{Region: region, Movies: make(map[string][]string, len(ids))}
	var mu sync.Mutex
	failed := false
	sem := make(chan struct{}, badgeWorkers)
	var wg sync.WaitGroup
	for _, id := range ids {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			defer func() { <-sem }()
			watch, err := s.tmdb.WatchProviders(ctx, id, region)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.log.Error("badge watch fetch failed", "id", id, "region", region, "err", err)
				failed = true
				return
			}
			if names := includedServices(watch.Availability); len(names) > 0 {
				answer.Movies[strconv.Itoa(id)] = names
			}
		}(id)
	}
	wg.Wait()
	if failed || ctx.Err() != nil {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", watchMaxAge)
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	s.writeJSON(w, answer)
}
