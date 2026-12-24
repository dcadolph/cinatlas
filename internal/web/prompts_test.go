package web

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/throttle"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testCountriesFunc adapts a function to CountryFinder.
type testCountriesFunc func(ctx context.Context, imdbIDs, items []string) ([]string, error)

// FilmingCountries calls the underlying function.
func (f testCountriesFunc) FilmingCountries(ctx context.Context, imdbIDs, items []string) ([]string, error) {
	return f(ctx, imdbIDs, items)
}

// testPromptPools returns pools of n numbered subjects per slot.
func testPromptPools(n int) promptPools {
	var p promptPools
	for i := range n {
		e := promptEntry{Name: "s" + strconv.Itoa(i)}
		p.Place = append(p.Place, e)
		p.StoodIn = append(p.StoodIn, e)
		p.PlayedBy = append(p.PlayedBy, e)
		p.Person = append(p.Person, e)
		p.Title = append(p.Title, e)
	}
	return p
}

// testPassAll returns a check result that passes every subject in pools.
func testPassAll(pools promptPools) [promptSlots]map[string]bool {
	var passed [promptSlots]map[string]bool
	for slot, entries := range pools.bySlot() {
		passed[slot] = make(map[string]bool)
		for _, e := range entries {
			passed[slot][e.Name] = true
		}
	}
	return passed
}

// newTestBoard returns a board over pools that logs nothing.
func newTestBoard(t *testing.T, pools promptPools) *promptBoard {
	t.Helper()
	b, err := newPromptBoard(homePromptSlots, pools.bySlot(), logutil.New("error"))
	if err != nil {
		t.Fatalf("newPromptBoard: %v", err)
	}
	return b
}

// subjects returns the subject of each prompt.
func subjects(prompts []homePrompt) []string {
	out := make([]string, 0, len(prompts))
	for _, p := range prompts {
		out = append(out, p.Subject)
	}
	return out
}

// TestParsePromptPools checks the embedded pools parse and that unknown keys
// and nameless entries are refused.
func TestParsePromptPools(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Raw     string
		WantErr bool
	}{{ // Test 0: The embedded pools parse.
		Raw: string(promptsTOML),
	}, { // Test 1: An entry with a query parses.
		Raw: `played_by = [{ name = "New York", q = "New York City" }]`,
	}, { // Test 2: A misspelled slot is refused.
		Raw: `titles = [{ name = "Fargo" }]`, WantErr: true,
	}, { // Test 3: A misspelled entry key is refused.
		Raw: `title = [{ nme = "Fargo" }]`, WantErr: true,
	}, { // Test 4: Broken TOML is refused.
		Raw: `title = [`, WantErr: true,
	}, { // Test 5: An include with a place, items, and a reason parses.
		Raw: `includes = [{ place = "Tunis", items = ["Q179570"], reason = "Filed nearby." }]`,
	}, { // Test 6: An include naming something other than an item is refused.
		Raw: `includes = [{ place = "Tunis", items = ["Kairouan"], reason = "Filed nearby." }]`, WantErr: true,
	}, { // Test 7: An include with no items is refused.
		Raw: `includes = [{ place = "Tunis", items = [], reason = "Filed nearby." }]`, WantErr: true,
	}, { // Test 8: An explicit exclude with a title and a reason parses.
		Raw: `explicit_exclude = [{ title = "tt0114436", reason = "Rated NC-17." }]`,
	}, { // A stand-in read by hand.
		Raw: `proven_standins = [{ title = "tt0319343", place = "Q24639", story = "Q60", reason = "x",
			article = "https://en.wikipedia.org/wiki/Elf_(film)" }]`,
	}, { // A stand-in with no story place.
		Raw: `proven_standins = [{ title = "tt0319343", place = "Q24639", reason = "x",
			article = "https://en.wikipedia.org/wiki/Elf_(film)" }]`, WantErr: true,
	}, { // A stand-in with no article.
		Raw: `proven_standins = [{ title = "tt0319343", place = "Q24639", story = "Q60", reason = "x" }]`, WantErr: true,
	}, { // A stand-in at a place the title was not shot at.
		Raw: `wrong_pairs = [{ title = "tt0319343", place = "Q24639", reason = "x" }]
proven_standins = [{ title = "tt0319343", place = "Q24639", story = "Q60", reason = "x",
			article = "https://en.wikipedia.org/wiki/Elf_(film)" }]`, WantErr: true,
	}, { // Test 9: An explicit exclude naming a title by name is refused.
		Raw: `explicit_exclude = [{ title = "Showgirls", reason = "Rated NC-17." }]`, WantErr: true,
	}, { // Test 10: An explicit exclude with no reason is refused.
		Raw: `explicit_exclude = [{ title = "tt0114436" }]`, WantErr: true,
	}, { // Test 11: A Russian city is refused.
		Raw: `played_by = [{ name = "Moscow" }]`, WantErr: true,
	}, { // Test 12: A Russian city behind another name is refused.
		Raw: `place = [{ name = "The north", q = "Saint Petersburg, Russia" }]`, WantErr: true,
	}, { // Test 13: A title that stands in for a Russian city is refused.
		Raw: `title = [{ name = "Jack Ryan: Shadow Recruit" }]`, WantErr: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, err := parsePromptPools([]byte(test.Raw))
			if (err != nil) != test.WantErr {
				t.Errorf("err = %v, want error %v", err, test.WantErr)
			}
		})
	}
}

