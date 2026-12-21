package web

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestHomePool checks that every pool spot names a place, sits on a real
// coordinate, names at least one film with its release date, links its own
// place page, belongs to a known region and a country, and appears once, that
// every region holds more spots than it shows in a day, so the globe changes
// from day to day, and that the release table names no film off the pins.
func TestHomePool(t *testing.T) {
	t.Parallel()
	pool := homePool()
	daily := make(map[string]int, len(homeRegions))
	for _, region := range homeRegions {
		daily[region.Name] = region.Daily
	}
	held := make(map[string]int)
	seen := make(map[string]bool)
	country := regexp.MustCompile(`^[A-Z]{2}$`)
	south := false
	named := make(map[string]bool)
	for _, spot := range pool {
		if strings.TrimSpace(spot.Name) == "" {
			t.Errorf("spot %+v has no name", spot)
		}
		if seen[spot.Name] {
			t.Errorf("spot %q appears twice", spot.Name)
		}
		seen[spot.Name] = true
		if spot.Lat < -90 || spot.Lat > 90 || spot.Lon < -180 || spot.Lon > 180 {
			t.Errorf("spot %q has coordinate %v,%v off the globe", spot.Name, spot.Lat, spot.Lon)
		}
		if spot.Lat < 0 {
			south = true
		}
		if len(spot.Films) == 0 {
			t.Errorf("spot %q names no films", spot.Name)
		}
		if len(spot.Released) != len(spot.Films) {
			t.Errorf("spot %q has %d release dates for %d films", spot.Name, len(spot.Released), len(spot.Films))
		}
		for j, film := range spot.Films {
			named[film] = true
			if j >= len(spot.Released) {
				break
			}
			if _, err := time.Parse(time.DateOnly, spot.Released[j]); err != nil {
				t.Errorf("spot %q film %q has release date %q, want YYYY-MM-DD", spot.Name, film, spot.Released[j])
			}
		}
		u, err := url.Parse(spot.Place)
		if err != nil || u.Path != "/place" || u.Query().Get("q") != spot.Name {
			t.Errorf("spot %q links %q, want its own place page", spot.Name, spot.Place)
		}
		if _, ok := daily[spot.Region]; !ok {
			t.Errorf("spot %q has unknown region %q", spot.Name, spot.Region)
		}
		if !country.MatchString(spot.Country) {
			t.Errorf("spot %q has country %q, want a two-letter code", spot.Name, spot.Country)
		}
		held[spot.Region]++
	}
	for _, region := range homeRegions {
		if held[region.Name] <= region.Daily {
			t.Errorf("region %q holds %d spots and shows %d a day, want more held than shown",
				region.Name, held[region.Name], region.Daily)
		}
	}
	if !south {
		t.Error("no spot lies south of the equator, so half the globe turns past empty")
	}
	for film := range homeReleases {
		if !named[film] {
			t.Errorf("release table names %q, which no pin shows", film)
		}
	}
}

// TestHomeAnniversary checks that a spot marks the day its film first came
// out in each later year, and never a film's own first day or another day.
func TestHomeAnniversary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Released []string
		Day      string
		Want     bool
	}{{ // Test 0: Fifty-four years to the day.
		Released: []string{"1972-03-14"},
		Day:      "2026-03-14",
		Want:     true,
	}, { // Test 1: The second film matches.
		Released: []string{"1990-01-01", "2001-12-07"},
		Day:      "2026-12-07",
		Want:     true,
	}, { // Test 2: The day before.
		Released: []string{"1972-03-14"},
		Day:      "2026-03-13",
		Want:     false,
	}, { // Test 3: The same day of another month.
		Released: []string{"1972-04-14"},
		Day:      "2026-03-14",
		Want:     false,
	}, { // Test 4: The day it first came out is no anniversary.
		Released: []string{"2026-07-15"},
		Day:      "2026-07-15",
		Want:     false,
	}, { // Test 5: One year on is.
		Released: []string{"2026-07-15"},
		Day:      "2027-07-15",
		Want:     true,
	}, { // Test 6: A film not yet out has none.
		Released: []string{"2027-01-14"},
		Day:      "2026-01-14",
		Want:     false,
	}, { // Test 7: An unreadable date is skipped.
		Released: []string{""},
		Day:      "2026-03-14",
		Want:     false,
	}, { // Test 8: An unreadable day matches nothing.
		Released: []string{"1972-03-14"},
		Day:      "March 14",
		Want:     false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			spot := homeSpot{Name: "Somewhere", Released: test.Released}
			if got := homeAnniversary(spot, test.Day); got != test.Want {
				t.Errorf("homeAnniversary(%v, %q) = %v, want %v", test.Released, test.Day, got, test.Want)
			}
		})
	}
}

