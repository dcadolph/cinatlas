package sin

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// TestScore checks the anchor and booster arithmetic, above all the guarantee
// that violence-only R films and theme-adjacent dramas score zero, and the
// design's acceptance scores for films on the opening shelf.
func TestScore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantScore int
		WantPeak  int
		In        []string
	}{{ // Test 0: A war film's tags carry nothing, whatever it is rated.
		In: []string{"world war ii", "normandy", "omaha beach", "self sacrifice"}, WantScore: 0, WantPeak: 0,
	}, { // Test 1: An erotic thriller stacks anchors and a booster.
		In: []string{"eroticism", "female nudity", "sex scene", "seduction"}, WantScore: 8, WantPeak: 3,
	}, { // Test 2: Booster-only tags never qualify, so a divorce drama stays out.
		In: []string{"adultery", "infidelity", "divorce"}, WantScore: 0, WantPeak: 0,
	}, { // Test 3: One anchor unlocks the boosters.
		In: []string{"nudity", "affair"}, WantScore: 3, WantPeak: 2,
	}, { // Test 4: No tags, no heat.
		In: nil, WantScore: 0, WantPeak: 0,
	}, { // Test 5: Boosters add one point in total, however many there are.
		In:        []string{"nudity", "affair", "adultery", "seduction", "infidelity"},
		WantScore: 3, WantPeak: 2,
	}, { // Test 6: Nymphomaniac's explicit tags put it on top.
		In: []string{"softcore", "unsimulated sex"}, WantScore: 10, WantPeak: 5,
	}, { // Test 7: Basic Instinct.
		In: []string{"eroticism", "striptease", "erotic thriller"}, WantScore: 9, WantPeak: 4,
	}, { // Test 8: Knock Knock's five affair tags add one point, not five.
		In: []string{
			"adultery", "infidelity", "eroticism", "seduction", "extramarital affair", "erotic thriller",
		},
		WantScore: 8, WantPeak: 4,
	}, { // Test 9: American Pie's comedy and voyeurism tags barely register.
		In: []string{"sex comedy", "voyeurism"}, WantScore: 2, WantPeak: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := Score(test.In); got != test.WantScore {
				t.Errorf("Score(%v) = %d, want %d", test.In, got, test.WantScore)
			}
			if peak := heat(test.In).peak; peak != test.WantPeak {
				t.Errorf("heat(%v) peak = %d, want %d", test.In, peak, test.WantPeak)
			}
		})
	}
}

// TestAnchorTerms checks the anchor list is sorted, non-empty, and free of
// booster leakage.
func TestAnchorTerms(t *testing.T) {
	t.Parallel()
	terms := AnchorTerms()
	if len(terms) == 0 {
		t.Fatal("no anchor terms")
	}
	for i := 1; i < len(terms); i++ {
		if terms[i-1] >= terms[i] {
			t.Errorf("terms not sorted: %q before %q", terms[i-1], terms[i])
		}
	}
	for _, term := range terms {
		if _, ok := boosters[term]; ok {
			t.Errorf("term %q is both anchor and booster", term)
		}
	}
}

// TestChipBySlug checks lookup hits and misses.
func TestChipBySlug(t *testing.T) {
	t.Parallel()
	chip, ok := ChipBySlug("erotic-thriller")
	if !ok || chip.Label != "Erotic Thriller" {
		t.Errorf("ChipBySlug(erotic-thriller) = %+v, %v", chip, ok)
	}
	if _, ok := ChipBySlug("wholesome"); ok {
		t.Error("ChipBySlug(wholesome) unexpectedly found a chip")
	}
}

// TestChipQuery checks a chip converts into a runnable query with its era and
// certification filters intact.
func TestChipQuery(t *testing.T) {
	t.Parallel()
	chip, ok := ChipBySlug("sleaze")
	if !ok {
		t.Fatal("sleaze chip missing")
	}
	got := chip.Query()
	if diff := cmp.Diff([]string{"sexploitation", "softcore"}, got.Terms); diff != "" {
		t.Errorf("terms mismatch (-want +got):\n%s", diff)
	}
	if got.Discover.ReleaseDateLTE != "1989-12-31" {
		t.Errorf("release ceiling = %q, want 1989-12-31", got.Discover.ReleaseDateLTE)
	}
	if got.MinScore != DefaultMinScore {
		t.Errorf("min score = %d, want %d", got.MinScore, DefaultMinScore)
	}

	club, ok := ChipBySlug("nc-17")
	if !ok {
		t.Fatal("nc-17 chip missing")
	}
	if q := club.Query(); q.Discover.CertificationGTE != "NC-17" {
		t.Errorf("certification floor = %q, want NC-17", q.Discover.CertificationGTE)
	}
}