// TestEmbeddedPoolsKeepFixed checks every slot's original subject stays in
// its pool.
func TestEmbeddedPoolsKeepFixed(t *testing.T) {
	t.Parallel()
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		t.Fatalf("parsePromptPools: %v", err)
	}
	for slot, entries := range pools.bySlot() {
		fixed := homePromptSlots[slot].Fixed
		found := false
		for _, e := range entries {
			found = found || e == fixed
		}
		if !found {
			t.Errorf("slot %s pool lacks its original subject %+v", homePromptSlots[slot].Key, fixed)
		}
	}
}

// TestFixedPrompts checks the original prompts keep their wording and links.
func TestFixedPrompts(t *testing.T) {
	t.Parallel()
	want := []homePrompt{
		{Before: "What was shot in ", Subject: "Wadi Rum", After: "?", URL: "/place?q=Wadi+Rum"},
		{Before: "What has ", Subject: "Vancouver", After: " pretended to be?", URL: "/doubles?q=Vancouver"},
		{Before: "Which cities have played ", Subject: "New York", After: "?",
			URL: "/doubles?q=New+York+City&reverse=1"},
		{Before: "Where ", Subject: "Bryan Cranston", After: "'s titles were filmed",
			URL: "/globe?q=Bryan+Cranston"},
		{Before: "Where was ", Subject: "Saving Private Ryan", After: " really filmed?",
			URL: "/movie?q=Saving+Private+Ryan"},
	}
	if diff := cmp.Diff(want, fixedPrompts(homePromptSlots)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestPromptBoardToday checks the board before and after a check, through
// the Chicago midnight, and when nothing passes.
func TestPromptBoardToday(t *testing.T) {
	t.Parallel()
	fixed := subjects(fixedPrompts(homePromptSlots))
	pools := testPromptPools(20)

	// Test 0: Before any check, every slot shows its original prompt.
	b := newTestBoard(t, pools)
	noon := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	if diff := cmp.Diff(fixed, subjects(b.today(noon))); diff != "" {
		t.Errorf("test 0: mismatch (-want +got):\n%s", diff)
	}

	// Test 1: After a check, the day's pick is drawn from the pools and holds
	// all day.
	b.setPassed(testPassAll(pools))
	first := subjects(b.today(noon))
	for slot, name := range first {
		if name == fixed[slot] {
			t.Errorf("test 1: slot %d shows its original %q, want a pool subject", slot, name)
		}
	}
	lateNight := time.Date(2026, 12, 19, 5, 59, 0, 0, time.UTC)
	if diff := cmp.Diff(first, subjects(b.today(lateNight))); diff != "" {
		t.Errorf("test 1: pick changed before Chicago midnight (-want +got):\n%s", diff)
	}

	// Test 2: Chicago midnight brings a new pick with no subject repeated.
	next := subjects(b.today(time.Date(2026, 12, 19, 6, 0, 0, 0, time.UTC)))
	for slot := range next {
		if next[slot] == first[slot] {
			t.Errorf("test 2: slot %d repeated %q the next day", slot, next[slot])
		}
	}

	// Test 3: A slot with nothing that passes shows its original prompt.
	empty := newTestBoard(t, pools)
	passed := testPassAll(pools)
	passed[4] = map[string]bool{}
	empty.setPassed(passed)
	if got := empty.today(noon)[4].Subject; got != "Saving Private Ryan" {
		t.Errorf("test 3: title slot shows %q, want Saving Private Ryan", got)
	}
}

// TestPromptBoardNoRepeat checks no slot repeats a subject within the gap
// over two months of days, and that a pool too small for the gap falls back
// to the original prompt instead of repeating.
func TestPromptBoardNoRepeat(t *testing.T) {
	t.Parallel()
	tests := []struct {
		PoolSize     int
		WantFallback bool
	}{{ // Test 0: A pool larger than the gap never repeats.
		PoolSize: 20,
	}, { // Test 1: A pool smaller than the gap shows the original once it runs out.
		PoolSize: 5, WantFallback: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			pools := testPromptPools(test.PoolSize)
			b := newTestBoard(t, pools)
			b.setPassed(testPassAll(pools))
			start := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
			var shown [][]string
			fellBack := false
			for d := range 60 {
				got := subjects(b.today(start.AddDate(0, 0, d)))
				for slot, name := range got {
					if name == homePromptSlots[slot].Fixed.Name {
						fellBack = true
						continue
					}
					for back := 1; back < promptGapDays && back <= d; back++ {
						if shown[d-back][slot] == name {
							t.Fatalf("day %d slot %d repeats %q from %d days before", d, slot, name, back)
						}
					}
				}
				shown = append(shown, got)
			}
			if fellBack != test.WantFallback {
				t.Errorf("fell back = %v, want %v", fellBack, test.WantFallback)
			}
		})
	}
}

// TestPromptBoardFile checks a day's pick survives a restart through the
// history file, and that a board with no file yet starts empty.
func TestPromptBoardFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "prompts.history")
	pools := testPromptPools(20)
	noon := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)

	b := newTestBoard(t, pools)
	if err := b.useFile(path); err != nil {
		t.Fatalf("useFile on a missing file: %v", err)
	}
	b.setPassed(testPassAll(pools))
	want := subjects(b.today(noon))

	restarted := newTestBoard(t, pools)
	if err := restarted.useFile(path); err != nil {
		t.Fatalf("useFile: %v", err)
	}
	if diff := cmp.Diff(want, subjects(restarted.today(noon))); diff != "" {
		t.Errorf("pick lost across restart (-want +got):\n%s", diff)
	}
}