// TestPickHomeSpotsAnniversary checks every day of a year: a region shows its
// anniversary spots ahead of the rest, as many as its daily share allows.
func TestPickHomeSpotsAnniversary(t *testing.T) {
	t.Parallel()
	pool := homePool()
	start := time.Date(2028, time.January, 1, 0, 0, 0, 0, time.UTC)
	marked := 0
	for d := range 366 {
		day := homeDay(start.AddDate(0, 0, d))
		held := make(map[string]int)
		for _, spot := range pool {
			if homeAnniversary(spot, day) {
				held[spot.Region]++
				marked++
			}
		}
		shown := make(map[string]int)
		for _, i := range pickHomeSpots(pool, day) {
			if homeAnniversary(pool[i], day) {
				shown[pool[i].Region]++
			}
		}
		for _, region := range homeRegions {
			if want := min(held[region.Name], region.Daily); shown[region.Name] != want {
				t.Errorf("%s: region %q shows %d anniversary spots, want %d", day, region.Name, shown[region.Name], want)
			}
		}
	}
	if marked == 0 {
		t.Error("no spot has an anniversary all year, so the check proves nothing")
	}
}

// TestPickHomeSpots checks one day's pick: every region shows its daily share,
// no spot repeats, and a region spreads across as many countries as it can.
func TestPickHomeSpots(t *testing.T) {
	t.Parallel()
	pool := homePool()
	tests := []struct {
		Day string
	}{{ // Test 0: An ordinary day.
		Day: "2026-12-07",
	}, { // Test 1: A leap day.
		Day: "2028-02-29",
	}, { // Test 2: The first day of a year.
		Day: "2027-01-01",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			picks := pickHomeSpots(pool, test.Day)
			if diff := cmp.Diff(picks, pickHomeSpots(pool, test.Day)); diff != "" {
				t.Errorf("same day picked differently (-first +second):\n%s", diff)
			}
			shown := make(map[string]int)
			countries := make(map[string]map[string]bool)
			seen := make(map[int]bool)
			for _, i := range picks {
				if seen[i] {
					t.Errorf("spot %q picked twice", pool[i].Name)
				}
				seen[i] = true
				spot := pool[i]
				shown[spot.Region]++
				if countries[spot.Region] == nil {
					countries[spot.Region] = make(map[string]bool)
				}
				countries[spot.Region][spot.Country] = true
			}
			for _, region := range homeRegions {
				if shown[region.Name] != region.Daily {
					t.Errorf("region %q shows %d spots, want %d", region.Name, shown[region.Name], region.Daily)
				}
				held := make(map[string]bool)
				for _, spot := range pool {
					if spot.Region == region.Name {
						held[spot.Country] = true
					}
				}
				want := min(region.Daily, len(held))
				if got := len(countries[region.Name]); got != want {
					t.Errorf("region %q spans %d countries, want %d", region.Name, got, want)
				}
			}
		})
	}
}

// TestPickHomeSpotsRotates checks that the set changes from one day to the
// next and that every spot in the pool comes up within a season.
func TestPickHomeSpotsRotates(t *testing.T) {
	t.Parallel()
	pool := homePool()
	start := time.Date(2026, time.December, 7, 0, 0, 0, 0, time.UTC)
	shown := make(map[int]bool)
	var last []int
	for d := range 120 {
		picks := pickHomeSpots(pool, homeDay(start.AddDate(0, 0, d)))
		if last != nil && slices.Equal(picks, last) {
			t.Errorf("day %d repeats the day before", d)
		}
		last = picks
		for _, i := range picks {
			shown[i] = true
		}
	}
	for i, spot := range pool {
		if !shown[i] {
			t.Errorf("spot %q never shows in 120 days", spot.Name)
		}
	}
}

