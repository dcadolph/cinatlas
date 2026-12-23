package web

import (
	"net/http"
	"slices"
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

// eachService folds the plans and tiers of one service into one entry, which
// keeps the first plan's name and every way to watch. The services that need
// no extra payment come first.
func eachService(ways []model.Availability) []model.Availability {
	var out []model.Availability
	at := map[string]int{}
	for _, extra := range []bool{false, true} {
		for _, way := range ways {
			if way.Included() == extra {
				continue
			}
			family := model.ServiceFamily(way.Provider)
			i, ok := at[family]
			if !ok {
				at[family] = len(out)
				way.Kinds = slices.Clone(way.Kinds)
				out = append(out, way)
				continue
			}
			for _, kind := range way.Kinds {
				if !slices.Contains(out[i].Kinds, kind) {
					out[i].Kinds = append(out[i].Kinds, kind)
				}
			}
		}
	}
	return out
}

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

// parseMedia reads the media parameter: model.MediaTV for a series, empty for
// a film. It reports false for anything else.
func parseMedia(raw string) (string, bool) {
	switch raw {
	case "", "movie":
		return "", true
	case model.MediaTV:
		return model.MediaTV, true
	default:
		return "", false
	}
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
	media, ok := parseMedia(q.Get("media"))
	if !ok {
		http.Error(w, "media must be tv or empty", http.StatusBadRequest)
		return
	}
	m := model.Movie{TMDBID: id, Media: media, WatchRegion: region}
	watch, err := s.tmdb.WatchProviders(r.Context(), media, id, region)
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

// badgeAnswer is the badge endpoint's reply: for each title, the services
// whose subscription already covers it in the region.
type badgeAnswer struct {
	// Region is the two-letter country the answer applies to.
	Region string `json:"region"`
	// Movies maps a film id to its included services. Films with none, or
	// whose lookup failed, are absent.
	Movies map[string][]string `json:"movies"`
	// Shows maps a series id to its included services, on the same terms.
	Shows map[string][]string `json:"shows"`
}

// badgeTitle is one title a badge request asks about.
type badgeTitle struct {
	// media is model.MediaTV for a series, empty for a film.
	media string
	// id is the TMDB id within its medium.
	id int
}

// parseIDs reads a comma-separated list of positive ids, deduped in
// first-seen order. An empty list is allowed. It reports false for a bad id
// or more than maxBadgeIDs distinct ids.
func parseIDs(raw string) ([]int, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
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
	return ids, true
}

// parseBadgeTitles reads the film and series id lists of a badge request,
// requiring at least one title and at most maxBadgeIDs across both.
func parseBadgeTitles(movieIDs, showIDs string) ([]badgeTitle, bool) {
	movies, okMovies := parseIDs(movieIDs)
	shows, okShows := parseIDs(showIDs)
	total := len(movies) + len(shows)
	if !okMovies || !okShows || total == 0 || total > maxBadgeIDs {
		return nil, false
	}
	titles := make([]badgeTitle, 0, total)
	for _, id := range movies {
		titles = append(titles, badgeTitle{id: id})
	}
	for _, id := range shows {
		titles = append(titles, badgeTitle{media: model.MediaTV, id: id})
	}
	return titles, true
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

// handleWatchBadges answers which services cover each of a shelf of titles in
// one country, so poster cards can show what is on the viewer's services. The
// viewer's services never leave the browser: only ids and a country arrive,
// and the browser does the matching. Without a region the default applies.
func (s *Server) handleWatchBadges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	titles, ok := parseBadgeTitles(q.Get("ids"), q.Get("tv"))
	if !ok {
		http.Error(w, "ids and tv must hold 1 to 24 positive numbers in all, comma-separated",
			http.StatusBadRequest)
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
	answer := badgeAnswer{Region: region, Movies: map[string][]string{}, Shows: map[string][]string{}}
	var mu sync.Mutex
	failed := false
	sem := make(chan struct{}, badgeWorkers)
	var wg sync.WaitGroup
	for _, title := range titles {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		wg.Add(1)
		go func(t badgeTitle) {
			defer wg.Done()
			defer func() { <-sem }()
			watch, err := s.tmdb.WatchProviders(ctx, t.media, t.id, region)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.log.Error("badge watch fetch failed", "media", t.media, "id", t.id,
					"region", region, "err", err)
				failed = true
				return
			}
			names := includedServices(watch.Availability)
			if len(names) == 0 {
				return
			}
			if t.media == model.MediaTV {
				answer.Shows[strconv.Itoa(t.id)] = names
			} else {
				answer.Movies[strconv.Itoa(t.id)] = names
			}
		}(title)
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

// servicesMaxAge lets browsers and the edge reuse a country's service list
// for six hours. The list changes only when a service launches or closes.
const servicesMaxAge = "public, max-age=21600"

// servicesAnswer is the service list endpoint's reply.
type servicesAnswer struct {
	// Region is the country the list is for.
	Region string `json:"region"`
	// Services are the country's streaming services, most prominent first.
	Services []model.Service `json:"services"`
}

// handleWatchServices answers which streaming services exist in a country,
// for the picker viewers choose their own services from. Without a region the
// default applies.
func (s *Server) handleWatchServices(w http.ResponseWriter, r *http.Request) {
	region := s.tmdb.Region()
	if raw := r.URL.Query().Get("region"); raw != "" {
		var ok bool
		if region, ok = parseRegion(raw); !ok {
			http.Error(w, "region must be a two-letter country code", http.StatusBadRequest)
			return
		}
	}
	services, err := s.tmdb.WatchServices(r.Context(), region)
	if err != nil {
		s.log.Error("watch services fetch failed", "region", region, "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "the service list is unavailable right now", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", servicesMaxAge)
	w.Header().Set("X-Robots-Tag", "noindex")
	s.writeJSON(w, servicesAnswer{Region: region, Services: services})
}
