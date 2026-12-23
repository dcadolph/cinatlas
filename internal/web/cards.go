package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/card"
	"github.com/dcadolph/cinatlas/internal/game"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

const (
	// cardFolder starts the address of every link picture. The rest is the
	// address of the page it is for.
	cardFolder = "/card/"
	// cardDraws is how many pictures are drawn at once.
	cardDraws = 2
	// cardPointWait bounds the lookup of where a place is. A link preview
	// gives up on a slow picture, so one with no pin beats none.
	cardPointWait = 4 * time.Second
	// gameZone is the offset the game's picture counts days in. A link
	// preview has no time zone of its own, so it goes by the eastern United
	// States.
	gameZone = -5 * time.Hour
)

// PlacePoints finds where a place is by its Wikidata item id.
type PlacePoints interface {
	// Point returns the place's coordinates, false when it has none.
	Point(ctx context.Context, item string) (lat, lon float64, ok bool, err error)
}

// UsePlacePoints sets where the pins on place pictures come from.
func (s *Server) UsePlacePoints(p PlacePoints) {
	s.points = p
}

// UseCardStore keeps drawn link pictures in dir. Without it each is drawn
// anew.
func (s *Server) UseCardStore(dir string) error {
	store, err := openCardStore(dir, maxCardBytes)
	if err != nil {
		return err
	}
	s.cards.store = store
	return nil
}

// cardURL returns the full address of the picture for the page at path.
func cardURL(path string) string {
	return siteURL + strings.TrimSuffix(cardFolder, "/") + path + cardExt
}

// cardMaker draws pictures and keeps them.
type cardMaker struct {
	// painter draws.
	painter *card.Painter
	// draws holds a slot for each picture being drawn.
	draws chan struct{}
	// store keeps drawn pictures, nil to keep none.
	store *cardStore
}

// newCardMaker returns a maker with no store.
func newCardMaker(painter *card.Painter) *cardMaker {
	return &cardMaker{painter: painter, draws: make(chan struct{}, cardDraws)}
}

// png returns the picture of c. Pictures are stored by what they say, so one
// whose facts change is drawn again and an old one is never served for it.
func (m *cardMaker) png(ctx context.Context, c card.Card) ([]byte, error) {
	facts, err := json.Marshal(struct {
		Look int
		Card card.Card
	}{card.Look, c})
	if err != nil {
		return nil, fmt.Errorf("card facts marshal failed: %w", err)
	}
	sum := sha256.Sum256(facts)
	name := hex.EncodeToString(sum[:16])
	if m.store != nil {
		if raw, ok := m.store.Get(name); ok {
			return raw, nil
		}
	}
	select {
	case m.draws <- struct{}{}:
		defer func() { <-m.draws }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var buf bytes.Buffer
	if err := m.painter.Draw(&buf, c); err != nil {
		return nil, err
	}
	if m.store != nil {
		if err := m.store.Put(name, buf.Bytes()); err != nil {
			return buf.Bytes(), err
		}
	}
	return buf.Bytes(), nil
}

// writeCard answers with the picture of c. A short one, whose facts a failed
// source may have left out, is not to be kept.
func (s *Server) writeCard(w http.ResponseWriter, r *http.Request, c card.Card, short bool) {
	raw, err := s.cards.png(r.Context(), c)
	if err != nil {
		s.log.Warn("link picture failed", "path", r.URL.Path, "err", err)
	}
	if raw == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "The picture could not be drawn.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", staticMaxAge)
	if short {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	_, _ = w.Write(raw)
}

// noCard answers a picture request that has no picture.
func noCard(w http.ResponseWriter, status int) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "There is no picture here.", status)
}

// cardName returns the last part of the page address a picture is for, and
// false when the file is not a picture's.
func cardName(r *http.Request) (string, bool) {
	return strings.CutSuffix(r.PathValue("file"), cardExt)
}

