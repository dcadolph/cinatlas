package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

func TestPersonGlobeCredits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []model.Credit
		WantTitles []string
	}{{ // Test 0: Films and series both stay, most voted first.
		In: []model.Credit{
			{TMDBID: 1, Kind: "movie", Title: "Drive", Votes: 10},
			{TMDBID: 2, Kind: model.MediaTV, Title: "Breaking Bad", Votes: 30, Episodes: 62},
			{TMDBID: 3, Kind: "movie", Title: "Argo", Votes: 20},
		},
		WantTitles: []string{"Breaking Bad", "Argo", "Drive"},
	}, { // Test 1: A one-episode guest spot is dropped.
		In: []model.Credit{
			{TMDBID: 4, Kind: model.MediaTV, Title: "Friends", Votes: 50, Episodes: 1},
			{TMDBID: 5, Kind: "movie", Title: "Heat", Votes: 5},
		},
		WantTitles: []string{"Heat"},
	}, { // Test 2: A series with an unknown episode count stays.
		In:         []model.Credit{{TMDBID: 6, Kind: model.MediaTV, Title: "Fargo", Votes: 7}},
		WantTitles: []string{"Fargo"},
	}, { // Test 3: A film and a series sharing an id are both kept.
		In: []model.Credit{
			{TMDBID: 7, Kind: "movie", Title: "Alien", Votes: 9},
			{TMDBID: 7, Kind: model.MediaTV, Title: "Lost", Votes: 8, Episodes: 20},
		},
		WantTitles: []string{"Alien", "Lost"},
	}, { // Test 4: Repeats, missing ids, and unknown media are dropped.
		In: []model.Credit{
			{TMDBID: 8, Kind: "movie", Title: "Jaws", Votes: 4},
			{TMDBID: 8, Kind: "movie", Title: "Jaws", Votes: 4},
			{TMDBID: 0, Kind: "movie", Title: "Untitled", Votes: 3},
			{TMDBID: 9, Title: "Mystery", Votes: 2},
		},
		WantTitles: []string{"Jaws"},
	}, { // Test 5: No credits yields no titles.
		In:         nil,
		WantTitles: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, c := range personGlobeCredits(test.In) {
				got = append(got, c.Title)
			}
			if diff := cmp.Diff(test.WantTitles, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGlobePinsServerTiming(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path        string
		WantStatus  int
		WantTimings *regexp.Regexp
	}{{ // Test 0: Actor pins report the person fetch and pin lookup times.
		Path:        "/globe/pins?person=5",
		WantStatus:  http.StatusOK,
		WantTimings: regexp.MustCompile(`^person;dur=\d+, pins;dur=\d+$`),
	}}
	routes := newTestServer(t).Routes()
	for _, test := range tests {
		t.Run(test.Path, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
			if rec.Code != test.WantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Server-Timing"); !test.WantTimings.MatchString(got) {
				t.Errorf("Server-Timing = %q, want match %s", got, test.WantTimings)
			}
		})
	}
}

// testAtlas answers like fakeAtlas, but holds each lookup until release
// closes when release is set, fails every lookup when err is set, marks every
// answer partial when partial is set, and counts its lookups.
type testAtlas struct {
	fakeAtlas
	// release holds lookups until it closes; nil answers at once.
	release chan struct{}
	// err fails every lookup when set.
	err error
	// partial marks every answer as left short by a failed source.
	partial bool
	// calls counts lookups.
	calls *atomic.Int32
}