// TestChipComedy checks comedies appear only on the Sex Comedy shelf: it pins
// the Comedy genre and every other chip excludes it.
func TestChipComedy(t *testing.T) {
	t.Parallel()
	for _, chip := range Chips() {
		q := chip.Query()
		if chip.Slug == "sex-comedy" {
			if diff := cmp.Diff([]int{genreComedy}, q.Discover.WithGenres); diff != "" {
				t.Errorf("sex comedy genres mismatch (-want +got):\n%s", diff)
			}
			if len(q.Discover.WithoutGenres) != 0 {
				t.Errorf("sex comedy excludes %v", q.Discover.WithoutGenres)
			}
			continue
		}
		if diff := cmp.Diff([]int{genreComedy}, q.Discover.WithoutGenres); diff != "" {
			t.Errorf("chip %s exclusions mismatch (-want +got):\n%s", chip.Slug, diff)
		}
		if len(q.Discover.WithGenres) != 0 {
			t.Errorf("chip %s pins genres %v", chip.Slug, q.Discover.WithGenres)
		}
	}
}

// TestChipsFillRows checks the shelf count divides by both grid widths, four
// columns on wide screens and two on a phone, so no row is ever short.
func TestChipsFillRows(t *testing.T) {
	t.Parallel()
	if n := len(Chips()); n%4 != 0 || n%2 != 0 {
		t.Errorf("%d chips leave a short row in a 4 or 2 column grid", n)
	}
	if last := Chips()[len(Chips())-1]; last.Slug != "sex-comedy" {
		t.Errorf("last chip = %q, want sex-comedy", last.Slug)
	}
}

// TestLinks checks the outbound pack: a deterministic parents guide when the
// IMDB id is known, scoped searches always, and explicit flags on the nudity
// databases.
func TestLinks(t *testing.T) {
	t.Parallel()
	got := Links("Basic Instinct", 1992, "tt0103772")
	if len(got) != 4 {
		t.Fatalf("got %d links, want 4: %+v", len(got), got)
	}
	if got[0].Label != "IMDb guide" ||
		got[0].URL != "https://www.imdb.com/title/tt0103772/parentalguide/" {
		t.Errorf("guide link = %+v", got[0])
	}
	if !got[1].Explicit || !strings.Contains(got[1].URL, "mrskin.com") ||
		!strings.Contains(got[1].URL, "Basic+Instinct+1992") {
		t.Errorf("mr skin link = %+v", got[1])
	}
	if !got[2].Explicit || !strings.Contains(got[2].URL, "mrman.com") {
		t.Errorf("mr man link = %+v", got[2])
	}
	if got[3].Explicit || !strings.Contains(got[3].URL, "movie-censorship.com") {
		t.Errorf("cut versions link = %+v", got[3])
	}

	// Without an IMDB id the guide drops and the searches remain.
	if noID := Links("Obscure Film", 0, ""); len(noID) != 3 {
		t.Errorf("got %d links without id, want 3: %+v", len(noID), noID)
	}
}

// TestPersonQuery checks the person lens pins the cast filter, keeps the
// default bar, and carries the full anchor vocabulary.
func TestPersonQuery(t *testing.T) {
	t.Parallel()
	got := PersonQuery(55)
	if diff := cmp.Diff([]int{55}, got.Discover.WithCast); diff != "" {
		t.Errorf("cast mismatch (-want +got):\n%s", diff)
	}
	if got.MinScore != DefaultMinScore {
		t.Errorf("min score = %d, want %d", got.MinScore, DefaultMinScore)
	}
	if diff := cmp.Diff(AnchorTerms(), got.Terms); diff != "" {
		t.Errorf("terms mismatch (-want +got):\n%s", diff)
	}
	if got.Discover.VoteCountGTE != 0 {
		t.Errorf("vote floor = %d, want none", got.Discover.VoteCountGTE)
	}
}

// TestRoomQuery checks the opening shelf carries the full anchor vocabulary,
// the default bar, and a vote floor, with no cast or year pinned.
func TestRoomQuery(t *testing.T) {
	t.Parallel()
	got := RoomQuery()
	if diff := cmp.Diff(AnchorTerms(), got.Terms); diff != "" {
		t.Errorf("terms mismatch (-want +got):\n%s", diff)
	}
	if got.MinScore != roomMinScore || !got.Strong {
		t.Errorf("min score = %d strong = %v, want %d and strong", got.MinScore, got.Strong, roomMinScore)
	}
	want := tmdb.DiscoverQuery{
		WithoutGenres: []int{genreComedy}, VoteCountGTE: roomMinVotes, SortBy: sortVoted,
	}
	if diff := cmp.Diff(want, got.Discover, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("discover mismatch (-want +got):\n%s", diff)
	}
}

// TestPersonLinks checks the per-celebrity pack is explicit-flagged scoped
// searches.
func TestPersonLinks(t *testing.T) {
	t.Parallel()
	got := PersonLinks("Test Star")
	if len(got) != 2 {
		t.Fatalf("got %d links, want 2: %+v", len(got), got)
	}
	for i, site := range []string{"mrskin.com", "mrman.com"} {
		if !got[i].Explicit || !strings.Contains(got[i].URL, site) ||
			!strings.Contains(got[i].URL, "Test+Star") {
			t.Errorf("link %d = %+v, want explicit %s search", i, got[i], site)
		}
	}
}