// handleTitleCard draws the picture for a title's page. Fetch looks the title
// up in its medium.
func (s *Server) handleTitleCard(fetch func(context.Context, int) (*model.Movie, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, ok := cardName(r)
		number, _, _ := strings.Cut(name, "-")
		id, err := strconv.Atoi(number)
		if !ok || err != nil || id < 1 {
			noCard(w, http.StatusNotFound)
			return
		}
		title, err := fetch(r.Context(), id)
		if errors.Is(err, tmdb.ErrNotFound) {
			noCard(w, http.StatusNotFound)
			return
		}
		if err != nil {
			s.log.Error("title fetch failed", "path", r.URL.Path, "err", err)
			noCard(w, http.StatusBadGateway)
			return
		}
		if at := strings.TrimSuffix(cardFolder, "/") + title.Path() + cardExt; at != r.URL.Path {
			w.Header().Set("Cache-Control", staticMaxAge)
			http.Redirect(w, r, at, http.StatusMovedPermanently)
			return
		}
		short := s.attachPlaces(r.Context(), title)
		short = s.nestPlaces(r.Context(), title) || short
		s.writeCard(w, r, titleCard(title), short)
	}
}

// titleCard is what a title's picture says: the place on screen and the real
// one when a stand-in is proven, else where it was filmed.
func titleCard(m *model.Movie) card.Card {
	if faked := m.Disguises(); len(faked) > 0 {
		c := card.Card{Headline: m.Title}
		var names []string
		for _, st := range faked[0].Shots {
			names = append(names, st.Shot.Name)
			c.Shot = append(c.Shot, card.Point{Lat: st.Shot.Latitude, Lon: st.Shot.Longitude})
		}
		played := faked[0].Shots[0].Played
		c.Played = &card.Point{Lat: played.Latitude, Lon: played.Longitude}
		c.Detail = []card.Run{
			{Text: "On screen: "}, {Text: faked[0].Story, Tone: card.Story}, {Text: ". Really: "},
			{Text: listNames(firstNames(names)), Tone: card.Camera}, {Text: "."},
		}
		return c
	}
	c := card.Card{Headline: "Where was " + m.Title + " filmed?"}
	if places := filmedNames(m); len(places) > 0 {
		c.Detail = []card.Run{{Text: listNames(firstNames(places)), Tone: card.Camera}}
	}
	// A pin in the middle of a country says nothing beside an exact one.
	var wide []card.Point
	for _, l := range m.Locations {
		at := card.Point{Lat: l.Latitude, Lon: l.Longitude}
		switch {
		case !l.Resolved, l.Source == "country":
		case l.Wide:
			wide = append(wide, at)
		default:
			c.Shot = append(c.Shot, at)
		}
	}
	if len(c.Shot) == 0 {
		c.Shot = wide
	}
	return c
}

// handlePlaceCard draws the picture for a place's page.
func (s *Server) handlePlaceCard(w http.ResponseWriter, r *http.Request) {
	slug, ok := cardName(r)
	if !ok || s.addresses == nil {
		noCard(w, http.StatusNotFound)
		return
	}
	addr, found, ready := s.addresses.AddressBySlug(slug)
	if !ready {
		w.Header().Set("Retry-After", addressRetry)
		noCard(w, http.StatusServiceUnavailable)
		return
	}
	if !found {
		noCard(w, http.StatusNotFound)
		return
	}
	line := " films and series shot in "
	if addr.Films == 1 {
		line = " film or series shot in "
	}
	c := card.Card{Headline: model.FormatCount(addr.Films) + line + withThe(addr.Name)}
	short := false
	if s.points != nil {
		ctx, cancel := context.WithTimeout(r.Context(), cardPointWait)
		defer cancel()
		lat, lon, ok, err := s.points.Point(ctx, addr.Item)
		if err != nil {
			s.log.Warn("place point failed", "place", addr.Name, "err", err)
			short = true
		}
		if ok {
			c.Shot = []card.Point{{Lat: lat, Lon: lon}}
		}
	}
	s.writeCard(w, r, c, short)
}

// cardDay returns the number of the game a shared link's picture names, at
// least 1.
func (s *Server) cardDay() int {
	return max(1, game.DayAt(s.now().UTC().Add(gameZone)))
}

// handlePlayCard draws the picture for a day's game, which names no film.
func (s *Server) handlePlayCard(w http.ResponseWriter, r *http.Request) {
	name, ok := cardName(r)
	number, err := strconv.Atoi(name)
	if !ok || err != nil || number < 1 || number > max(1, game.Newest(s.now())) {
		noCard(w, http.StatusNotFound)
		return
	}
	s.writeCard(w, r, card.Card{
		Headline: "Where was the camera?",
		Detail:   []card.Run{{Text: "Day " + strconv.Itoa(number), Tone: card.Camera}, {Text: ". Five films, five places that were faked."}},
	}, false)
}
