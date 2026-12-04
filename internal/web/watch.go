package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

// watchMaxAge lets browsers and the edge reuse a streaming answer briefly.
// The answer is keyed by its full URL, region included, so it never crosses
// countries.
const watchMaxAge = "public, max-age=600"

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
