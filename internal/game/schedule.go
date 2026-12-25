package game

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
)

const (
	// repeatDays is how many days pass before a film may come back.
	repeatDays = 90
	// scheduleTries is how many shuffles a schedule gets before it settles
	// for one day fewer.
	scheduleTries = 200
	// replayDays is how many days the pool is played again for once the days
	// dealt run out, about ten years.
	replayDays = 3650
	// releaseDays is how many days may pass between dealing and the release
	// that carries the deal. The replays of those days are written down too.
	releaseDays = 3
)

// Film is one film of the pool: its scene, and where the camera really was.
type Film struct {
	// IMDBID is the film's IMDB id.
	IMDBID string `json:"imdb"`
	// TMDBID is the film's TMDB id within its medium.
	TMDBID int `json:"tmdb"`
	// Media is model.MediaTV for a series, empty for a film.
	Media string `json:"media,omitempty"`
	// Title is the film's name.
	Title string `json:"title"`
	// Year is the release year.
	Year int `json:"year"`
	// Votes counts the film's TMDB votes. More votes make an easier round.
	Votes int `json:"votes"`
	// Abroad reports that the film was made outside the United States and
	// Canada.
	Abroad bool `json:"abroad,omitempty"`
	// Still is the TMDB path of a wide picture with no text on it.
	Still string `json:"still"`
	// Story is the place on screen.
	Story string `json:"story"`
	// Text says in one sentence what was shot where.
	Text string `json:"text"`
	// Article links the article that proves it.
	Article string `json:"article"`
	// Real lists the proven places the camera was at.
	Real []Spot `json:"real"`
}

// Day is one day's films in the order played, by IMDB id.
type Day []string

// sharePlace reports whether two films were shot at one place, near enough
// that a pin for one would win the other.
func sharePlace(a, b Film) bool {
	return slices.ContainsFunc(a.Real, func(spot Spot) bool {
		_, km := Nearest(spot, b.Real)
		return km <= fullKM
	})
}

// fits reports whether film may join the films already in a day.
func fits(film Film, day []Film) bool {
	return !slices.ContainsFunc(day, func(other Film) bool {
		return other.IMDBID == film.IMDBID || sharePlace(film, other)
	})
}

// Check reports the first rule a schedule breaks: five films a day, easiest
// first, one at least from abroad, no place twice in a day, and no film twice
// within repeatDays. Only a day that plays the pool again, so one with no film
// new to the game, may bring a film back sooner.
func Check(pool []Film, days []Day) error {
	films := make(map[string]Film, len(pool))
	for _, f := range pool {
		films[f.IMDBID] = f
	}
	last := map[string]int{}
	for n, day := range days {
		if len(day) != Rounds {
			return fmt.Errorf("%w: day %d has %d films", ErrSchedule, n+1, len(day))
		}
		replayed := !slices.ContainsFunc(day, func(id string) bool { _, before := last[id]; return !before })
		var played []Film
		for _, id := range day {
			film, ok := films[id]
			if !ok || len(film.Real) == 0 {
				return fmt.Errorf("%w: day %d: %s is not in the pool with a place", ErrSchedule, n+1, id)
			}
			if !fits(film, played) {
				return fmt.Errorf("%w: day %d: %s shares a place with another film", ErrSchedule, n+1, id)
			}
			if len(played) > 0 && played[len(played)-1].Votes < film.Votes {
				return fmt.Errorf("%w: day %d: %s is easier than the film before it", ErrSchedule, n+1, id)
			}
			if before, again := last[id]; again && !replayed && n-before < repeatDays {
				return fmt.Errorf("%w: day %d: %s was played %d days before", ErrSchedule, n+1, id, n-before)
			}
			last[id] = n
			played = append(played, film)
		}
		if !slices.ContainsFunc(played, func(f Film) bool { return f.Abroad }) {
			return fmt.Errorf("%w: day %d has no film from abroad", ErrSchedule, n+1)
		}
	}
	return nil
}