// Locate counts the lookup, waits for release, then fails or answers.
func (a testAtlas) Locate(ctx context.Context, imdbID string) (*locate.Located, error) {
	a.calls.Add(1)
	if a.release != nil {
		select {
		case <-a.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if a.err != nil {
		return nil, a.err
	}
	located, err := a.fakeAtlas.Locate(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	located.Partial = a.partial
	return located, nil
}

// testGlobeCredits are two titles the fake TMDB answers for.
func testGlobeCredits() []model.Credit {
	return []model.Credit{
		{TMDBID: 1, Kind: "movie", Title: "Heat"},
		{TMDBID: 77, Kind: model.MediaTV, Title: "Night Shift"},
	}
}

func TestResolveCreditPinsBudget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Hold         bool
		WantPins     int
		WantResolved int
		WantPending  int
	}{{ // Test 0: Lookups inside the budget all count, with nothing pending.
		Hold: false, WantPins: 6, WantResolved: 2, WantPending: 0,
	}, { // Test 1: Lookups past the budget are reported as pending.
		Hold: true, WantPins: 0, WantResolved: 0, WantPending: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := testAtlas{calls: new(atomic.Int32)}
			if test.Hold {
				atlas.release = make(chan struct{})
				t.Cleanup(func() { close(atlas.release) })
			}
			server := newTestServer(t)
			server.locator = atlas
			server.pinsBudget = 2 * time.Second
			if test.Hold {
				server.pinsBudget = 50 * time.Millisecond
			}
			tally := server.resolveCreditPins(t.Context(), testGlobeCredits())
			got := []int{len(tally.Pins), tally.Resolved, tally.Pending}
			want := []int{test.WantPins, test.WantResolved, test.WantPending}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("pins, resolved, pending mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestResolveCreditPinsRemembersFailures(t *testing.T) {
	t.Parallel()
	atlas := testAtlas{err: errors.New("upstream down"), calls: new(atomic.Int32)}
	server := newTestServer(t)
	server.locator = atlas
	if tally := server.resolveCreditPins(t.Context(), testGlobeCredits()); tally.Resolved != 0 || tally.Pending != 0 {
		t.Fatalf("first pass resolved %d, pending %d, want 0 and 0", tally.Resolved, tally.Pending)
	}
	first := atlas.calls.Load()
	if first == 0 {
		t.Fatal("first pass made no lookups")
	}
	server.resolveCreditPins(t.Context(), testGlobeCredits())
	if got := atlas.calls.Load(); got != first {
		t.Errorf("lookups after a failure = %d, want %d", got, first)
	}
}

// TestLocateTitleRemembersPartial checks a short answer stands in for its
// title until partialMemoTTL passes, while a complete one is asked for again.
func TestLocateTitleRemembersPartial(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Partial     bool
		After       time.Duration
		WantCalls   int32
		WantPartial bool
	}{{ // Test 0: A complete answer is looked up at every ask.
		Partial: false, After: time.Minute, WantCalls: 2, WantPartial: false,
	}, { // Test 1: A short answer is remembered and still marked short.
		Partial: true, After: time.Minute, WantCalls: 1, WantPartial: true,
	}, { // Test 2: A short answer is asked for again once its time is up.
		Partial: true, After: partialMemoTTL, WantCalls: 2, WantPartial: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := testAtlas{calls: new(atomic.Int32), partial: test.Partial}
			server := newTestServer(t)
			server.locator = atlas
			start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
			server.partials.now = func() time.Time { return start }
			if _, err := server.locateTitle(t.Context(), "tt0113277"); err != nil {
				t.Fatalf("first lookup: %v", err)
			}
			server.partials.now = func() time.Time { return start.Add(test.After) }
			located, err := server.locateTitle(t.Context(), "tt0113277")
			if err != nil {
				t.Fatalf("second lookup: %v", err)
			}
			if got := atlas.calls.Load(); got != test.WantCalls {
				t.Errorf("lookups = %d, want %d", got, test.WantCalls)
			}
			if located.Partial != test.WantPartial {
				t.Errorf("Partial = %v, want %v", located.Partial, test.WantPartial)
			}
		})
	}
}

func TestGlobePinsCacheControl(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Hold      bool
		Partial   bool
		WantCache string
	}{{ // Test 0: A finished answer may be kept.
		Hold: false, Partial: false, WantCache: pinsMaxAge,
	}, { // Test 1: An answer with titles still pending is never stored.
		Hold: true, Partial: false, WantCache: "no-store",
	}, { // Test 2: An answer a failed source left short is never stored.
		Hold: false, Partial: true, WantCache: "no-store",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := testAtlas{calls: new(atomic.Int32), partial: test.Partial}
			if test.Hold {
				atlas.release = make(chan struct{})
				t.Cleanup(func() { close(atlas.release) })
			}
			server := newTestServer(t)
			server.locator = atlas
			server.pinsBudget = 2 * time.Second
			if test.Hold {
				server.pinsBudget = 50 * time.Millisecond
			}
			rec := httptest.NewRecorder()
			server.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/globe/pins?person=5", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get("Cache-Control"); got != test.WantCache {
				t.Errorf("Cache-Control = %q, want %q", got, test.WantCache)
			}
		})
	}
}

func TestResolveCreditPinsSharesLookups(t *testing.T) {
	t.Parallel()
	atlas := testAtlas{release: make(chan struct{}), calls: new(atomic.Int32)}
	t.Cleanup(func() { close(atlas.release) })
	server := newTestServer(t)
	server.locator = atlas
	server.pinsBudget = 50 * time.Millisecond
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			server.resolveCreditPins(t.Context(), testGlobeCredits())
		}()
	}
	wg.Wait()
	// The fake TMDB gives both test titles one IMDB id, so three globes at
	// once share a single lookup, where each used to start its own.
	if got := atlas.calls.Load(); got != 1 {
		t.Errorf("lookups for three globes at once = %d, want 1", got)
	}
}

// TestMoviePageSkipsCacheWhenPartial checks a movie page whose places a
// failed source left short is never stored, while a complete one keeps the
// default caching.
func TestMoviePageSkipsCacheWhenPartial(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Partial   bool
		WantCache string
	}{{ // Test 0: A complete page sets no store rule.
		Partial: false, WantCache: "",
	}, { // Test 1: A partial page is never stored.
		Partial: true, WantCache: "no-store",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			server.locator = testAtlas{calls: new(atomic.Int32), partial: test.Partial}
			rec := httptest.NewRecorder()
			server.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/movie?id=1", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get("Cache-Control"); got != test.WantCache {
				t.Errorf("Cache-Control = %q, want %q", got, test.WantCache)
			}
		})
	}
}
