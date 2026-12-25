package web

import (
	"net/http"
	"strings"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/family"
	"github.com/dcadolph/cinatlas/internal/fitfind"
	"github.com/dcadolph/cinatlas/internal/model"
)

// fitGenres lists the TMDB genre names offered as soft vetoes.
var fitGenres = []string{
	"Horror", "Thriller", "Music", "Romance", "Documentary",
	"Science Fiction", "Animation", "War", "Western",
}

// fitFavoriteGenres lists the TMDB movie genre names offered as favorites.
var fitFavoriteGenres = []string{
	"Action", "Adventure", "Animation", "Comedy", "Crime", "Documentary", "Drama",
	"Family", "Fantasy", "History", "Horror", "Music", "Mystery", "Romance",
	"Science Fiction", "Thriller", "War", "Western",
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
	// FavoriteGenres lists the genre names offered as favorites.
	FavoriteGenres []string
	// Results are the passing films, best fit first.
	Results []fitfind.Result
	// Excluded counts the candidates that failed someone's constraints.
	Excluded int
	// Unchecked counts the passing films whose content lookup failed.
	Unchecked int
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
	data := fitData{
		Categories:     ddd.Catalog,
		Genres:         fitGenres,
		FavoriteGenres: fitFavoriteGenres,
		ContentChecks:  s.triggers != nil,
	}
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
	unrated := false
	for _, r := range results {
		unrated = unrated || r.RatingUnchecked
		if r.ContentUnchecked {
			data.Unchecked++
		}
	}
	if data.Unchecked > 0 || unrated {
		w.Header().Set("Cache-Control", "no-store")
	}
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

// handlePeopleSuggest answers the favorites pickers with people matching the typed
// text, best match first. The actor picker offers only people known for acting, since
// a favorite actor counts when they appear in a film's cast. The director picker, with
// role=director, offers people known for directing first and then everyone else,
// because many directors are filed under acting or writing.
func (s *Server) handlePeopleSuggest(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > maxSuggestQuery {
		q = string([]rune(q)[:maxSuggestQuery])
	}
	if len([]rune(q)) < 2 {
		s.writeJSON(w, []suggestion{})
		return
	}
	people, err := s.tmdb.SearchPerson(r.Context(), q)
	if err != nil {
		s.log.Error("people suggest failed", "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "lookup failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	s.writeJSON(w, suggestPeople(people, r.URL.Query().Get("role") == "director"))
}

// suggestPeople picks and orders the people a favorites picker offers, capped at
// maxSuggest. Directors come first and everyone else follows when director is set;
// otherwise only actors are kept.
func suggestPeople(people []model.Person, director bool) []suggestion {
	var first, rest []model.Person
	for _, p := range people {
		switch {
		case director && p.KnownFor == "Directing":
			first = append(first, p)
		case director:
			rest = append(rest, p)
		case p.KnownFor == "Acting":
			first = append(first, p)
		}
	}
	out := []suggestion{}
	for _, p := range append(first, rest...) {
		if len(out) == maxSuggest {
			break
		}
		out = append(out, suggestion{ID: p.TMDBID, Name: p.Name, Photo: p.PhotoURL, Known: p.KnownTitle})
	}
	return out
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
