package wikipedia

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/throttle"
)

// TestPlaceBacked checks that a place counts only when the article puts the
// shoot there, by link or by name, and never when the article only sets the
// story there.
func TestPlaceBacked(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Wikitext string
		Claim    Claim
		Want     bool
	}{{ // Test 0: The story is set in the city and shot elsewhere.
		Wikitext: "The film is set in [[Albuquerque, New Mexico|Albuquerque]]. " +
			"It was filmed at East High School in [[Salt Lake City]].",
		Claim: Claim{Place: "Albuquerque, New Mexico", Label: "Albuquerque"},
		Want:  false,
	}, { // Test 1: The other place, linked, is backed.
		Wikitext: "The film is set in [[Albuquerque, New Mexico|Albuquerque]]. " +
			"It was filmed at East High School in [[Salt Lake City]].",
		Claim: Claim{Place: "Salt Lake City", Label: "Salt Lake City"},
		Want:  true,
	}, { // Test 2: A link shown under another name is backed by its target.
		Wikitext: "Principal photography took place in [[New York City|New York]] in 1975.",
		Claim:    Claim{Place: "New York City", Label: "New York City"},
		Want:     true,
	}, { // Test 3: An unlinked name is backed by its label.
		Wikitext: "Filming began in Seattle in March.",
		Claim:    Claim{Label: "Seattle"},
		Want:     true,
	}, { // Test 4: A plot section saying it was shot there does not count.
		Wikitext: "== Plot ==\nA man is shot in [[Seattle]].\n== Release ==\nIt opened in May.",
		Claim:    Claim{Place: "Seattle", Label: "Seattle"},
		Want:     false,
	}, { // Test 5: A place the article never names is not backed.
		Wikitext: "Filming took place on a soundstage in [[Hollywood]].",
		Claim:    Claim{Place: "Seattle", Label: "Seattle"},
		Want:     false,
	}, { // Test 6: A shot-in category naming the place backs it in a silent article.
		Wikitext: "Ryder takes a subway car.\n[[Category:Films shot in New York City|Taking]]",
		Claim:    Claim{Place: "New York City", Label: "New York City"},
		Want:     true,
	}, { // Test 7: A shot-in category naming another place does not.
		Wikitext: "Ryder takes a subway car.\n[[Category:Films shot in Los Angeles]]",
		Claim:    Claim{Place: "New York City", Label: "New York City"},
		Want:     false,
	}, { // Test 8: A set-in category does not back a filming place.
		Wikitext: "A man moves to Seattle.\n[[Category:Films set in Seattle]]",
		Claim:    Claim{Place: "Seattle", Label: "Seattle"},
		Want:     false,
	}, { // Test 9: Lowercase, underscores, and a leading "the" still match.
		Wikitext: "[[category: films_shot_in_the_Philippines]]",
		Claim:    Claim{Place: "Philippines", Label: "Philippines"},
		Want:     true,
	}, { // Test 10: A category naming a place inside the claim's place does not back it.
		Wikitext: "[[Category:Films shot in Brooklyn]]",
		Claim:    Claim{Place: "New York City", Label: "New York City"},
		Want:     false,
	}, { // Test 11: A category's disambiguator the place's title lacks still matches.
		Wikitext: "[[Category:Films shot in Rio de Janeiro (city)]]",
		Claim:    Claim{Place: "Rio de Janeiro", Label: "Rio de Janeiro"},
		Want:     true,
	}, { // Test 12: A disambiguated place needs its own disambiguator.
		Wikitext: "[[Category:Films shot in Georgia (country)]]",
		Claim:    Claim{Place: "Georgia (U.S. state)", Label: "Georgia"},
		Want:     false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			text, links := plainText(storyless(test.Wikitext))
			shotIn := shotInCategories(test.Wikitext)
			if got := placeBacked(text, links, shotIn, test.Claim); got != test.Want {
				t.Errorf("got %v, want %v", got, test.Want)
			}
		})
	}
}

// backingPage is one article the fake API serves.
type backingPage struct {
	// rev is its revision id.
	rev int64
	// text is its wikitext.
	text string
}

