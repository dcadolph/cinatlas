package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// addressRetry is how many seconds a visitor waits before asking again for a
// place page while the places are still loading.
const addressRetry = "60"

// PlaceAddresses finds places by address and addresses by place.
type PlaceAddresses interface {
	// AddressBySlug returns the place an address leads to, whose own address
	// may be another. Ready is false while no address can be known yet.
	AddressBySlug(slug string) (addr wikidata.Address, found, ready bool)
	// AddressFor returns the address of the one place a name means, false
	// when it means none or several.
	AddressFor(ctx context.Context, name string) (wikidata.Address, bool, error)
	// AlsoNamed returns the other places that share a place's name, the one
	// its plain address leads to first.
	AlsoNamed(item string) []wikidata.Address
	// Nearby returns up to n places within km of a place with at least
	// atLeast titles, most filmed first.
	Nearby(item string, atLeast int, km float64, n int) []wikidata.NearPlace
	// Similar returns up to n places with at least atLeast titles whose names
	// are a slip or two from name, most filmed first.
	Similar(name string, atLeast, n int) []wikidata.Address
}

// UsePlaceAddresses sets where place addresses come from. Without them every
// place page stays at its search address.
func (s *Server) UsePlaceAddresses(a PlaceAddresses) {
	s.addresses = a
}

// placeLink is a place's name and the page that lists its films.
type placeLink struct {
	// Name is the place's name.
	Name string
	// URL is the place's page.
	URL string
}

// placeView is the place a page lists and where that page lives.
type placeView struct {
	// Key finds the place's films: its item id, or its name as searched.
	Key string
	// Name is the name shown.
	Name string
	// Path is the page's address without parameters.
	Path string
	// Query is the searched name when the page has no address of its own,
	// carried as the q parameter.
	Query string
	// Also links the other places that share the name.
	Also []placeLink
	// Under names the countries a disputed place is listed under, such as
	// "Russia and Ukraine", empty for any other place.
	Under string
}

// url returns the page's address with params, leaving out the empty ones.
func (v placeView) url(params url.Values) string {
	kept := url.Values{}
	if v.Query != "" {
		kept.Set("q", v.Query)
	}
	for name, values := range params {
		if len(values) > 0 && values[0] != "" {
			kept.Set(name, values[0])
		}
	}
	if len(kept) == 0 {
		return v.Path
	}
	return v.Path + "?" + kept.Encode()
}

// placeParams are the parameters a place page carries to its new address.
func placeParams(r *http.Request) url.Values {
	q, out := r.URL.Query(), url.Values{}
	for _, name := range []string{"sort", "decade", "page", "mine"} {
		out.Set(name, q.Get(name))
	}
	return out
}

// handlePlace answers a searched place. A name that means one place leads to
// that place's own address, and any other shows its films here. With no place
// named it shows the Places page, which asks for one.
func (s *Server) handlePlace(w http.ResponseWriter, r *http.Request) {
	query := placeName(r.URL.Query().Get("q"))
	if query == "" {
		s.handlePlaces(w)
		return
	}
	if s.addresses != nil {
		addr, ok, err := s.addresses.AddressFor(r.Context(), query)
		if err != nil {
			s.log.Warn("place address failed", "place", query, "err", err)
		}
		if ok {
			w.Header().Set("Cache-Control", staticMaxAge)
			to := placeView{Path: addr.Path()}.url(placeParams(r))
			http.Redirect(w, r, to, http.StatusMovedPermanently)
			return
		}
	}
	view := placeView{Key: query, Name: query, Path: "/place", Query: query}
	for _, n := range s.placeAlso(r.Context(), query) {
		view.Also = append(view.Also, placeLink{Name: n.Name, URL: "/place?q=" + url.QueryEscape(n.Name)})
	}
	s.renderPlace(w, r, view)
}

// handlePlaceAddress answers a place's own address.
func (s *Server) handlePlaceAddress(w http.ResponseWriter, r *http.Request) {
	if s.addresses == nil {
		s.handleNotFound(w, r)
		return
	}
	addr, found, ready := s.addresses.AddressBySlug(r.PathValue("place"))
	if !ready {
		w.Header().Set("Retry-After", addressRetry)
		s.render(w, http.StatusServiceUnavailable, "index.html", pageData{
			Error: "The places are still loading. Try again in a minute.",
		})
		return
	}
	if !found {
		s.render(w, http.StatusNotFound, "index.html", pageData{
			Error: "No place lives at that address. Try a search instead.",
		})
		return
	}
	if addr.Slug != r.PathValue("place") {
		w.Header().Set("Cache-Control", staticMaxAge)
		http.Redirect(w, r, placeView{Path: addr.Path()}.url(placeParams(r)), http.StatusMovedPermanently)
		return
	}
	view := placeView{Key: addr.Item, Name: addr.Name, Path: addr.Path(), Under: listNames(addr.Disputed)}
	for _, other := range s.addresses.AlsoNamed(addr.Item) {
		if len(view.Also) == maxAlsoNamed {
			break
		}
		// A link that reads like the page it is on tells the visitor nothing.
		name := other.AlsoName(addr)
		if name == addr.Name {
			continue
		}
		view.Also = append(view.Also, placeLink{Name: name, URL: other.Path()})
	}
	s.renderPlace(w, r, view)
}

