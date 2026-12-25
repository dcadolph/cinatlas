package game

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	// Choices is how many places a round offers a player with no globe.
	Choices = 6
	// choiceKM is how far apart the offered places sit at least, so that
	// only one of them is close to right.
	choiceKM = 300
	// firstZone is the offset of the time zone where a day starts first.
	firstZone = 14 * time.Hour
)

// launch is the date of game 1.
var launch = time.Date(2026, time.December, 23, 0, 0, 0, 0, time.UTC)

//go:embed films.json
var filmsJSON []byte

//go:embed days.json
var daysJSON []byte

// Game is the film pool and the days dealt from it. It is safe for
// concurrent use, and callers must not change what it returns.
type Game struct {
	// films lists the pool.
	films []Film
	// byID maps an IMDB id to its film.
	byID map[string]Film
	// days lists each day's films, the first day's first. Those past dealt
	// play the pool again.
	days []Day
	// dealt is how many of the days were dealt from films not used before.
	dealt int
}

// Default returns the game built into the program. The tests check its data,
// so data that does not parse is a developer error.
var Default = sync.OnceValue(func() *Game {
	films, err := ParseFilms(filmsJSON)
	if err != nil {
		panic(err)
	}
	days, err := ParseDays(daysJSON)
	if err != nil {
		panic(err)
	}
	g, err := New(films, days)
	if err != nil {
		panic(err)
	}
	return g
})

// ParseFilms reads a film pool. It refuses an unknown key and a film that
// lacks anything a round shows.
func ParseFilms(raw []byte) ([]Film, error) {
	var films []Film
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&films); err != nil {
		return nil, fmt.Errorf("%w: films: %w", ErrParse, err)
	}
	seen := map[string]bool{}
	for _, f := range films {
		if f.IMDBID == "" || f.TMDBID == 0 || f.Title == "" || f.Year == 0 || f.Still == "" ||
			f.Story == "" || f.Text == "" || f.Article == "" || len(f.Real) == 0 {
			return nil, fmt.Errorf("%w: %s %q is missing a part", ErrParse, f.IMDBID, f.Title)
		}
		if seen[f.IMDBID] {
			return nil, fmt.Errorf("%w: %s %q is listed twice", ErrParse, f.IMDBID, f.Title)
		}
		seen[f.IMDBID] = true
		for _, spot := range f.Real {
			if spot.Name == "" || spot.Lat == 0 && spot.Lon == 0 {
				return nil, fmt.Errorf("%w: %s %q has a place with no name or no point", ErrParse, f.IMDBID, f.Title)
			}
		}
	}
	return films, nil
}

// ParseDays reads the days dealt so far.
func ParseDays(raw []byte) ([]Day, error) {
	var days []Day
	if err := json.Unmarshal(raw, &days); err != nil {
		return nil, fmt.Errorf("%w: days: %w", ErrParse, err)
	}
	return days, nil
}

// New returns the game played with films on days, once the days pass Check.
// After the last of them it plays the pool again, so there is a game each day.
func New(films []Film, days []Day) (*Game, error) {
	if err := Check(films, days); err != nil {
		return nil, err
	}
	g := &Game{films: films, byID: make(map[string]Film, len(films)), days: replay(films, days, replayDays), dealt: len(days)}
	for _, f := range films {
		g.byID[f.IMDBID] = f
	}
	return g, nil
}

// Left returns how many days dealt from new films are still to come after the
// day played at now, and 0 once the pool is played again.
func (g *Game) Left(now time.Time) int {
	return max(0, g.dealt-max(0, DayAt(now.UTC())))
}

// Launch returns the date of game 1.
func Launch() time.Time {
	return launch
}

// Newest returns the number of the newest game anyone may play at now: the
// day in the time zone where days start first. It is below 1 before launch.
func Newest(now time.Time) int {
	return DayAt(now.UTC().Add(firstZone))
}

// DayAt returns the number of the game played on the date local shows. It is
// below 1 before launch.
func DayAt(local time.Time) int {
	y, m, d := local.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(launch)/(24*time.Hour)) + 1
}

// Day returns the films of a day's game in the order played, and false when
// there is no such game. Games count from 1.
func (g *Game) Day(number int) ([]Film, bool) {
	if number < 1 || number > len(g.days) {
		return nil, false
	}
	films := make([]Film, 0, Rounds)
	for _, id := range g.days[number-1] {
		films = append(films, g.byID[id])
	}
	return films, true
}

// Offered returns the places a player with no globe picks from for film on a
// day: one right, the rest places other films of the pool were shot, all well
// apart. The same day and film always give the same places in one order.
// A film joining the pool leaves the rest in their order, so it changes few of
// the choices.
func (g *Game) Offered(number int, film Film) []Spot {
	rng := rand.New(rand.NewPCG(uint64(number), uint64(film.TMDBID))) //nolint:gosec // A shuffle, not a secret.
	out := []Spot{film.Real[0]}
	type standing struct {
		// at is where the film stands in line.
		at uint64
		// film is its place in the pool.
		film int
	}
	order := make([]standing, len(g.films))
	for i, other := range g.films {
		order[i] = standing{at: draw(number, film, other), film: i}
	}
	slices.SortFunc(order, func(a, b standing) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(g.films[a.film].IMDBID, g.films[b.film].IMDBID))
	})
	for _, next := range order {
		if len(out) == Choices {
			break
		}
		spot := g.films[next.film].Real[0]
		_, fromReal := Nearest(spot, film.Real)
		_, fromOthers := Nearest(spot, out)
		if min(fromReal, fromOthers) >= choiceKM {
			out = append(out, spot)
		}
	}
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return slices.Clip(out)
}

// draw returns where another film of the pool stands in line to give a place
// for film on a day.
func draw(number int, film, other Film) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.Itoa(number) + "|" + film.IMDBID + "|" + other.IMDBID))
	return rand.NewPCG(h.Sum64(), 0).Uint64()
}

// Place returns the place of the pool a player may pick by name, and false
// when no film has it.
func (g *Game) Place(name string) (Spot, bool) {
	for _, f := range g.films {
		if f.Real[0].Name == name {
			return f.Real[0], true
		}
	}
	return Spot{}, false
}