// newBackingAPI returns a client over a fake query API serving pages, and a
// count of the content reads it answered.
func newBackingAPI(t *testing.T, pages map[string]backingPage) (*HTTPClient, *atomic.Int32) {
	t.Helper()
	reads := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		content := strings.Contains(q.Get("rvprop"), "content")
		if content {
			reads.Add(1)
		}
		type rev struct {
			RevID int64 `json:"revid"`
			Slots struct {
				Main struct {
					Content string `json:"content,omitempty"`
				} `json:"main"`
			} `json:"slots"`
		}
		type page struct {
			Title     string `json:"title"`
			Missing   bool   `json:"missing,omitempty"`
			Revisions []rev  `json:"revisions,omitempty"`
		}
		var out struct {
			Query struct {
				Pages []page `json:"pages"`
			} `json:"query"`
		}
		for _, title := range strings.Split(q.Get("titles"), "|") {
			p, ok := pages[title]
			if !ok {
				out.Query.Pages = append(out.Query.Pages, page{Title: title, Missing: true})
				continue
			}
			r := rev{RevID: p.rev}
			if content {
				r.Slots.Main.Content = p.text
			}
			out.Query.Pages = append(out.Query.Pages, page{Title: title, Revisions: []rev{r}})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client())), reads
}

// TestBacked checks verdicts come back in order, that an article read once
// answers from memory until its revision changes, that a missing article
// stays unknown, and that saved verdicts load back.
func TestBacked(t *testing.T) {
	t.Parallel()
	pages := map[string]backingPage{
		"High School Musical": {rev: 1, text: "Set in [[Albuquerque]]. Filmed in [[Salt Lake City]]."},
	}
	client, reads := newBackingAPI(t, pages)
	path := filepath.Join(t.TempDir(), "backing.json.gz")
	b := NewBacking(client, path)
	claims := []Claim{
		{Article: "High School Musical", Place: "Albuquerque", Label: "Albuquerque"},
		{Article: "High School Musical", Place: "Salt Lake City", Label: "Salt Lake City"},
		{Article: "Nothing Here", Place: "Rome", Label: "Rome"},
		{Place: "Rome", Label: "Rome"},
	}
	want := []Verdict{{Known: true}, {Known: true, Backed: true}, {}, {}}

	got, err := b.Backed(t.Context(), claims)
	if err != nil {
		t.Fatalf("Backed: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("first check mismatch (-want +got):\n%s", diff)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("first check read %d batches, want 1", n)
	}

	got, err = b.Backed(t.Context(), claims)
	if err != nil {
		t.Fatalf("Backed again: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("second check mismatch (-want +got):\n%s", diff)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("second check read %d batches in all, want 1 from memory", n)
	}

	loaded := NewBacking(client, path)
	if err := loaded.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if diff := cmp.Diff(b.cache, loaded.cache); diff != "" {
		t.Errorf("loaded verdicts mismatch (-want +got):\n%s", diff)
	}
}

// TestBackedRereadsChanged checks a saved verdict is read again when the
// article has a new revision or the verdict came from older rules, and that
// the new verdict replaces the old.
func TestBackedRereadsChanged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Saved backingEntry
	}{{ // Test 0: The article has a new revision.
		Saved: backingEntry{Rev: 1, Rules: backingRules, Verdicts: map[string]bool{"Seattle\x1fSeattle": true}},
	}, { // Test 1: The same revision was judged under older rules.
		Saved: backingEntry{Rev: 2, Verdicts: map[string]bool{"Seattle\x1fSeattle": true}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			b := NewBacking(New(), "")
			b.cache["Heat"] = test.Saved
			client, reads := newBackingAPI(t, map[string]backingPage{
				"Heat": {rev: 2, text: "Filming took place in [[Los Angeles]]."},
			})
			b.client = client
			got, err := b.Backed(t.Context(), []Claim{{Article: "Heat", Place: "Seattle", Label: "Seattle"}})
			if err != nil {
				t.Fatalf("Backed: %v", err)
			}
			if diff := cmp.Diff([]Verdict{{Known: true}}, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if n := reads.Load(); n != 1 {
				t.Errorf("read %d batches, want 1", n)
			}
		})
	}
}

// TestPatiently checks a read turned away as too busy is asked again until it
// goes through, and that one busy on every try gives up with the refusal.
func TestPatiently(t *testing.T) {
	t.Parallel()
	b := NewBacking(New(), "")
	b.busyWait = time.Millisecond
	calls := 0
	err := b.patiently(t.Context(), func() error {
		calls++
		if calls < 3 {
			return fmt.Errorf("read: %w", throttle.ErrBusy)
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Errorf("err = %v after %d calls, want success on the third", err, calls)
	}
	calls = 0
	err = b.patiently(t.Context(), func() error {
		calls++
		return throttle.ErrBusy
	})
	if !errors.Is(err, throttle.ErrBusy) || calls != backingBusyTries {
		t.Errorf("err = %v after %d calls, want busy after %d", err, calls, backingBusyTries)
	}
}