// TestNextPromptCheck checks the nightly check lands at the next 11 p.m. in
// Chicago.
func TestNextPromptCheck(t *testing.T) {
	t.Parallel()
	zone, err := time.LoadLocation(promptZone)
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	tests := []struct {
		Now        time.Time
		WantResult time.Time
	}{{ // Test 0: Before 11 p.m. the check runs the same night.
		Now:        time.Date(2026, 12, 18, 9, 0, 0, 0, zone),
		WantResult: time.Date(2026, 12, 18, 23, 0, 0, 0, zone),
	}, { // Test 1: At 11 p.m. the check waits for the next night.
		Now:        time.Date(2026, 12, 18, 23, 0, 0, 0, zone),
		WantResult: time.Date(2026, 12, 19, 23, 0, 0, 0, zone),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := nextPromptCheck(test.Now, zone); !got.Equal(test.WantResult) {
				t.Errorf("got %v, want %v", got, test.WantResult)
			}
		})
	}
}

// TestEncodePromptPools checks built pools encode to TOML that parses back
// to the same pools, quotes and backslashes included.
func TestEncodePromptPools(t *testing.T) {
	t.Parallel()
	want := promptPools{
		Place:      []promptEntry{{Name: "Almería"}},
		PlayedBy:   []promptEntry{{Name: "New York", Query: "New York City"}},
		Title:      []promptEntry{{Name: `The "Odd" \ Couple`}},
		WrongPairs: []wrongPair{{Title: "tt0972534", Place: "Q5083", Reason: `Set in "Seattle" only.`}},
		ConfirmedPairs: []confirmedPair{{Title: "tt0363328", Place: "Q10336724", Reason: `Taped at "Nickelodeon on Sunset".`,
			Article: "https://en.wikipedia.org/wiki/Drake_%26_Josh"}},
		Includes: []placeInclude{{Place: "Tunis", Items: []string{"Q179570", "Q504661"}, Reason: "Filed nearby."}},
		ProvenStandIns: []provenStandIn{{Title: "tt0319343", Place: "Q24639", Story: "Q60",
			Reason: `Vancouver played "New York".`, Article: "https://en.wikipedia.org/wiki/Elf_(film)", StoryName: "Coast City (fictional)"}},
		ExplicitExclude: []explicitExclude{{Title: "tt0114436", Reason: `Rated "NC-17".`}},
	}
	got, err := parsePromptPools(encodePromptPools(want))
	if err != nil {
		t.Fatalf("parsePromptPools: %v", err)
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestWithFixed checks a slot's original subject is added once, at the front.
func TestWithFixed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []promptEntry
		WantResult []promptEntry
	}{{ // Test 0: A missing original is added at the front.
		In:         []promptEntry{{Name: "Heat"}},
		WantResult: []promptEntry{{Name: "Saving Private Ryan"}, {Name: "Heat"}},
	}, { // Test 1: A present original is not added again.
		In:         []promptEntry{{Name: "Heat"}, {Name: "Saving Private Ryan"}},
		WantResult: []promptEntry{{Name: "Heat"}, {Name: "Saving Private Ryan"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, withFixed(test.In, 4)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCheckPrompt checks each slot's measure against the fake sources.
func TestCheckPrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult promptVerdict
		Countries  CountryFinder
		Query      string
		Slot       int
		WantErr    bool
	}{{ // Test 0: A place with 30 films passes.
		Slot: 0, Query: "Los Angeles", WantResult: promptVerdict{Pass: true, Score: 30, Detail: "30 films"},
	}, { // Test 1: A place with no films sits out.
		Slot: 0, Query: "nowhere", WantResult: promptVerdict{Detail: "0 films"},
	}, { // Test 2: A city with one proven pair sits out.
		Slot: 1, Query: "Toronto", WantResult: promptVerdict{Score: 1, Detail: "1 proven pairs"},
	}, { // Test 3: A city nothing is proven to have played sits out.
		Slot: 2, Query: "New York City", WantResult: promptVerdict{Detail: "0 proven pairs"},
	}, { // Test 4: A title with three places and a stand-in passes.
		Slot: 4, Query: "Heat", WantResult: promptVerdict{Pass: true, Score: 3, Detail: "3 places, 1 stand-ins"},
	}, { // Test 5: A title nobody finds sits out.
		Slot: 4, Query: "zzz", WantResult: promptVerdict{Detail: "no title found"},
	}, { // Test 6: A title not yet released sits out, though its page would pass.
		Slot: 4, Query: "Soon", WantResult: promptVerdict{Detail: "not released"},
	}, { // Test 7: A person check with no country source fails.
		Slot: 3, Query: "Michael Mann", WantErr: true,
	}, { // Test 8: A person whose pins span too few countries sits out.
		Slot: 3, Query: "Michael Mann",
		Countries: testCountriesFunc(func(_ context.Context, imdbIDs, _ []string) ([]string, error) {
			if len(imdbIDs) == 0 {
				return nil, fmt.Errorf("no titles asked")
			}
			return []string{"Q30"}, nil
		}),
		WantResult: promptVerdict{Score: 2, Detail: "2 titles in 1 countries"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.UseCountries(test.Countries)
			got, err := s.checkPrompt(t.Context(), homePromptSlots[test.Slot].Key, promptEntry{Name: test.Query})
			if (err != nil) != test.WantErr {
				t.Fatalf("err = %v, want error %v", err, test.WantErr)
			}
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// busyAtlas turns place lookups away as too busy a set number of times
// before answering like fakeAtlas.
type busyAtlas struct {
	fakeAtlas
	// busy is how many lookups are still to be turned away.
	busy *atomic.Int32
}

// At fails with throttle.ErrBusy while busy lasts.
func (a busyAtlas) At(ctx context.Context, place string, query locate.AtQuery) (*locate.AtResult, error) {
	if a.busy.Add(-1) >= 0 {
		return nil, fmt.Errorf("wikidata: request failed: %w", throttle.ErrBusy)
	}
	return a.fakeAtlas.At(ctx, place, query)
}

// TestCheckPromptPatiently checks a busy source is asked again, and that a
// source busy past every try fails the check.
func TestCheckPromptPatiently(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Busy     int32
		WantPass bool
		WantErr  error
	}{{ // Test 0: A source busy twice answers on the third ask.
		Busy: 2, WantPass: true,
	}, { // Test 1: A source busy on every try fails the check.
		Busy: promptBusyTries, WantErr: throttle.ErrBusy,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			client, err := tmdb.New("testkey", tmdb.WithBaseURL("http://127.0.0.1:1"))
			if err != nil {
				t.Fatalf("tmdb.New: %v", err)
			}
			busy := &atomic.Int32{}
			busy.Store(test.Busy)
			s, err := New(client, busyAtlas{busy: busy}, nil, logutil.New("error"))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			got, err := s.checkPromptPatiently(t.Context(), "place", promptEntry{Name: "Rome"}, 0)
			if !errors.Is(err, test.WantErr) {
				t.Fatalf("err = %v, want %v", err, test.WantErr)
			}
			if got.Pass != test.WantPass {
				t.Errorf("pass = %v, want %v", got.Pass, test.WantPass)
			}
		})
	}
}

// TestWrongPairs checks the embedded wrong pairs reach the atlas, and that a
// pair missing an id or a reason fails to parse.
func TestWrongPairs(t *testing.T) {
	t.Parallel()
	got := WrongPairs()
	want := wikidata.WrongPair{IMDBID: "tt0475293", Place: "Q34804"}
	if !slices.Contains(got, want) {
		t.Errorf("embedded wrong pairs %v lack %v", got, want)
	}
	bad := []string{
		`wrong_pairs = [{ title = "0475293", place = "Q34804", reason = "x" }]`,
		`wrong_pairs = [{ title = "tt0475293", place = "Albuquerque", reason = "x" }]`,
		`wrong_pairs = [{ title = "tt0475293", place = "Q34804" }]`,
	}
	for i, raw := range bad {
		if _, err := parsePromptPools([]byte(raw)); err == nil {
			t.Errorf("bad pair %d parsed", i)
		}
	}
}

// TestConfirmedPairs checks the embedded confirmed pairs reach the atlas,
// and that a pair missing an id, a reason, or a Wikipedia article, or one
// the wrong pairs also name, fails to parse.
func TestConfirmedPairs(t *testing.T) {
	t.Parallel()
	got := ConfirmedPairs()
	want := wikidata.ConfirmedPair{IMDBID: "tt0053125", Place: "Q18438"}
	if !slices.Contains(got, want) {
		t.Errorf("embedded confirmed pairs %v lack %v", got, want)
	}
	const article = `article = "https://fr.wikipedia.org/wiki/Taxi_2"`
	bad := []string{
		`confirmed_pairs = [{ title = "0183869", place = "Q23482", reason = "x", ` + article + ` }]`,
		`confirmed_pairs = [{ title = "tt0183869", place = "Marseille", reason = "x", ` + article + ` }]`,
		`confirmed_pairs = [{ title = "tt0183869", place = "Q23482", ` + article + ` }]`,
		`confirmed_pairs = [{ title = "tt0183869", place = "Q23482", reason = "x" }]`,
		`confirmed_pairs = [{ title = "tt0183869", place = "Q23482", reason = "x", article = "https://example.com/Taxi_2" }]`,
		"wrong_pairs = [{ title = \"tt0183869\", place = \"Q23482\", reason = \"x\" }]\n" +
			`confirmed_pairs = [{ title = "tt0183869", place = "Q23482", reason = "x", ` + article + ` }]`,
	}
	for i, raw := range bad {
		if _, err := parsePromptPools([]byte(raw)); err == nil {
			t.Errorf("bad pair %d parsed", i)
		}
	}
	good := `confirmed_pairs = [{ title = "tt0183869", place = "Q23482", reason = "x", ` + article + ` }]`
	if _, err := parsePromptPools([]byte(good)); err != nil {
		t.Errorf("good pair failed: %v", err)
	}
}

// TestPlaceIncludes checks the embedded includes reach the atlas by place
// name.
func TestPlaceIncludes(t *testing.T) {
	t.Parallel()
	got := PlaceIncludes()
	if !slices.Contains(got["Matamata"], "Q18924400") {
		t.Errorf("embedded includes %v lack Hobbiton for Matamata", got)
	}
}

// TestKeepHandLists checks a prompt build carries every hand-kept list over
// from the current file and keeps the pools it built.
func TestKeepHandLists(t *testing.T) {
	t.Parallel()
	built := promptPools{Title: []promptEntry{{Name: "Heat"}}, WrongPairs: []wrongPair{{Title: "tt1"}}}
	current := promptPools{
		Title:          []promptEntry{{Name: "Fargo"}},
		WrongPairs:     []wrongPair{{Title: "tt0972534", Place: "Q5083", Reason: "x"}},
		ConfirmedPairs: []confirmedPair{{Title: "tt0053125", Place: "Q18438", Reason: "x", Article: "a"}},
		Includes:       []placeInclude{{Place: "Tunis", Items: []string{"Q179570"}, Reason: "x"}},
		ProvenStandIns: []provenStandIn{{Title: "tt0319343", Place: "Q24639", Story: "Q60", Reason: "x", Article: "a",
			Leads: true, StoryName: "Coast City (fictional)"}},
		ExplicitExclude: []explicitExclude{{Title: "tt0114436", Reason: "x"}},
	}
	want := promptPools{
		Title:           built.Title,
		WrongPairs:      current.WrongPairs,
		ConfirmedPairs:  current.ConfirmedPairs,
		Includes:        current.Includes,
		ProvenStandIns:  current.ProvenStandIns,
		ExplicitExclude: current.ExplicitExclude,
	}
	if diff := cmp.Diff(want, keepHandLists(built, current)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestProvenSlots checks a stand-ins slot asks only about places with enough
// proven pairs, and asks the place question while too few have them.
func TestProvenSlots(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cities    int
		Pairs     int
		WantKey   string
		WantPool  int
		WantFixed string
	}{{ // Test 0: Enough cities with enough pairs.
		Cities: floorStandInPool, Pairs: floorStandIns, WantKey: "stood_in", WantPool: floorStandInPool,
		WantFixed: "City 0",
	}, { // Test 1: One city short.
		Cities: floorStandInPool - 1, Pairs: floorStandIns, WantKey: "place", WantPool: 1, WantFixed: "Iceland",
	}, { // Test 2: Every city one pair short.
		Cities: floorStandInPool, Pairs: floorStandIns - 1, WantKey: "place", WantPool: 1, WantFixed: "Iceland",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			data := standins.Data{Places: []standins.Place{{Item: "Q1", Name: "Story", Lat: 1}}}
			pools := promptPools{Place: []promptEntry{{Name: "Wadi Rum"}}}
			for c := range test.Cities {
				city := standins.Place{Item: fmt.Sprintf("Q%d", c+10), Name: fmt.Sprintf("City %d", c), Lat: 2}
				data.Places = append(data.Places, city)
				pools.StoodIn = append(pools.StoodIn, promptEntry{Name: city.Name})
				for p := range test.Pairs {
					data.Entries = append(data.Entries, standins.Entry{IMDBID: fmt.Sprintf("tt%d%d", c, p),
						TMDBID: 1, Title: "T", Shot: city.Item, Story: "Q1"})
				}
			}
			slots, subjects := provenSlots(pools.bySlot(), testStands(t, data))
			if slots[1].Key != test.WantKey || len(subjects[1]) != test.WantPool || slots[1].Fixed.Name != test.WantFixed {
				t.Errorf("slot asks %s over %d subjects, fixed %q, want %s over %d, fixed %q", slots[1].Key,
					len(subjects[1]), slots[1].Fixed.Name, test.WantKey, test.WantPool, test.WantFixed)
			}
		})
	}
}

// TestPromptBoardSharedQuestion checks slots asking the same question never
// show one subject twice within the gap, on one day or across days.
func TestPromptBoardSharedQuestion(t *testing.T) {
	t.Parallel()
	pools := testPromptPools(60)
	slots, subjects := provenSlots(pools.bySlot(), testStands(t, standins.Data{}))
	b, err := newPromptBoard(slots, subjects, logutil.New("error"))
	if err != nil {
		t.Fatalf("newPromptBoard: %v", err)
	}
	b.setPassed(testPassAll(pools))
	start := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	last := map[string]int{}
	for d := range 60 {
		for _, p := range b.today(start.AddDate(0, 0, d))[:3] {
			if was, ok := last[p.Subject]; ok && d-was < promptGapDays {
				t.Fatalf("day %d repeats %q from day %d", d, p.Subject, was)
			}
			last[p.Subject] = d
		}
	}
}
