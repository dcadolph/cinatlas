package web

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// placeCovers is how many place cards open the Places page.
	placeCovers = 24
	// coversRefresh is how often the cards are built again.
	coversRefresh = time.Hour
	// coversRetry is how long a build waits while the places are loading.
	coversRetry = 30 * time.Second
)

// PlaceDirectory lists the places worth showing to someone who has named none.
type PlaceDirectory interface {
	// Covers returns up to n places worth a card, most filmed first.
	Covers(n int) []wikidata.PlaceCover
	// Directory returns every place with at least atLeast titles by continent
	// and country.
	Directory(atLeast int) []wikidata.ContinentPlaces
}

// UsePlaceDirectory sets where the Places page gets its places. Without it
// the page only asks for a name.
func (s *Server) UsePlaceDirectory(d PlaceDirectory) {
	s.directory = d
}

// placeCard is one place on the Places page.
type placeCard struct {
	wikidata.Address
	// Title is one well-known title shot there, empty when none was checked.
	Title string
	// Picture is a photo of the place, nil when none fits.
	Picture *wikidata.Picture
}

// placeCards holds the Places page's cards as the latest build left them.
// The page reads them and never looks anything up while a visitor waits.
type placeCards struct {
	// mu guards cards.
	mu sync.RWMutex
	// cards are the cards in order.
	cards []placeCard
}

// get returns the cards.
func (p *placeCards) get() []placeCard {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cards
}

// set replaces the cards.
func (p *placeCards) set(cards []placeCard) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cards = cards
}

// placeIndex is what the Places page shows.
type placeIndex struct {
	// Canonical is the page's full address.
	Canonical string
	// Cards are the places with a card.
	Cards []placeCard
	// Continents lists every place by continent and country.
	Continents []wikidata.ContinentPlaces
}

// RunPlaceCards builds the place cards now and again every coversRefresh
// until ctx ends.
func (s *Server) RunPlaceCards(ctx context.Context) {
	for {
		wait := coversRefresh
		if !s.buildPlaceCards(ctx) {
			wait = coversRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// buildPlaceCards finds each card's photo, then its title, and reports false while
// there are no places to show. A photo that fails to load keeps the one the
// card had.
func (s *Server) buildPlaceCards(ctx context.Context) bool {
	if s.directory == nil {
		return true
	}
	covers := s.directory.Covers(placeCovers)
	if len(covers) == 0 {
		return false
	}
	before := map[string]placeCard{}
	for _, card := range s.placeCards.get() {
		before[card.Item] = card
	}
	cards := make([]placeCard, 0, len(covers))
	pictures := 0
	for _, cover := range covers {
		card := placeCard{Address: cover.Address, Title: before[cover.Item].Title}
		pic, err := s.locator.Picture(ctx, cover.Item)
		if err != nil {
			s.log.Warn("place card picture failed", "place", cover.Name, "err", err)
			pic = before[cover.Item].Picture
		}
		card.Picture = pic
		if pic != nil {
			pictures++
		}
		cards = append(cards, card)
		if ctx.Err() != nil {
			return true
		}
	}
	// Checking titles can take minutes, so the first cards stand without them.
	if len(before) == 0 {
		s.placeCards.set(slices.Clone(cards))
	}
	used := map[string]bool{}
	for i, cover := range covers {
		cards[i].Title = s.coverTitle(ctx, cover, used)
		if ctx.Err() != nil {
			return true
		}
	}
	s.placeCards.set(cards)
	s.log.Info("place cards built", "cards", len(cards), "pictures", pictures)
	return true
}

// coverTitle returns the first of a place's titles that is fit for the general
// pages, that its article or two sources put there, and that no other card
// names, and marks it used. A title that cannot be checked is passed over.
func (s *Server) coverTitle(ctx context.Context, cover wikidata.PlaceCover, used map[string]bool) string {
	for _, film := range cover.Titles {
		if used[film.IMDBID] {
			continue
		}
		found, err := s.tmdb.FindByIMDB(ctx, film.IMDBID)
		if err != nil {
			s.log.Warn("place card title failed", "title", film.Title, "err", err)
			continue
		}
		if found == nil {
			continue
		}
		if !found.IsTV() {
			explicit, err := s.explicitTitle(ctx, found.TMDBID, film.IMDBID)
			if err != nil {
				s.log.Warn("place card title check failed", "title", film.Title, "err", err)
			}
			if err != nil || explicit {
				continue
			}
		}
		if !s.backedAt(ctx, film.IMDBID, found.Genres, cover.Item) {
			continue
		}
		used[film.IMDBID] = true
		return film.Title
	}
	return ""
}

// backedAt reports whether the article of a title of genres or two sources put its shoot at
// the place with the given item id. It is false when they cannot be asked.
func (s *Server) backedAt(ctx context.Context, imdbID string, genres []string, item string) bool {
	located, err := s.locateTitle(ctx, imdbID, genres)
	if err != nil {
		s.log.Warn("place card source check failed", "imdbId", imdbID, "err", err)
		return false
	}
	return slices.ContainsFunc(locate.Confirmed(located).Filming, func(l model.Location) bool {
		return l.Item == item && l.Grounds() != model.GroundsOne
	})
}

// handlePlaces shows the Places page: a search, the cards, and every place
// with enough titles by continent and country.
func (s *Server) handlePlaces(w http.ResponseWriter) {
	page := placeIndex{Canonical: siteURL + "/place", Cards: s.placeCards.get()}
	if s.directory != nil {
		page.Continents = s.directory.Directory(fillPlaceFloor)
		if len(page.Cards) == 0 || len(page.Continents) == 0 {
			w.Header().Set("Cache-Control", "no-store")
		}
	}
	s.render(w, http.StatusOK, "places.html", page)
}
