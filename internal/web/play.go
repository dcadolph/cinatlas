package web

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/game"
	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// maxGuessBytes caps the body of a guess.
	maxGuessBytes = 1 << 10
	// stillURL is where TMDB serves the stills from, at the size a page shows.
	stillURL = "https://image.tmdb.org/t/p/w1280"
	// gameMaxAge lets the browser and the edge keep an open day's films.
	gameMaxAge = "public, max-age=300, s-maxage=3600"
)

// playData is what the game's page needs.
type playData struct {
	// Launch is the date of game 1, as YYYY-MM-DD.
	Launch string
	// Canonical is the page's full address.
	Canonical string
	// Card is the full address of the picture a shared link shows.
	Card string
}

// playRound is one round as a player sees it before guessing. Nothing in it
// gives the answer away.
type playRound struct {
	// Title is the film's name.
	Title string `json:"title"`
	// Year is the release year.
	Year int `json:"year"`
	// Still is the address of a wide picture from the film.
	Still string `json:"still"`
	// Story is the place on screen.
	Story string `json:"story"`
	// Places are the names a player with no globe picks from.
	Places []string `json:"places"`
}

// playGuess is one guess: a point on the globe, or the name of a place the
// round offered.
type playGuess struct {
	// Day is the game's number.
	Day int `json:"day"`
	// Round is the round within the day, counting from 1.
	Round int `json:"round"`
	// Lat is the pin's latitude, nil when Place is set.
	Lat *float64 `json:"lat"`
	// Lon is the pin's longitude, nil when Place is set.
	Lon *float64 `json:"lon"`
	// Place is the offered place picked, empty for a pin.
	Place string `json:"place"`
}

// playAnswer is what a guess earns, and where the camera really was.
type playAnswer struct {
	// Points is what the guess is worth.
	Points int `json:"points"`
	// Distance is how far off the guess was, as a page writes it.
	Distance string `json:"distance"`
	// Guess is where the guess was.
	Guess game.Spot `json:"guess"`
	// Real is the filming place closest to the guess.
	Real game.Spot `json:"real"`
	// Text says in one sentence what was shot there.
	Text string `json:"text"`
	// Article links the article Text rests on.
	Article string `json:"article"`
	// Page is the film's page on this site.
	Page string `json:"page"`
}

// handlePlay serves the game's page. It names no film, since the day a
// player gets hangs on the date where they are.
func (s *Server) handlePlay(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusOK, "play.html", playData{
		Launch: game.Launch().Format(time.DateOnly), Canonical: siteURL + "/play",
		Card: cardURL("/play/" + strconv.Itoa(s.cardDay()))})
}

// openDay returns the films of a day's game, and false when there is no such
// game or its day has not started anywhere yet.
func (s *Server) openDay(number int) ([]game.Film, bool) {
	if number > game.Newest(s.now()) {
		return nil, false
	}
	return s.game.Day(number)
}

// handlePlayDay lists a day's five rounds without their answers.
func (s *Server) handlePlayDay(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("day"))
	films, ok := s.openDay(number)
	if err != nil || !ok {
		s.playError(w, http.StatusNotFound, "There is no game for that day.")
		return
	}
	rounds := make([]playRound, len(films))
	for i, film := range films {
		rounds[i] = playRound{Title: film.Title, Year: film.Year, Still: stillURL + film.Still, Story: film.Story}
		for _, spot := range s.game.Offered(number, film) {
			rounds[i].Places = append(rounds[i].Places, spot.Name)
		}
	}
	s.writeGame(w, http.StatusOK, gameMaxAge, rounds)
}

// handlePlayGuess scores one guess and gives the answer.
func (s *Server) handlePlayGuess(w http.ResponseWriter, r *http.Request) {
	var guess playGuess
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxGuessBytes)).Decode(&guess); err != nil {
		s.playError(w, http.StatusBadRequest, "That guess could not be read.")
		return
	}
	films, ok := s.openDay(guess.Day)
	if !ok || guess.Round < 1 || guess.Round > len(films) {
		s.playError(w, http.StatusNotFound, "There is no such round.")
		return
	}
	film := films[guess.Round-1]
	pin, ok := s.guessSpot(guess, film)
	if !ok {
		s.playError(w, http.StatusBadRequest, "That guess is not on the map.")
		return
	}
	real, km := game.Nearest(pin, film.Real)
	movie := model.Movie{TMDBID: film.TMDBID, Title: film.Title, Media: film.Media}
	s.writeGame(w, http.StatusOK, "no-store", playAnswer{
		Points: game.Points(km), Distance: model.FormatKM(km), Guess: pin, Real: real,
		Text: film.Text, Article: film.Article, Page: movie.Path(),
	})
}

// guessSpot returns the point a guess stands for, and false when it names no
// place of the pool or lies off the map. A page opened before a release may
// offer a place the round no longer does, and that pick still counts.
func (s *Server) guessSpot(guess playGuess, film game.Film) (game.Spot, bool) {
	if guess.Place != "" {
		for _, spot := range s.game.Offered(guess.Day, film) {
			if spot.Name == guess.Place {
				return spot, true
			}
		}
		return s.game.Place(guess.Place)
	}
	if guess.Lat == nil || guess.Lon == nil || math.Abs(*guess.Lat) > 90 || math.Abs(*guess.Lon) > 180 {
		return game.Spot{}, false
	}
	return game.Spot{Lat: *guess.Lat, Lon: *guess.Lon}, true
}

// handlePlayShare writes the text a player sends to a friend after a day's
// game: ?points= carries the five scores in order, with commas between.
func (s *Server) handlePlayShare(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("day"))
	if _, ok := s.openDay(number); err != nil || !ok {
		s.playError(w, http.StatusNotFound, "There is no game for that day.")
		return
	}
	var points []int
	for part := range strings.SplitSeq(r.URL.Query().Get("points"), ",") {
		p, err := strconv.Atoi(part)
		if err != nil || p < 0 || p > game.RoundPoints {
			s.playError(w, http.StatusBadRequest, "Those are not a game's points.")
			return
		}
		points = append(points, p)
	}
	if len(points) != game.Rounds {
		s.playError(w, http.StatusBadRequest, "A game has five rounds.")
		return
	}
	s.writeGame(w, http.StatusOK, "no-store", map[string]string{"text": game.ShareText(number, points)})
}

// playError answers a game request that failed with a line for the player.
func (s *Server) playError(w http.ResponseWriter, status int, line string) {
	s.writeGame(w, status, "no-store", map[string]string{"error": line})
}

// writeGame writes v as a game answer, kept for as long as cache says.
func (s *Server) writeGame(w http.ResponseWriter, status int, cache string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		s.log.Error("json marshal failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

const (
	// gameLogEvery is how often the days left are looked at.
	gameLogEvery = time.Hour
	// gameLowDays is how few days of new films are left when the log says so.
	gameLowDays = 21
)

// RunGameLog logs one line once fewer than gameLowDays days of new films are
// left, then stops. It also stops when ctx ends.
func (s *Server) RunGameLog(ctx context.Context) {
	for {
		if left := s.game.Left(s.now()); left < gameLowDays {
			s.log.Warn("daily game low on new films", "days_left", left)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(gameLogEvery):
		}
	}
}
