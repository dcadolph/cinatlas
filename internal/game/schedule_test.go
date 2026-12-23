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
	first, err := Extend(testPool(100), nil)
	if err != nil || len(first) != 20 {
		t.Fatalf("Extend = %d days, %v, want 20", len(first), err)
	}
	again, _ := Extend(testPool(100), nil)
	if diff := cmp.Diff(first, again); diff != "" {
		t.Errorf("second build differs (-first +second):\n%s", diff)
	}
	longer, err := Extend(testPool(150), first)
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
	days, err := Extend(pool, nil)
	if err != nil || len(days) != 20 {
		t.Errorf("Extend = %d days, %v, want 20", len(days), err)
	}
	pool[0].Abroad = false
	days, err = Extend(pool, nil)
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
	days, err := Extend(pool, nil)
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
