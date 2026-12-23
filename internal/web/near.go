package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// nearEnough is how many titles a circle needs before the next wider one
	// is not tried.
	nearEnough = 5
	// nearFilms caps the titles the page shows.
	nearFilms = 24
	// nearPlaces caps the places the page links.
	nearPlaces = 6
	// nearBlurKM is how far rounding can move a visitor's own spot, so no
	// shorter distance is claimed.
	nearBlurKM = 8
)

// nearRings are the distances tried in turn, in kilometers.
var nearRings = []float64{50, 100, 250}

// NearFinder finds titles by where they were shot.
type NearFinder interface {
	// PointsKnown reports whether it knows yet where places are.
	PointsKnown() bool
	// Around returns every title shot within km of a point, most famous
	// first, each with its nearest filming place.
	Around(lat, lon, km float64) []wikidata.NearFilm
	// PlacesAround returns up to n places within km of a point with at least
	// atLeast titles, most filmed first.
	PlacesAround(lat, lon, km float64, atLeast, n int) []wikidata.NearPlace
	// Landmark returns where the place a name means is, false when no place
	// has the name.
	Landmark(ctx context.Context, name string) (wikidata.Landmark, bool, error)
}

// UseNear sets what finds titles near a point. Without it the near page says
// the places are still loading.
func (s *Server) UseNear(n NearFinder) {
	s.near = n
}

// nearTitle is one title shot near a point.
type nearTitle struct {
	model.Movie
	// Where names its nearest filming place and how far away that is.
	Where string
}

// nearPlace is one place near a point.
type nearPlace struct {
	wikidata.Address
	// Away says how far off it is.
	Away string
}

// nearPage is what the near page shows.
type nearPage struct {
	// Canonical is the page's full address.
	Canonical string
	// Query is the city typed.
	Query string
	// Heading names the point the titles are near, empty before one is given.
	Heading string
	// Line says how many titles there are and how far out they go.
	Line string
	// Titles are the titles, best known first.
	Titles []nearTitle
	// Places are the most filmed places around.
	Places []nearPlace
	// Error is a failure to show in place of the titles.
	Error string
}

// nearLoading is the answer while places have no coordinates yet.
const nearLoading = "The places are still loading. Try again in a minute."

// handleNear shows the near page, with what was shot around a city when one
// is typed. A country or a state leads to its own page, since its middle is
// near nothing in particular.
func (s *Server) handleNear(w http.ResponseWriter, r *http.Request) {
	query := placeName(r.URL.Query().Get("q"))
	page := nearPage{Canonical: siteURL + "/near", Query: query}
	if query == "" {
		s.render(w, http.StatusOK, "near.html", page)
		return
	}
	if s.near == nil || !s.near.PointsKnown() {
		page.Error = nearLoading
		w.Header().Set("Retry-After", addressRetry)
		s.render(w, http.StatusServiceUnavailable, "near.html", page)
		return
	}
	mark, found, err := s.near.Landmark(r.Context(), query)
	switch {
	case err != nil:
		s.log.Warn("near place lookup failed", "place", query, "err", err)
		page.Error = "That lookup did not come back. Try again."
		s.render(w, http.StatusBadGateway, "near.html", page)
	case !found:
		page.Error = fmt.Sprintf("We could not find %q on the map. Check the spelling, or try a bigger city nearby.", query)
		s.render(w, http.StatusNotFound, "near.html", page)
	case mark.Wide && mark.Path != "":
		http.Redirect(w, r, mark.Path, http.StatusFound)
	case mark.Wide:
		page.Error = fmt.Sprintf("%s covers too much ground to be near. Name a city in it.", mark.Name)
		s.render(w, http.StatusNotFound, "near.html", page)
	default:
		s.fillNear(r.Context(), &page, mark.Lat, mark.Lon, mark.Name)
		s.render(w, http.StatusOK, "near.html", page)
	}
}

