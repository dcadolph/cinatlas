package web

import (
	"net/http"
	"strconv"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

// placeFilmsMaxAge lets browsers and the edge keep one page of a place's
// titles for an hour, since a place's list changes rarely.
const placeFilmsMaxAge = "public, max-age=3600"

// placeFilm is one title in a place's films answer: what the place page needs
// to draw its card and ask where it streams.
type placeFilm struct {
	// Key names the title for streaming lookups: its TMDB id for a film, "tv"
	// and the id for a series, or empty when TMDB does not know the title.
	Key string `json:"key"`
	// Link is the title's page on this site, or its IMDb page when TMDB does
	// not know the title.
	Link string `json:"link"`
	// Title is the title's name.
	Title string `json:"title"`
	// Year is the first release year, zero when unknown.
	Year int `json:"year,omitempty"`
	// Poster is the poster image, empty when none exists.
	Poster string `json:"poster,omitempty"`
	// Category links the Wikipedia category that alone records the title here,
	// empty when more than a category does.
	Category string `json:"category,omitempty"`
	// Contradicted reports a title whose article names other places.
	Contradicted bool `json:"contradicted,omitempty"`
}

// placeFilmsAnswer is one page of a place's titles, most famous first unless
// sorted otherwise.
type placeFilmsAnswer struct {
	// Total counts every title the place lists under the chosen decade.
	Total int `json:"total"`
	// Films holds this page's titles, in order.
	Films []placeFilm `json:"films"`
}

// handlePlaceFilms answers one page of the titles filmed at a place as JSON,
// so the place page can walk the list in the browser and keep only what the
// viewer can stream. The viewer's services never reach the server.
func (s *Server) handlePlaceFilms(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	place := placeName(q.Get("q"))
	if place == "" {
		http.Error(w, "q must name a place", http.StatusBadRequest)
		return
	}
	offset := 0
	if raw := q.Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			http.Error(w, "offset must be a whole number, zero or more", http.StatusBadRequest)
			return
		}
		offset = n
	}
	decade, _ := strconv.Atoi(q.Get("decade"))
	result, err := s.locator.At(r.Context(), place, locate.AtQuery{
		Offset: offset,
		Limit:  maxPlaceMovies,
		Sort:   q.Get("sort"),
		Decade: decade,
	})
	if err != nil {
		s.log.Error("place films failed", "place", place, "offset", offset, "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "place lookup failed", http.StatusBadGateway)
		return
	}
	answer := placeFilmsAnswer{Total: result.Total, Films: make([]placeFilm, 0, len(result.Movies))}
	for i, m := range result.Movies {
		film := toPlaceFilm(m)
		film.Contradicted = offset+i >= result.Counted
		answer.Films = append(answer.Films, film)
	}
	w.Header().Set("Cache-Control", placeFilmsMaxAge)
	w.Header().Set("X-Robots-Tag", "noindex")
	s.writeJSON(w, answer)
}

// toPlaceFilm converts a title to its entry in a place's films answer.
func toPlaceFilm(m model.Movie) placeFilm {
	film := placeFilm{Title: m.Title, Year: m.Year, Poster: m.PosterURL, Link: m.IMDBURL, Category: m.CategoryURL}
	if m.TMDBID > 0 {
		film.Link = m.Path()
		film.Key = strconv.Itoa(m.TMDBID)
		if m.IsTV() {
			film.Key = "tv" + film.Key
		}
	}
	return film
}
