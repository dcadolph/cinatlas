package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// fakeAudit lists every pin's own films at its place, padded to the place
// floor, except that Lisbon lists only its first film, Dubrovnik lists its
// films with no padding, The Third Man is unconfirmed in Vienna, and Rome's
// lookup fails.
type fakeAudit struct{}

// FilmsAt answers from the home pool.
func (fakeAudit) FilmsAt(_ context.Context, place string) ([]wikidata.Film, error) {
	if place == "Rome" {
		return nil, fmt.Errorf("lookup failed")
	}
	for _, spot := range homePool() {
		if spot.Name != place {
			continue
		}
		films := spot.Films
		if place == "Lisbon" {
			films = films[:1]
		}
		var out []wikidata.Film
		for _, f := range films {
			out = append(out, wikidata.Film{Title: f, Unconfirmed: place == "Vienna" && f == "The Third Man"})
		}
		if place != "Dubrovnik" {
			for i := range floorPlaceFilms {
				out = append(out, wikidata.Film{Title: fmt.Sprintf("Filler %d", i)})
			}
		}
		return out, nil
	}
	return nil, nil
}

// DroppedAt counts one wrong title everywhere.
func (fakeAudit) DroppedAt(context.Context, string) (map[string]int, error) {
	return map[string]int{wikidata.DropWrong: 1}, nil
}

// TestAuditPlaces checks that a pin film its place page no longer lists, or
// lists unconfirmed, is hidden, that the others stay, that a pin whose page is below the place
// floor hides every film, and that a place whose lookup fails keeps the gaps
// it had.
func TestAuditPlaces(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.pinGaps.set(map[string]map[string]bool{"Rome": {titleKey("Ben-Hur"): true}})
	s.UsePlaceAudit(fakeAudit{})
	s.auditPlaces(t.Context())
	tests := []struct {
		Spot string
		Film string
		Want bool
	}{
		{Spot: "Lisbon", Film: "The Ninth Gate", Want: true},
		{Spot: "Lisbon", Film: "On Her Majesty's Secret Service", Want: false},
		{Spot: "Rome", Film: "Ben-Hur", Want: true},
		{Spot: "Rome", Film: "Roman Holiday", Want: false},
		{Spot: "Vienna", Film: "The Third Man", Want: true},
		{Spot: "Vienna", Film: "Amadeus", Want: false},
	}
	for _, spot := range homePool() {
		if spot.Name == "Dubrovnik" {
			for _, film := range spot.Films {
				tests = append(tests, struct {
					Spot string
					Film string
					Want bool
				}{Spot: "Dubrovnik", Film: film, Want: true})
			}
		}
	}
	for _, test := range tests {
		if got := s.pinGaps.hidden(test.Spot, test.Film); got != test.Want {
			t.Errorf("hidden(%q, %q) = %v, want %v", test.Spot, test.Film, got, test.Want)
		}
	}
	for _, spot := range buildHomePins(time.Now(), s.pinGaps).Spots {
		if spot.Name != "Lisbon" {
			continue
		}
		if diff := cmp.Diff([]string{"On Her Majesty's Secret Service"}, spot.Films); diff != "" {
			t.Errorf("Lisbon pin mismatch (-want +got):\n%s", diff)
		}
	}
}

// TestTitleKey checks titles written differently by two sources match.
func TestTitleKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		A, B string
		Want bool
	}{
		{A: "Mission: Impossible - Ghost Protocol", B: "Mission: Impossible – Ghost Protocol", Want: true},
		{A: "Amélie", B: "amélie", Want: true},
		{A: "Heat", B: "Heat 2", Want: false},
	}
	for _, test := range tests {
		if got := titleKey(test.A) == titleKey(test.B); got != test.Want {
			t.Errorf("%q vs %q: match %v, want %v", test.A, test.B, got, test.Want)
		}
	}
}