// handleNearHere answers with what was shot around the visitor, as a piece of
// the near page. The location comes in the body, so it is in no address, and
// it is never stored or logged.
func (s *Server) handleNearHere(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	lat, okLat := roundedDegrees(r.PostFormValue("lat"), 90)
	lon, okLon := roundedDegrees(r.PostFormValue("lon"), 180)
	var page nearPage
	if !okLat || !okLon {
		page.Error = "That location did not come through. Type a city instead."
		s.render(w, http.StatusBadRequest, "nearResults", page)
		return
	}
	if s.near == nil || !s.near.PointsKnown() {
		page.Error = nearLoading
		w.Header().Set("Retry-After", addressRetry)
		s.render(w, http.StatusServiceUnavailable, "nearResults", page)
		return
	}
	s.fillNear(r.Context(), &page, lat, lon, "")
	s.render(w, http.StatusOK, "nearResults", page)
}

// roundedDegrees reads a coordinate no further than limit from zero, rounded
// to a tenth of a degree.
func roundedDegrees(text string, limit float64) (float64, bool) {
	v, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(v) || math.Abs(v) > limit {
		return 0, false
	}
	return math.Round(v*10) / 10, true
}

// fillNear puts what was shot around a point on the page. An empty name means
// the point is the visitor's own, known only roughly.
func (s *Server) fillNear(ctx context.Context, page *nearPage, lat, lon float64, name string) {
	all := s.near.Around(lat, lon, nearRings[len(nearRings)-1])
	found, km := nearestRing(all)
	page.Heading = "Shot near " + name
	if name == "" {
		page.Heading = "Shot near you"
	}
	page.Line = nearLine(all, len(found), km)
	found = found[:min(len(found), nearFilms)]
	hits := make([]wikidata.Film, len(found))
	for i, f := range found {
		hits[i] = f.Film
	}
	for i, movie := range locate.Enrich(ctx, s.tmdb, hits) {
		where := found[i].Place
		if away := nearAway(found[i].KM, name == ""); away != "" {
			where += ", " + away
		}
		page.Titles = append(page.Titles, nearTitle{Movie: movie, Where: where})
	}
	for _, p := range s.near.PlacesAround(lat, lon, km, 1, nearPlaces) {
		page.Places = append(page.Places, nearPlace{Address: p.Address, Away: nearAway(p.KM, name == "")})
	}
}

// nearestRing returns the titles in the smallest ring that has enough of
// them, or in the widest, and that ring's distance.
func nearestRing(all []wikidata.NearFilm) ([]wikidata.NearFilm, float64) {
	for _, km := range nearRings[:len(nearRings)-1] {
		if found := within(all, km); len(found) >= nearEnough {
			return found, km
		}
	}
	return all, nearRings[len(nearRings)-1]
}

// within returns the titles no further than km, in order.
func within(all []wikidata.NearFilm, km float64) []wikidata.NearFilm {
	var out []wikidata.NearFilm
	for _, f := range all {
		if f.KM <= km {
			out = append(out, f)
		}
	}
	return out
}

// nearLine says how many titles are within km, and why the page looked that
// far.
func nearLine(all []wikidata.NearFilm, count int, km float64) string {
	if count == 0 {
		return fmt.Sprintf("Nothing on record within %s. Records are thin outside film hubs.", model.FormatKM(km))
	}
	titles := "movies and series"
	if count == 1 {
		titles = "movie or series"
	}
	line := fmt.Sprintf("%s %s shot within %s.", model.FormatCount(count), titles, model.FormatKM(km))
	if count > nearFilms {
		line += fmt.Sprintf(" These are the %d best known.", nearFilms)
	}
	if first := nearRings[0]; km > first {
		few := "None are"
		if n := len(within(all, first)); n == 1 {
			few = "Only 1 is"
		} else if n > 1 {
			few = fmt.Sprintf("Only %d are", n)
		}
		line += fmt.Sprintf(" %s within %s, so we looked further.", few, model.FormatKM(first))
	}
	return line
}

// nearAway says how far off something is. A visitor's own spot is known only
// roughly, so its distances are too. A place under a kilometer from a named
// one is that place, and gets no distance. The number and its unit stay on one
// line.
func nearAway(km float64, own bool) string {
	switch {
	case own && km < nearBlurKM:
		return "within 10\u00a0km"
	case own:
		return "about " + oneLine(model.FormatKM(km)) + " away"
	case km < 1:
		return ""
	}
	return oneLine(model.FormatKM(km)) + " away"
}

// oneLine keeps text from breaking across lines.
func oneLine(text string) string {
	return strings.ReplaceAll(text, " ", "\u00a0")
}