// Extend returns days with as many new days added as the films not yet
// scheduled can fill. The days given never change, so a game already played
// stays the game it was. When the pool is already played again by day opened,
// the newest anyone may play, those days are written down first, along with the
// few that open before a release. The same films always give the same days.
func Extend(pool []Film, days []Day, opened int) ([]Day, error) {
	if err := Check(pool, days); err != nil {
		return nil, err
	}
	kept := days
	if through := opened + releaseDays; len(days) > 0 && through > len(days) {
		days = replay(pool, days, through-len(days))
	}
	used := map[string]bool{}
	for _, day := range days {
		for _, id := range day {
			used[id] = true
		}
	}
	var fresh []Film
	for _, f := range pool {
		if !used[f.IMDBID] {
			fresh = append(fresh, f)
		}
	}
	slices.SortFunc(fresh, func(a, b Film) int {
		return cmp.Or(cmp.Compare(b.Votes, a.Votes), cmp.Compare(a.IMDBID, b.IMDBID))
	})
	rng := rand.New(rand.NewPCG(uint64(len(days)), uint64(len(fresh))))
	for want := len(fresh) / Rounds; want > 0; want-- {
		for range scheduleTries {
			if added, ok := deal(fresh, want, rng); ok {
				return append(slices.Clone(days), added...), nil
			}
		}
	}
	// With nothing to deal, the pool goes on playing again by itself.
	return slices.Clone(kept), nil
}

// deal shares films out over count days. Each day gets one film from abroad,
// the scarcer kind, then one from each quarter of the rest by fame, so every
// day runs from a film most people know to one few do. It reports false when
// the shuffle left a day breaking a rule.
func deal(films []Film, count int, rng *rand.Rand) ([]Day, bool) {
	var abroad []Film
	for _, f := range films {
		if f.Abroad {
			abroad = append(abroad, f)
		}
	}
	if len(abroad) < count {
		return nil, false
	}
	rng.Shuffle(len(abroad), func(i, j int) { abroad[i], abroad[j] = abroad[j], abroad[i] })
	played, taken := make([][]Film, count), map[string]bool{}
	for d := range played {
		played[d] = []Film{abroad[d]}
		taken[abroad[d].IMDBID] = true
	}
	var rest []Film
	for _, f := range films {
		if !taken[f.IMDBID] {
			rest = append(rest, f)
		}
	}
	const bands = Rounds - 1
	for band := range bands {
		quarter := slices.Clone(rest[band*len(rest)/bands : (band+1)*len(rest)/bands])
		rng.Shuffle(len(quarter), func(i, j int) { quarter[i], quarter[j] = quarter[j], quarter[i] })
		for d := range played {
			at := slices.IndexFunc(quarter, func(f Film) bool { return fits(f, played[d]) })
			if at < 0 {
				return nil, false
			}
			played[d] = append(played[d], quarter[at])
			quarter = slices.Delete(quarter, at, at+1)
		}
	}
	days := make([]Day, count)
	for d, films := range played {
		slices.SortStableFunc(films, func(a, b Film) int { return cmp.Compare(b.Votes, a.Votes) })
		for _, f := range films {
			days[d] = append(days[d], f.IMDBID)
		}
	}
	return days, true
}

// replay returns days with count more added from films already played, the
// ones longest unplayed first, so a film comes back within repeatDays only
// when the pool has none that rested longer. A film no day has had yet stays
// out, so the days added follow from days alone and a film joining the pool
// changes none of them. Each day keeps the other rules Check holds. It adds
// fewer days when the pool cannot fill one.
func replay(pool []Film, days []Day, count int) []Day {
	out := slices.Clone(days)
	last := make(map[string]int, len(pool))
	for n, day := range days {
		for _, id := range day {
			last[id] = n + 1
		}
	}
	order := slices.DeleteFunc(slices.Clone(pool), func(f Film) bool { return last[f.IMDBID] == 0 })
	for range count {
		slices.SortFunc(order, func(a, b Film) int {
			return cmp.Or(cmp.Compare(last[a.IMDBID], last[b.IMDBID]),
				cmp.Compare(b.Votes, a.Votes), cmp.Compare(a.IMDBID, b.IMDBID))
		})
		abroad := slices.IndexFunc(order, func(f Film) bool { return f.Abroad })
		if abroad < 0 {
			return out
		}
		played := []Film{order[abroad]}
		for _, f := range order {
			if len(played) < Rounds && fits(f, played) {
				played = append(played, f)
			}
		}
		if len(played) < Rounds {
			return out
		}
		slices.SortStableFunc(played, func(a, b Film) int { return cmp.Compare(b.Votes, a.Votes) })
		day := make(Day, 0, Rounds)
		for _, f := range played {
			day = append(day, f.IMDBID)
			last[f.IMDBID] = len(out) + 1
		}
		out = append(out, day)
	}
	return out
}