// renderPlace renders one page of the films shot at a place. Every match
// stays reachable through pagination, and nothing is hidden.
func (s *Server) renderPlace(w http.ResponseWriter, r *http.Request, view placeView) {
	params := placeParams(r)
	page := pageNumber(params.Get("page"))
	sortOrder := params.Get("sort")
	decade, _ := strconv.Atoi(params.Get("decade"))
	data := pageData{Query: view.Name}
	pictureCh := make(chan *wikidata.Picture, 1)
	go func() {
		pic, err := s.locator.Picture(r.Context(), view.Key)
		if err != nil && !errors.Is(err, httpcache.ErrNotStored) {
			s.log.Warn("place picture failed", "place", view.Name, "err", err)
		}
		pictureCh <- pic
	}()
	result, err := s.locator.At(r.Context(), view.Key, locate.AtQuery{
		Offset: (page - 1) * maxPlaceMovies,
		Limit:  maxPlaceMovies,
		Sort:   sortOrder,
		Decade: decade,
	})
	if err != nil {
		s.log.Error("place search failed", "place", view.Name, "err", err)
		data.Error = "Place search failed. Try again."
		s.render(w, http.StatusBadGateway, "index.html", data)
		return
	}
	empty := result.Total == 0 && len(result.CountryOnly) == 0
	if empty && decade == 0 && view.Query != "" {
		data.PlaceNote = s.placeNoteFor(r.Context(), view.Name)
		status := http.StatusNotFound
		if data.PlaceNote.Near != nil {
			status = http.StatusOK
		}
		s.render(w, status, "index.html", data)
		return
	}
	if empty && decade == 0 {
		data.Error = fmt.Sprintf("No films with recorded locations at %q yet. "+
			"Location data is thin outside film hubs. Try a nearby city.", view.Name)
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	if last := (result.Total + maxPlaceMovies - 1) / maxPlaceMovies; page > 1 && page > last {
		data.Error = fmt.Sprintf("There is no page %d for %s.", page, view.Name)
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	data.Place = &view
	data.PlacePicture = <-pictureCh
	s.nameDirectors(r.Context(), result.Movies)
	data.PlaceMovies = result.Movies
	data.PlaceTotal = result.Total
	data.CountryOnly = result.CountryOnly
	data.Coverage = placeCoverage(result.Counted, decade)
	data.ContradictedNote = contradictedNote(result.Total - result.Counted)
	data.ContradictedFrom = max(0, result.Counted-(page-1)*maxPlaceMovies)
	if result.Total == 0 && len(result.CountryOnly) > 0 {
		data.Coverage = coverage{Thin: true, Line: "No title has a filming place recorded inside " + withThe(view.Name) + " yet."}
	}
	if data.Coverage.Thin && s.addresses != nil {
		data.Nearby = s.addresses.Nearby(view.Key, floorPlaceFilms, nearbyKM, nearbyPlaces)
	}
	data.Page = page
	data.TotalPages = (result.Total + maxPlaceMovies - 1) / maxPlaceMovies
	data.Sort = sortOrder
	data.Decade = decade
	data.Decades = result.Decades
	if page > 1 {
		params.Set("page", strconv.Itoa(page-1))
		data.PlacePrev = view.url(params)
	}
	if page < data.TotalPages {
		params.Set("page", strconv.Itoa(page+1))
		data.PlaceNext = view.url(params)
	}
	data.Title = "Movies filmed in " + withThe(view.Name)
	if view.Query == "" {
		data.Canonical = siteURL + view.Path
		data.Card = cardURL(view.Path)
	}
	backed := slices.DeleteFunc(slices.Clone(result.Movies), func(m model.Movie) bool { return m.CategoryURL != "" })
	var famous []model.Movie
	if page == 1 && sortOrder == "" && decade == 0 {
		famous = backed
	}
	total := result.Counted
	if decade != 0 {
		total = 0
	}
	data.Description = placeDescription(view.Name, total, famous)
	if data.Canonical != "" {
		data.Facts = s.factsJS(placeFacts(view.Name, data.Canonical, data.Description, backed))
	}
	if regions, err := s.tmdb.WatchRegions(r.Context()); errors.Is(err, httpcache.ErrNotStored) {
		s.log.Debug("watch regions not stored")
	} else if err != nil {
		s.log.Error("watch regions fetch failed", "err", err)
	} else {
		data.Regions = regions
	}
	s.render(w, http.StatusOK, "index.html", data)
}
