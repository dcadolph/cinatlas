package game

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestDefault checks the data built into the program: it parses, its days
// keep every rule, and every film dealt offers one right place among six.
func TestDefault(t *testing.T) {
	t.Parallel()
	g := Default()
	if len(g.films) < 100 || len(g.days) < 20 {
		t.Fatalf("pool has %d films and %d days, want at least 100 and 20", len(g.films), len(g.days))
	}
	for n := range g.days {
		films, ok := g.Day(n + 1)
		if !ok || len(films) != Rounds {
			t.Fatalf("Day(%d) = %d films, %v", n+1, len(films), ok)
		}
		for _, film := range films {
			offered := g.Offered(n+1, film)
			if len(offered) != Choices {
				t.Errorf("day %d: %s offers %d places, want %d", n+1, film.Title, len(offered), Choices)
			}
			var right int
			for _, spot := range offered {
				if _, km := Nearest(spot, film.Real); km < choiceKM {
					right++
				}
			}
			if right != 1 {
				t.Errorf("day %d: %s offers %d right places, want 1", n+1, film.Title, right)
			}
			if diff := cmp.Diff(offered, g.Offered(n+1, film)); diff != "" {
				t.Errorf("day %d: %s offers other places the second time:\n%s", n+1, film.Title, diff)
			}
		}
	}
}

// TestOfferedSpread checks that the right place does not always sit in one
// position.
func TestOfferedSpread(t *testing.T) {
	t.Parallel()
	g, at := Default(), map[int]int{}
	for i, film := range g.films {
		at[slices.Index(g.Offered(i+1, film), film.Real[0])]++
	}
	for position := range Choices {
		if at[position] == 0 {
			t.Errorf("the right place never sits at %d of %v", position, at)
		}
	}
}

// TestDay checks that only dealt days are games.
func TestDay(t *testing.T) {
	t.Parallel()
	g := Default()
	for _, number := range []int{-1, 0, len(g.days) + 1} {
		if _, ok := g.Day(number); ok {
			t.Errorf("Day(%d) is a game, want none", number)
		}
	}
}

// TestNewest checks that a game opens with the first time zone's midnight.
func TestNewest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Before    time.Duration
		WantNewer int
	}{{ // Test 0: A minute before day 1 starts anywhere.
		Before: firstZone + time.Minute, WantNewer: 0,
	}, { // Test 1: Day 1 has started in the first zone.
		Before: firstZone, WantNewer: 1,
	}, { // Test 2: Midnight in Greenwich is still day 1 there.
		Before: 0, WantNewer: 1,
	}, { // Test 3: Ten in the morning in Greenwich, day 2 in the first zone.
		Before: -10 * time.Hour, WantNewer: 2,
	}, { // Test 4: Long before launch.
		Before: 72 * time.Hour, WantNewer: -2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := Newest(launch.Add(-test.Before)); got != test.WantNewer {
				t.Errorf("Newest = %d, want %d", got, test.WantNewer)
			}
		})
	}
}

// TestParse checks that broken data is refused.
func TestParse(t *testing.T) {
	t.Parallel()
	const whole = `{"imdb":"tt1","tmdb":1,"title":"A","year":2000,"still":"/a.jpg","story":"Paris",` +
		`"text":"Shot in Rome.","article":"https://example.com","real":[{"name":"Rome","lat":41.9,"lon":12.5}]}`
	tests := []struct {
		In   string
		Want error
	}{{ // Test 0: A whole film.
		In: "[" + whole + "]",
	}, { // Test 1: Not JSON.
		In: "[", Want: ErrParse,
	}, { // Test 2: An unknown key.
		In: `[{"name":"A"}]`, Want: ErrParse,
	}, { // Test 3: A film with nothing to show.
		In: `[{"imdb":"tt1"}]`, Want: ErrParse,
	}, { // Test 4: One film twice.
		In: "[" + whole + "," + whole + "]", Want: ErrParse,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if _, err := ParseFilms([]byte(test.In)); !errors.Is(err, test.Want) {
				t.Errorf("ParseFilms = %v, want %v", err, test.Want)
			}
		})
	}
	if _, err := ParseDays([]byte("{")); !errors.Is(err, ErrParse) {
		t.Errorf("ParseDays = %v, want %v", err, ErrParse)
	}
}

// TestDefaultNeverRunsDry checks the built-in game has a day ten years out,
// and counts the days of new films left.
func TestDefaultNeverRunsDry(t *testing.T) {
	t.Parallel()
	g := Default()
	if films, ok := g.Day(g.dealt + replayDays); !ok || len(films) != Rounds {
		t.Errorf("day %d has %d films, want %d", g.dealt+replayDays, len(films), Rounds)
	}
	for testNum, test := range []struct {
		Now  time.Time
		Want int
	}{
		{Now: launch, Want: g.dealt - 1},                  // Test 0: The first day.
		{Now: launch.AddDate(0, 0, g.dealt-1), Want: 0},   // Test 1: The last day dealt.
		{Now: launch.AddDate(0, 0, g.dealt+100), Want: 0}, // Test 2: Long after.
	} {
		if got := g.Left(test.Now); got != test.Want {
			t.Errorf("test %d: Left = %d, want %d", testNum, got, test.Want)
		}
	}
}

// TestOfferedHolds checks a film joining the pool leaves nearly every round's
// choices as they were, and that a place once offered can still be picked.
func TestOfferedHolds(t *testing.T) {
	t.Parallel()
	whole := Default()
	fewer := &Game{films: whole.films[1:], byID: whole.byID, days: whole.days}
	rounds, changed := 0, 0
	for number := 1; number <= 23; number++ {
		films, _ := whole.Day(number)
		for _, film := range films {
			before, after := fewer.Offered(number, film), whole.Offered(number, film)
			rounds++
			if !slices.Equal(before, after) {
				changed++
			}
			for _, spot := range before {
				if _, ok := whole.Place(spot.Name); !ok {
					t.Errorf("day %d: %s can no longer be picked", number, spot.Name)
				}
			}
		}
	}
	if changed*4 > rounds {
		t.Errorf("one film changed %d of %d rounds, want few", changed, rounds)
	}
	if _, ok := whole.Place("Nowhere"); ok {
		t.Error("a place no film has can be picked")
	}
}