// TestWithoutGaps checks a pin loses hidden films and drops when none are
// left, and that no gaps hide nothing.
func TestWithoutGaps(t *testing.T) {
	t.Parallel()
	pool := []homeSpot{
		{Name: "A", Films: []string{"One", "Two"}, Released: []string{"2001-01-01", "2002-01-01"}},
		{Name: "B", Films: []string{"Three"}, Released: []string{"2003-01-01"}},
	}
	gaps := &pinGaps{}
	gaps.set(map[string]map[string]bool{"A": {"one": true}, "B": {"three": true}})
	got := withoutGaps(pool, gaps)
	want := []homeSpot{{Name: "A", Films: []string{"Two"}, Released: []string{"2002-01-01"}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(pool, withoutGaps(pool, nil)); diff != "" {
		t.Errorf("nil gaps changed the pool (-want +got):\n%s", diff)
	}
}

// namesakesFunc adapts a function to the Namesaker interface.
type namesakesFunc func(place string) ([]wikidata.Namesake, error)

// Namesakes calls the underlying function.
func (f namesakesFunc) Namesakes(_ context.Context, place string) ([]wikidata.Namesake, error) {
	return f(place)
}

// TestPlaceAlso checks a place page names the other places that share its
// name, each linked to its own page, and names none when the lookup fails.
func TestPlaceAlso(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Namesakes   namesakesFunc
		WantPresent bool
	}{{ // Test 0: A namesake shows, linked by its qualified name.
		Namesakes: func(string) ([]wikidata.Namesake, error) {
			return []wikidata.Namesake{{Name: "Los Angeles, Chile"}}, nil
		},
		WantPresent: true,
	}, { // Test 1: A failed lookup shows no line.
		Namesakes: func(string) ([]wikidata.Namesake, error) {
			return nil, errors.New("search failed")
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.UseNamesakes(test.Namesakes)
			site := httptest.NewServer(s.Routes())
			t.Cleanup(site.Close)
			status, body := fetch(t, site, "/place?q=los+angeles")
			if status != http.StatusOK {
				t.Fatalf("status %d", status)
			}
			line := `Also: <a href="/place?q=Los%20Angeles%2c%20Chile">Los Angeles, Chile</a>`
			if got := strings.Contains(body, line); got != test.WantPresent {
				t.Errorf("Also line present = %v, want %v", got, test.WantPresent)
			}
		})
	}
}

// TestHomeShelves checks the home page shows the shelves the build left,
// with people opening their globes, and that a shelf the build left empty
// is hidden.
func TestHomeShelves(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.shelves.trending = []model.Movie{{TMDBID: 3, Title: "Trending Now", Year: 2026}}
	s.shelves.people = []model.Person{{TMDBID: 5, Name: "Michael Mann"}}
	s.shelves.surprise = []model.Movie{{TMDBID: 1, Title: "Heat", Year: 1995}}
	site := httptest.NewServer(s.Routes())
	t.Cleanup(site.Close)
	_, body := fetch(t, site, "/")
	for _, want := range []string{
		"Shot somewhere you would not guess", "Heat", "Now trending", "Trending Now",
		"Popular people", `href="/globe?person=5"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home page lacks %q", want)
		}
	}
	if strings.Contains(body, "In theaters") {
		t.Error("home page shows an empty in-theaters shelf")
	}
}

// TestFlooredTitles checks a shelf keeps the titles that meet the floor, in
// order and capped, and hides when too few do.
func TestFlooredTitles(t *testing.T) {
	t.Parallel()
	movies := make([]model.Movie, maxShelf+4)
	for i := range movies {
		movies[i] = model.Movie{TMDBID: i + 1}
	}
	tests := []struct {
		Passing   int
		WantCount int
	}{{ // Test 0: Every title passes, so the shelf is capped.
		Passing: len(movies), WantCount: maxShelf,
	}, { // Test 1: Exactly the shelf minimum passes.
		Passing: floorShelfCards, WantCount: floorShelfCards,
	}, { // Test 2: One short of the minimum hides the shelf.
		Passing: floorShelfCards - 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := flooredTitles(t.Context(), movies, func(_ context.Context, m model.Movie) bool {
				return m.TMDBID <= test.Passing
			})
			if len(got) != test.WantCount {
				t.Errorf("kept %d titles, want %d", len(got), test.WantCount)
			}
			for i := 1; i < len(got); i++ {
				if got[i].TMDBID < got[i-1].TMDBID {
					t.Errorf("titles out of order: %v", got)
				}
			}
		})
	}
}

// TestSurpriseShelf checks the surprise shelf comes first only when full
// enough, and otherwise follows the people shelf.
func TestSurpriseShelf(t *testing.T) {
	t.Parallel()
	const surprise, trending, people = "Shot somewhere you would not guess", "Now trending", "Popular people"
	tests := []struct {
		Cards     int
		WantOrder []string
	}{{ // Test 0: Enough cards lead the page.
		Cards: surpriseLead, WantOrder: []string{surprise, trending, people},
	}, { // Test 1: One short follows the people.
		Cards: surpriseLead - 1, WantOrder: []string{trending, people, surprise},
	}, { // Test 2: No cards, no shelf.
		WantOrder: []string{trending, people},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.shelves.trending = []model.Movie{{TMDBID: 3, Title: "Trending Now"}}
			s.shelves.people = []model.Person{{TMDBID: 5, Name: "Michael Mann"}}
			for i := range test.Cards {
				s.shelves.surprise = append(s.shelves.surprise, model.Movie{TMDBID: i + 10, Title: "Heat"})
			}
			site := httptest.NewServer(s.Routes())
			t.Cleanup(site.Close)
			_, body := fetch(t, site, "/")
			var got []string
			for _, line := range strings.Split(body, "\n") {
				for _, name := range []string{surprise, trending, people} {
					if strings.Contains(line, "<h2>"+name+"</h2>") {
						got = append(got, name)
					}
				}
			}
			if diff := cmp.Diff(test.WantOrder, got); diff != "" {
				t.Errorf("shelf order mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestArticleSurprise checks a surprise needs a stand-in shot at a place the
// title's article names.
func TestArticleSurprise(t *testing.T) {
	t.Parallel()
	toronto := model.Location{Name: "Toronto", Source: "wikipedia"}
	recorded := model.Location{Name: "Toronto", Source: "wikidata"}
	boston := model.Location{Name: "Boston"}
	montreal := model.Location{Name: "Montreal", Source: "wikidata"}
	tests := []struct {
		In         *locate.Located
		WantResult bool
	}{{ // Test 0: The article names where it was shot.
		In: &locate.Located{Filming: []model.Location{toronto},
			StandIns: []model.StandIn{{Shot: toronto, Played: boston}}}, WantResult: true,
	}, { // Test 1: Only Wikidata records it.
		In: &locate.Located{Filming: []model.Location{recorded},
			StandIns: []model.StandIn{{Shot: recorded, Played: boston}}},
	}, { // Test 2: The article names a place that played itself.
		In: &locate.Located{Filming: []model.Location{toronto}},
	}, { // Test 3: The article's pair is not first but the page leads with it.
		In: &locate.Located{Filming: []model.Location{montreal, toronto},
			StandIns: []model.StandIn{{Shot: montreal, Played: boston}, {Shot: toronto, Played: boston}}},
		WantResult: true,
	}, { // Test 4: The article's pair is unconfirmed.
		In: &locate.Located{Filming: []model.Location{montreal, toronto}, Unconfirmed: []string{"Toronto"},
			StandIns: []model.StandIn{{Shot: toronto, Played: boston}, {Shot: montreal, Played: boston}}},
	}, { // Test 5: Nothing located.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := articleSurprise(test.In); got != test.WantResult {
				t.Errorf("articleSurprise = %v, want %v", got, test.WantResult)
			}
		})
	}
}

// TestSubjectsChecked checks a finished check wakes the shelf build once,
// however many finish before it runs, and never blocks.
func TestSubjectsChecked(t *testing.T) {
	t.Parallel()
	h := newHomeShelves()
	h.subjectsChecked()
	h.subjectsChecked()
	if len(h.checked) != 1 {
		t.Errorf("%d builds waiting, want 1", len(h.checked))
	}
}

// TestSetSurprise checks a settled pick or a pick for a new day always shows,
// and an unsettled retry of the same day shows only when it is no shorter.
func TestSetSurprise(t *testing.T) {
	t.Parallel()
	cards := func(n int) []model.Movie {
		movies := make([]model.Movie, n)
		for i := range movies {
			movies[i] = model.Movie{TMDBID: i + 1}
		}
		return movies
	}
	tests := []struct {
		ShownDay     string
		ShownCards   int
		ShownSettled bool
		Cards        int
		Settled      bool
		WantShown    bool
		WantCards    int
		WantDue      bool
	}{{ // Test 0: The first pick of the day shows though a source failed.
		ShownDay: "d1", ShownCards: 12, ShownSettled: true, Cards: 0,
		WantShown: true, WantCards: 0, WantDue: true,
	}, { // Test 1: A shorter unsettled retry keeps the shown shelf.
		ShownDay: "d2", ShownCards: 6, Cards: 2,
		WantCards: 6, WantDue: true,
	}, { // Test 2: An unsettled retry as long as the shown shelf replaces it.
		ShownDay: "d2", ShownCards: 6, Cards: 6,
		WantShown: true, WantCards: 6, WantDue: true,
	}, { // Test 3: A settled retry replaces the shown shelf, however short.
		ShownDay: "d2", ShownCards: 6, Cards: 2, Settled: true,
		WantShown: true, WantCards: 2,
	}, { // Test 4: A settled pick of a new day shows and stands.
		ShownDay: "d1", ShownCards: 6, ShownSettled: true, Cards: 9, Settled: true,
		WantShown: true, WantCards: 9,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			h := newHomeShelves()
			h.surprise, h.surpriseDay, h.surpriseSettled = cards(test.ShownCards), test.ShownDay, test.ShownSettled
			if got := h.setSurprise("d2", cards(test.Cards), test.Settled); got != test.WantShown {
				t.Errorf("setSurprise = %v, want %v", got, test.WantShown)
			}
			if len(h.surprise) != test.WantCards {
				t.Errorf("shelf shows %d cards, want %d", len(h.surprise), test.WantCards)
			}
			if got := h.surpriseDue("d2"); got != test.WantDue {
				t.Errorf("surpriseDue = %v, want %v", got, test.WantDue)
			}
		})
	}
}

// TestSurpriseDue checks a fresh shelf and a settled shelf of another day are
// both picked again.
func TestSurpriseDue(t *testing.T) {
	t.Parallel()
	h := newHomeShelves()
	if !h.surpriseDue("d1") {
		t.Error("a shelf never picked is not due")
	}
	h.setSurprise("d1", nil, true)
	if h.surpriseDue("d1") {
		t.Error("a settled shelf is due again the same day")
	}
	if !h.surpriseDue("d2") {
		t.Error("a settled shelf is not due on the next day")
	}
}

// TestShelfTitlesSettled checks a surprise pick settles only when there were
// subjects and every title it checked came back in full.
func TestShelfTitlesSettled(t *testing.T) {
	t.Parallel()
	heat := []promptEntry{{Name: "Heat"}}
	tests := []struct {
		Entries     []promptEntry
		Err         error
		Partial     bool
		WantSettled bool
	}{{  // Test 0: No subjects yet, before the first check.
	}, { // Test 1: Every title checked in full.
		Entries: heat, WantSettled: true,
	}, { // Test 2: A Wikipedia source failed, so the answer was partial.
		Entries: heat, Partial: true,
	}, { // Test 3: The lookup failed outright.
		Entries: heat, Err: errors.New("throttle: host too busy"),
	}, { // Test 4: The subject has no title, which a retry cannot change.
		Entries: []promptEntry{{Name: "zzz"}}, WantSettled: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.locator = testAtlas{calls: new(atomic.Int32), err: test.Err, partial: test.Partial}
			_, settled := s.shelfTitles(t.Context(), test.Entries)
			if settled != test.WantSettled {
				t.Errorf("settled = %v, want %v", settled, test.WantSettled)
			}
		})
	}
}
