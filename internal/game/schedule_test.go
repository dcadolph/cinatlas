package game

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// testPool returns n films, each at its own place, every fourth from abroad.
func testPool(n int) []Film {
	pool := make([]Film, n)
	for i := range pool {
		pool[i] = Film{
			IMDBID: fmt.Sprintf("tt%04d", i), Votes: 10_000 - i, Abroad: i%4 == 0,
			Real: []Spot{{Lat: float64(i%60) - 30, Lon: float64(i) - 90}},
		}
	}
	return pool
}

// TestExtend checks that a full pool fills its days, that days already played
// never change, and that the result is the same every time.
func TestExtend(t *testing.T) {
	t.Parallel()
	first, err := Extend(testPool(100), nil, 0)
	if err != nil || len(first) != 20 {
		t.Fatalf("Extend = %d days, %v, want 20", len(first), err)
	}
	again, _ := Extend(testPool(100), nil, 0)
	if diff := cmp.Diff(first, again); diff != "" {
		t.Errorf("second build differs (-first +second):\n%s", diff)
	}
	longer, err := Extend(testPool(150), first, 0)
	if err != nil || len(longer) != 30 {
		t.Fatalf("Extend = %d days, %v, want 30", len(longer), err)
	}
	if diff := cmp.Diff(first, longer[:20]); diff != "" {
		t.Errorf("played days changed (-want +got):\n%s", diff)
	}
	if err := Check(testPool(150), longer); err != nil {
		t.Errorf("Check = %v", err)
	}
}

// TestExtendScarce checks that a pool with just enough films from abroad still
// fills every day, and that one with too few gives the days it can.
func TestExtendScarce(t *testing.T) {
	t.Parallel()
	pool := testPool(100)
	for i := range pool {
		pool[i].Abroad = i%5 == 0
	}
	days, err := Extend(pool, nil, 0)
	if err != nil || len(days) != 20 {
		t.Errorf("Extend = %d days, %v, want 20", len(days), err)
	}
	pool[0].Abroad = false
	days, err = Extend(pool, nil, 0)
	if err != nil || len(days) != 19 {
		t.Errorf("Extend = %d days, %v, want 19", len(days), err)
	}
	if err := Check(pool, days); err != nil {
		t.Errorf("Check = %v", err)
	}
}

// TestExtendShort checks that films too close to share a day are not forced
// into one.
func TestExtendShort(t *testing.T) {
	t.Parallel()
	pool := testPool(10)
	for i := range pool {
		pool[i].Real = []Spot{{Lat: 1, Lon: 1}}
	}
	days, err := Extend(pool, nil, 0)
	if err != nil || len(days) != 0 {
		t.Errorf("Extend = %d days, %v, want none", len(days), err)
	}
}

// TestCheck checks that each rule is held.
func TestCheck(t *testing.T) {
	t.Parallel()
	pool := testPool(12)
	near := testPool(12)
	near[1].Real = near[0].Real
	home := testPool(12)
	for i := range home {
		home[i].Abroad = false
	}
	good := Day{"tt0000", "tt0001", "tt0002", "tt0003", "tt0004"}
	tests := []struct {
		Pool []Film
		Days []Day
		Want error
	}{{ // Test 0: A day that keeps every rule.
		Pool: pool, Days: []Day{good},
	}, { // Test 1: Too few films.
		Pool: pool, Days: []Day{good[:4]}, Want: ErrSchedule,
	}, { // Test 2: A film the pool does not have.
		Pool: pool, Days: []Day{{"tt0000", "tt0001", "tt0002", "tt0003", "tt9999"}}, Want: ErrSchedule,
	}, { // Test 3: Two films at one place.
		Pool: near, Days: []Day{good}, Want: ErrSchedule,
	}, { // Test 4: The hardest film first.
		Pool: pool, Days: []Day{{"tt0004", "tt0000", "tt0001", "tt0002", "tt0003"}}, Want: ErrSchedule,
	}, { // Test 5: Nothing from abroad.
		Pool: home, Days: []Day{good}, Want: ErrSchedule,
	}, { // Test 6: A film back the next day.
		Pool: pool, Days: []Day{good, {"tt0004", "tt0005", "tt0006", "tt0007", "tt0008"}}, Want: ErrSchedule,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if err := Check(test.Pool, test.Days); !errors.Is(err, test.Want) {
				t.Errorf("Check = %v, want %v", err, test.Want)
			}
		})
	}
}

// TestReplay checks the pool is played again after the last day dealt, that
// the days dealt stay as they were, that films come back in the order they
// were played, and that every day keeps the rules.
func TestReplay(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Films    int
		Count    int
		WantRest int
	}{
		{Films: 500, Count: 150, WantRest: 90}, // Test 0: Enough films for each to rest.
		{Films: 100, Count: 200, WantRest: 15}, // Test 1: Too few, so they return sooner.
	}
	for testNum, test := range tests {
		pool := testPool(test.Films)
		days, err := Extend(pool, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		all := replay(pool, days, test.Count)
		if len(all) != len(days)+test.Count {
			t.Fatalf("test %d: %d days, want %d", testNum, len(all), len(days)+test.Count)
		}
		if diff := cmp.Diff(days, all[:len(days)]); diff != "" {
			t.Errorf("test %d: days dealt changed (-want +got):\n%s", testNum, diff)
		}
		if err := Check(pool, all); err != nil {
			t.Errorf("test %d: Check = %v", testNum, err)
		}
		last := map[string]int{}
		for n, day := range all {
			if err := Check(pool, []Day{day}); err != nil {
				t.Errorf("test %d: day %d: %v", testNum, n+1, err)
			}
			for _, id := range day {
				if before, again := last[id]; again && n-before < test.WantRest {
					t.Errorf("test %d: day %d: %s rested %d days, want %d", testNum, n+1, id, n-before, test.WantRest)
				}
				last[id] = n
			}
		}
	}
}

// TestExtendAfterReplay checks that films joining once the pool is played again
// change no day anyone may have played, and are dealt after those days.
func TestExtendAfterReplay(t *testing.T) {
	t.Parallel()
	const opened = 30
	pool := testPool(103)
	days, err := Extend(pool, nil, 0)
	if err != nil || len(days) != 20 {
		t.Fatalf("Extend = %d days, %v, want 20", len(days), err)
	}
	before, err := New(pool, days)
	if err != nil {
		t.Fatal(err)
	}
	same, err := Extend(pool, days, opened)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(days, same); diff != "" {
		t.Errorf("with nothing to deal the days changed (-want +got):\n%s", diff)
	}
	bigger := testPool(150)
	longer, err := Extend(bigger, days, opened)
	if err != nil {
		t.Fatal(err)
	}
	after, err := New(bigger, longer)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(before.days[:opened+releaseDays], after.days[:opened+releaseDays]); diff != "" {
		t.Errorf("played days changed (-want +got):\n%s", diff)
	}
	if got := after.Left(launch.AddDate(0, 0, opened-1)); got != releaseDays+10 {
		t.Errorf("Left = %d, want %d", got, releaseDays+10)
	}
	fresh := map[string]bool{}
	for _, day := range longer[opened+releaseDays:] {
		for _, id := range day {
			fresh[id] = true
		}
	}
	for _, day := range days {
		for _, id := range day {
			if fresh[id] {
				t.Errorf("%s was dealt twice", id)
			}
		}
	}
}
