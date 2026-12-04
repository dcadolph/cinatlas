package web

import (
	"net/http"
	"strings"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/family"
	"github.com/dcadolph/cinatlas/internal/fitfind"
)

// fitGenres lists the TMDB genre names offered as soft vetoes.
var fitGenres = []string{
	"Horror", "Thriller", "Music", "Romance", "Documentary",
	"Science Fiction", "Animation", "War", "Western",
}

// fitData is everything the fit page render needs.
type fitData struct {
	// ProfileParam is the encoded profile echoed into share links.
	ProfileParam string
	// Profile is the decoded profile, nil before one is built.
	Profile *family.Profile
	// Categories groups the curated hard vetoes for the builder.
	Categories []ddd.Category
	// Genres lists the genre names offered as soft vetoes.
	Genres []string
	// Results are the passing films, best fit first.
	Results []fitfind.Result
	// Excluded counts the candidates that failed someone's constraints.
	Excluded int
	// Services is the comma-separated streaming services the family has.
	Services string
	// ContentChecks reports whether a trigger source is wired, so the page can
	// say when hard vetoes could not be verified at all.
	ContentChecks bool
	// Error is a human-readable failure to show instead of results.
	Error string
}

// handleFit renders the family fit page: a profile builder, and when a profile
// arrives, the films that pass every member's constraints.
func (s *Server) handleFit(w http.ResponseWriter, r *http.Request) {
	data := fitData{Categories: ddd.Catalog, Genres: fitGenres, ContentChecks: s.triggers != nil}
	data.Services = strings.TrimSpace(r.URL.Query().Get("services"))
	param := strings.TrimSpace(r.URL.Query().Get("p"))
	if param == "" {
		s.render(w, http.StatusOK, "fit.html", data)
		return
	}
	profile, err := family.DecodeProfile(param)
	if err != nil {
		s.log.Error("profile decode failed", "err", err)
		data.Error = "That profile link is malformed. Rebuild it below."
		s.render(w, http.StatusBadRequest, "fit.html", data)
		return
	}
	data.ProfileParam = param
	data.Profile = &profile

	region, _ := parseRegion(r.URL.Query().Get("region"))
	viewer := fitfind.Viewer{Services: splitServices(data.Services), Region: region}
	results, excluded, err := s.finder.Find(r.Context(), profile, viewer)
	if err != nil {
		s.log.Error("fit discover failed", "err", err)
		data.Error = "Film search failed. Try again."
		s.render(w, http.StatusBadGateway, "fit.html", data)
		return
	}
	data.Results, data.Excluded = results, excluded
	s.render(w, http.StatusOK, "fit.html", data)
}

// maxSuggest caps the people returned by one favorites lookup.
const maxSuggest = 6

// maxSuggestQuery caps the typed text a favorites lookup forwards.
const maxSuggestQuery = 80

// suggestion is one person offered in the favorites picker.
type suggestion struct {
	// ID is the TMDB person identifier stored in the profile.
	ID int `json:"id"`
	// Name is the display name.
	Name string `json:"name"`
	// Photo is the profile image, empty when none exists.
	Photo string `json:"photo,omitempty"`
	// Known is a notable title that tells same-named people apart.
	Known string `json:"known,omitempty"`
}

// handlePeopleSuggest answers the favorites picker with actors matching the typed
// text, best match first. Only people known for acting are offered, since a favorite
// counts when it appears in a film's cast.
func (s *Server) handlePeopleSuggest(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > maxSuggestQuery {
		q = string([]rune(q)[:maxSuggestQuery])
	}
	out := []suggestion{}
	if len([]rune(q)) < 2 {
		s.writeJSON(w, out)
		return
	}
	people, err := s.tmdb.SearchPerson(r.Context(), q)
	if err != nil {
		s.log.Error("people suggest failed", "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "lookup failed", http.StatusBadGateway)
		return
	}
	for _, p := range people {
		if p.KnownFor != "Acting" {
			continue
		}
		out = append(out, suggestion{ID: p.TMDBID, Name: p.Name, Photo: p.PhotoURL, Known: p.KnownTitle})
		if len(out) == maxSuggest {
			break
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	s.writeJSON(w, out)
}

// splitServices parses the comma-separated services parameter into clean tokens.
func splitServices(services string) []string {
	parts := strings.Split(services, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