// TestHomePinsJS checks that the inline pin block parses back, carries the day
// before the server's date through two days after it, and that each day's
// picks point at the spots that day picks.
func TestHomePinsJS(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.December, 7, 23, 30, 0, 0, time.UTC)
	raw, err := homePinsJS(now, nil)
	if err != nil {
		t.Fatalf("homePinsJS: %v", err)
	}
	var got homePins
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("home pins do not parse: %v", err)
	}
	if got.Today != "2026-12-07" {
		t.Errorf("today is %q, want 2026-12-07", got.Today)
	}
	var days []string
	for day := range got.Days {
		days = append(days, day)
	}
	slices.Sort(days)
	if diff := cmp.Diff([]string{"2026-12-06", "2026-12-07", "2026-12-08", "2026-12-09"}, days); diff != "" {
		t.Errorf("carried days mismatch (-want +got):\n%s", diff)
	}
	pool := homePool()
	for day, picks := range got.Days {
		var want, names []string
		for _, i := range pickHomeSpots(pool, day) {
			want = append(want, pool[i].Name)
		}
		for _, j := range picks {
			if j < 0 || j >= len(got.Spots) {
				t.Fatalf("day %s points at spot %d of %d", day, j, len(got.Spots))
			}
			names = append(names, got.Spots[j].Name)
		}
		if diff := cmp.Diff(want, names); diff != "" {
			t.Errorf("day %s picks mismatch (-want +got):\n%s", day, diff)
		}
	}
	if strings.Contains(string(raw), `"Region"`) || strings.Contains(string(raw), `"region"`) {
		t.Error("inline pins carry the region, which only the server needs")
	}
}

// TestReleasedSpots checks that a pin keeps only the films out by the day,
// and that a pin left with none drops out.
func TestReleasedSpots(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Pool      []homeSpot
		Day       string
		WantFilms map[string][]string
	}{{ // Test 0: A film releasing after the day leaves its pin.
		Pool: []homeSpot{{Name: "Lagos", Films: []string{"Soon", "Out"},
			Released: []string{"2027-01-14", "2014-10-30"}}},
		Day:       "2026-12-21",
		WantFilms: map[string][]string{"Lagos": {"Out"}},
	}, { // Test 1: A pin with nothing out yet drops.
		Pool: []homeSpot{{Name: "Nowhere", Films: []string{"Soon"}, Released: []string{"2027-01-14"}},
			{Name: "Rome", Films: []string{"Roman Holiday"}, Released: []string{"1953-08-26"}}},
		Day:       "2026-12-21",
		WantFilms: map[string][]string{"Rome": {"Roman Holiday"}},
	}, { // Test 2: A film releasing on the day counts.
		Pool:      []homeSpot{{Name: "Today", Films: []string{"Opening"}, Released: []string{"2026-12-21"}}},
		Day:       "2026-12-21",
		WantFilms: map[string][]string{"Today": {"Opening"}},
	}, { // Test 3: A film with no date stays off.
		Pool:      []homeSpot{{Name: "Blank", Films: []string{"Undated"}, Released: []string{""}}},
		Day:       "2026-12-21",
		WantFilms: map[string][]string{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := map[string][]string{}
			for _, spot := range releasedSpots(test.Pool, test.Day) {
				got[spot.Name] = spot.Films
				if len(spot.Released) != len(spot.Films) {
					t.Errorf("spot %q has %d dates for %d films", spot.Name, len(spot.Released), len(spot.Films))
				}
			}
			if diff := cmp.Diff(test.WantFilms, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHomePinsReleased checks that the live pool, built for a day, names no
// film released after it.
func TestHomePinsReleased(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, spot := range buildHomePins(now, nil).Spots {
		for i, film := range spot.Films {
			if spot.Released[i] > "2026-12-21" {
				t.Errorf("spot %q pins %q, released %s", spot.Name, film, spot.Released[i])
			}
		}
	}
}
