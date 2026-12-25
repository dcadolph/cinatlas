package wikipedia

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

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
			if got := placeBacked(text, links, shotIn, test.Claim, nil); got != test.Want {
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
	named := []string{"Salt Lake City"}
	want := []Verdict{
		{Known: true, Named: named, Contrast: Contrast{Instead: []string{"Salt Lake City"}}},
		{Known: true, Backed: true, Named: named}, {}, {},
	}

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
			if diff := cmp.Diff([]Verdict{{Known: true, Named: []string{"Los Angeles"}}}, got); diff != "" {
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

// TestNamed checks which places an article is taken to put the shoot at.
func TestNamed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Wikitext  string
		WantNamed []string
	}{{ // Test 0: Linked places in sentences about the shoot, and shot-in categories.
		Wikitext: "Set in [[Chicago]]. Filming took place at [[Grand Central Terminal]] " +
			"and the [[Plaza Hotel]].\n[[Category:Films shot in Colombia]]",
		WantNamed: []string{"Colombia", "Grand Central Terminal", "Plaza Hotel"},
	}, { // Test 1: A plot section names nothing.
		Wikitext:  "== Plot ==\nThey were filmed at [[Mount Rushmore]].",
		WantNamed: []string{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			text, links := plainText(storyless(test.Wikitext))
			page := readPage{text: text, links: links, shotIn: shotInCategories(test.Wikitext)}
			if diff := cmp.Diff(test.WantNamed, page.named()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// foreignServer returns a server for an article read in another language,
// answering each title asked about with the same revision, content, and
// categories, and counting requests in asks.
func foreignServer(t *testing.T, content string, asks *atomic.Int32) *httptest.Server {
	t.Helper()
	english := map[string]string{
		"Category:A": "Category:Films shot in Seoul", "Category:B": "Category:Korean films",
		"\uc81c\uc8fc\ub3c4": "Jeju Island",
	}
	local := map[string]string{"Busan": "\ubd80\uc0b0", "Seoul": "\uc11c\uc6b8"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asks.Add(1)
		q := r.URL.Query()
		titles := strings.Split(q.Get("titles"), "|")
		var pages []map[string]any
		for _, title := range titles {
			page := map[string]any{"title": title}
			switch {
			case q.Get("prop") == "langlinks":
				links := english
				if q.Get("lllang") == "ko" {
					links = local
				}
				if to, ok := links[title]; ok {
					page["langlinks"] = []map[string]string{{"title": to}}
				}
			case q.Get("prop") == "revisions":
				page["revisions"] = []map[string]any{{"revid": 7}}
			case q.Get("clcontinue") == "":
				page["revisions"] = []map[string]any{{"revid": 7, "slots": map[string]any{
					"main": map[string]string{"content": content}}}}
				if title != "Bare" {
					page["categories"] = []map[string]string{{"title": "Category:A"}}
				}
			case title == "Bare":
			default:
				page["categories"] = []map[string]string{{"title": "Category:B"}}
			}
			pages = append(pages, page)
		}
		out := map[string]any{"query": map[string]any{"pages": pages}}
		if strings.Contains(q.Get("prop"), "categories") && q.Get("clcontinue") == "" {
			out["continue"] = map[string]string{"clcontinue": "next", "continue": "||"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestBackedForeign checks an article in another language counts through
// the English equivalents of its shot-in categories, across a cut answer,
// and through its sentences about the shoot: a place's own local title in
// one confirms it, and a link in one is mentioned by its English title. A
// place named only outside such a sentence is not confirmed, and a claim
// with a bad language code stays unknown.
func TestBackedForeign(t *testing.T) {
	t.Parallel()
	var asks atomic.Int32
	content := "\ubd80\uc0b0 \ud574\uc6b4\ub300\uc5d0\uc11c \ucd2c\uc601\ub418\uc5c8\ub2e4. " +
		"[[\uc81c\uc8fc\ub3c4]]\uc5d0\uc11c\ub3c4 \ucd2c\uc601\ud588\ub2e4. " +
		"\uc904\uac70\ub9ac\ub294 \ub300\uad6c\uc5d0\uc11c \uc2dc\uc791\ud55c\ub2e4."
	srv := foreignServer(t, content, &asks)
	b := NewBacking(New(WithHTTPClient(srv.Client()), WithEndpoint(srv.URL)), "")
	b.endpointFor = func(wiki string) string {
		if wiki != "ko" {
			t.Errorf("asked for wiki %q, want ko", wiki)
		}
		return srv.URL
	}
	claims := []Claim{
		{Article: "Wang", Wiki: "ko", Place: "Seoul", Label: "Seoul"},
		{Article: "Wang", Wiki: "ko", Place: "Busan", Label: "Busan"},
		{Article: "Wang", Wiki: "ko", Place: "Daegu", Label: "Daegu"},
		{Article: "Wang", Wiki: "ko.evil/x", Place: "Seoul", Label: "Seoul"},
	}
	got, err := b.Backed(t.Context(), claims)
	if err != nil {
		t.Fatalf("Backed: %v", err)
	}
	named, mentioned := []string{"Seoul"}, []string{"Jeju Island"}
	want := []Verdict{
		{Known: true, Backed: true, Named: named, Mentioned: mentioned},
		{Known: true, Backed: true, Named: named, Mentioned: mentioned},
		{Known: true, Named: named, Mentioned: mentioned},
		{},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if n := asks.Load(); n != 5 {
		t.Errorf("made %d requests, want 5", n)
	}
	if _, ok := b.cache["ko:Wang"]; !ok {
		t.Errorf("verdicts not saved under ko:Wang")
	}
}

// TestBackedForeignBlind checks that an article in a language whose
// sentences are not read confirms a place its categories name and leaves
// every other place unknown, from a fresh read and from memory.
func TestBackedForeignBlind(t *testing.T) {
	t.Parallel()
	var asks atomic.Int32
	srv := foreignServer(t, "", &asks)
	b := NewBacking(New(WithHTTPClient(srv.Client()), WithEndpoint(srv.URL)), "")
	b.endpointFor = func(string) string { return srv.URL }
	claims := []Claim{
		{Article: "Nikos", Wiki: "el", Place: "Seoul", Label: "Seoul"},
		{Article: "Nikos", Wiki: "el", Place: "Athens", Label: "Athens"},
	}
	want := []Verdict{{Known: true, Backed: true, Named: []string{"Seoul"}}, {Named: []string{"Seoul"}}}
	for read := range 2 {
		got, err := b.Backed(t.Context(), claims)
		if err != nil {
			t.Fatalf("Backed: %v", err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("read %d mismatch (-want +got):\n%s", read, diff)
		}
	}
}

// TestMentions checks which unlinked names a sentence about the shoot puts
// it at.
func TestMentions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult []string
	}{{ // Test 0: Names near the shoot count, and months do not.
		In:         "Filming took place from 22 February to April 1958 near Zürich and Chur.",
		WantResult: []string{"Chur", "Zürich"},
	}, { // Test 1: An airport named for a city is one name.
		In:         "Most of the film was shot on location in London and at Marseille Airport.",
		WantResult: []string{"London", "Marseille Airport"},
	}, { // Test 2: A stand-in and the setting do not count.
		In:         "It was filmed in Toronto, standing in for Chicago. The story is set in Boston.",
		WantResult: []string{"Toronto"},
	}, { // Test 3: A sentence with no filming phrase names nothing.
		In:         "The family moves to Ohio.",
		WantResult: nil,
	}, { // Test 4: A short form's period does not end the sentence.
		In:         "Most of it was shot in London, including St. Luke's Mews, and Putney.",
		WantResult: []string{"London", "Luke's Mews", "Putney", "St"},
	}, { // Test 5: A denied shoot names nothing, and the okina stays in a name.
		In:         "The film was not shot in Kauaʻi. Some scenes were shot on Kauaʻi's north shore.",
		WantResult: []string{"Kauaʻi"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			text, links := plainText(test.In)
			if diff := cmp.Diff(test.WantResult, mentions(text, links), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMentionsLinks checks a link the strict reading takes is left to it,
// and one it passes over is mentioned by its title and its shown text.
func TestMentionsLinks(t *testing.T) {
	t.Parallel()
	text, links := plainText("Filming took place in [[Chur]] and Davos. " +
		"It was shot in Putney, a mile down the road, and [[Aéroport de Marseille Provence|Marseille Airport]].")
	want := []string{"Aéroport de Marseille Provence", "Davos", "Marseille Airport", "Putney"}
	if diff := cmp.Diff(want, mentions(text, links)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestTitleBatches checks batches are cut by count and by escaped length,
// and that a title too long for any batch goes alone.
func TestTitleBatches(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("映", backingTitleBytes/9+1)
	kana := strings.Repeat("あ", 20)
	tests := []struct {
		In          []string
		Size        int
		WantLengths []int
	}{{ // Test 0: Nothing to batch.
		Size: 50, WantLengths: nil,
	}, { // Test 1: Short titles cut by count.
		In: []string{"A", "B", "C", "D", "E"}, Size: 2, WantLengths: []int{2, 2, 1},
	}, { // Test 2: Titles in another script cut by length before count.
		In: slices.Repeat([]string{kana}, 20), Size: 50, WantLengths: []int{8, 8, 4},
	}, { // Test 3: A title past the cap goes alone.
		In: []string{"A", long, "B"}, Size: 50, WantLengths: []int{1, 1, 1},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []int
			var all []string
			for _, b := range titleBatches(test.In, test.Size) {
				got = append(got, len(b))
				all = append(all, b...)
			}
			if diff := cmp.Diff(test.WantLengths, got); diff != "" {
				t.Errorf("batch lengths mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.In, all, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("titles mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestBackedForeignBusy checks that another language's Wikipedia is asked in
// batches short enough for its URLs, and that a batch it turns away as too
// many requests is asked again rather than left unread.
func TestBackedForeignBusy(t *testing.T) {
	t.Parallel()
	var refused atomic.Bool
	var longest atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := int64(len(r.URL.RawQuery)); n > longest.Load() {
			longest.Store(n)
		}
		if refused.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		q := r.URL.Query()
		var pages []map[string]any
		for _, title := range strings.Split(q.Get("titles"), "|") {
			pages = append(pages, map[string]any{"title": title, "revisions": []map[string]int{{"revid": 1}}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": pages}})
	}))
	t.Cleanup(srv.Close)
	b := NewBacking(New(WithHTTPClient(srv.Client())), "")
	b.busyWait = time.Millisecond
	b.endpointFor = func(string) string { return srv.URL }
	var claims []Claim
	for i := range 40 {
		claims = append(claims, Claim{Article: fmt.Sprintf("%s %d", strings.Repeat("\u6620", 12), i),
			Wiki: "ja", Place: "Tokyo", Label: "Tokyo"})
	}
	got, err := b.Backed(t.Context(), claims)
	if err != nil {
		t.Fatalf("Backed: %v", err)
	}
	for i, v := range got {
		if !v.Known {
			t.Errorf("claim %d unread", i)
		}
	}
	if !refused.Load() {
		t.Errorf("the server never turned a request away")
	}
	if n := longest.Load(); n > 2*backingTitleBytes {
		t.Errorf("longest query is %d bytes, want at most %d", n, 2*backingTitleBytes)
	}
}

// TestSentenceStarts checks sentences begin after a period or a line, and not
// after a short form's period, however far into the text.
func TestSentenceStarts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult []int
	}{{ // Test 0: Empty text is one sentence.
		In: "", WantResult: []int{0},
	}, { // Test 1: A period and a line each end one.
		In: "One. Two\nThree", WantResult: []int{0, 5, 9},
	}, { // Test 2: A short form ends none, at the start or later.
		In: "St. Ives by the U.S. coast. Next", WantResult: []int{0, 28},
	}, { // Test 3: A word that only ends like a short form ends one.
		In: "The long wait at the coast. Then", WantResult: []int{0, 28},
	}, { // Test 4: Accented letters before the short form stay whole.
		In: "éééééééé St. Ives", WantResult: []int{0},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, sentenceStarts(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// BenchmarkMentions reads the names from an article as long as the longest.
func BenchmarkMentions(b *testing.B) {
	text := strings.Repeat("Filming took place near Zurich and St. Gallen. The cast met Anna Bell. ", 1000)
	for b.Loop() {
		mentions(text, nil)
	}
}

// TestPlaceBackedArticle checks a shot-in category confirms a place whose own
// title keeps the "The" the category's name drops.
func TestPlaceBackedArticle(t *testing.T) {
	t.Parallel()
	shotIn := shotInCategories("[[Category:Films shot in the Bahamas]]")
	tests := []struct {
		In         Claim
		WantResult bool
	}{{ // Test 0: The title and label keep it.
		In: Claim{Place: "The Bahamas", Label: "The Bahamas"}, WantResult: true,
	}, { // Test 1: Neither has it.
		In: Claim{Place: "Bahamas", Label: "Bahamas"}, WantResult: true,
	}, { // Test 2: Another place.
		In: Claim{Place: "The Hague", Label: "The Hague"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := placeBacked("", nil, shotIn, test.In, nil); got != test.WantResult {
				t.Errorf("placeBacked = %v, want %v", got, test.WantResult)
			}
		})
	}
}

// TestSentenceStart checks that reading back from a position finds the same
// sentence start as the last sentence end before it.
func TestSentenceStart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In string
	}{{ // Test 0: Nothing.
		In: "",
	}, { // Test 1: Every sentence mark, with and without a closing quote.
		In: "One. Two! Three? He said \"four.\" Then 'five.' (Six.) Seven.\tEight.\r\nNine",
	}, { // Test 2: Line breaks alone, doubled, and after a period.
		In: "One\nTwo\n\nThree.\nFour.\n\n Five",
	}, { // Test 3: Marks that end nothing.
		In: "At 3.5 miles, wait... what? \" ) ' .) x .\") y\u00a0z.\u00a0Zürich é. É",
	}, { // Test 4: Marks at the very start.
		In: ". \" ? ! \n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			for at := range len(test.In) + 1 {
				want := 0
				for _, m := range sentenceEnd.FindAllStringIndex(test.In[:at], -1) {
					want = m[1]
				}
				if got := sentenceStart(test.In, at); got != want {
					t.Errorf("at %d: got %d, want %d", at, got, want)
				}
			}
		})
	}
}

// roundTripperFunc adapts a function to http.RoundTripper.
type roundTripperFunc func(*http.Request) (*http.Response, error)

// RoundTrip calls the function.
func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestBackedSavesPartway checks that a long read saves its verdicts as it
// goes, so a restart partway through keeps them.
func TestBackedSavesPartway(t *testing.T) {
	t.Parallel()
	pages := map[string]backingPage{}
	var claims []Claim
	for i := range backingSaveEvery*backingReadBatch + 1 {
		title := fmt.Sprintf("Film %03d", i)
		pages[title] = backingPage{rev: 1, text: "It was filmed in [[Rome]]."}
		claims = append(claims, Claim{Article: title, Place: "Rome", Label: "Rome"})
	}
	client, reads := newBackingAPI(t, pages)
	path := filepath.Join(t.TempDir(), "backing.json.gz")
	saved := -1
	base := client.httpClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.httpClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Query().Get("rvprop"), "content") && reads.Load() == backingSaveEvery {
			partway := NewBacking(client, path)
			if err := partway.Load(); err != nil {
				t.Errorf("load failed: %v", err)
			}
			saved = len(partway.cache)
		}
		return base.RoundTrip(r)
	})}
	if _, err := NewBacking(client, path).Backed(t.Context(), claims); err != nil {
		t.Fatalf("backed failed: %v", err)
	}
	if want := backingSaveEvery * backingReadBatch; saved != want {
		t.Errorf("saved %d articles before the last read, want %d", saved, want)
	}
}

// refuseLang is a transport that fails every lookup of local titles.
type refuseLang struct {
	// base answers everything else.
	base http.RoundTripper
}

// RoundTrip fails a lookup of Korean titles.
func (r refuseLang) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Query().Get("lllang") == "ko" {
		return nil, errors.New("connection refused")
	}
	return r.base.RoundTrip(req)
}

// TestBackedForeignUnnamed checks a verdict reached without the places' local
// titles is not kept, so the article is read again.
func TestBackedForeignUnnamed(t *testing.T) {
	t.Parallel()
	var asks atomic.Int32
	srv := foreignServer(t, "\ubd80\uc0b0 \ud574\uc6b4\ub300\uc5d0\uc11c \ucd2c\uc601\ub418\uc5c8\ub2e4.", &asks)
	client := &http.Client{Transport: refuseLang{base: srv.Client().Transport}}
	b := NewBacking(New(WithHTTPClient(client), WithEndpoint(srv.URL)), "")
	b.endpointFor = func(string) string { return srv.URL }
	if _, err := b.Backed(t.Context(), []Claim{{Article: "Wang", Wiki: "ko", Place: "Busan", Label: "Busan"}}); err != nil {
		t.Fatalf("Backed: %v", err)
	}
	if entry, ok := b.cache["ko:Wang"]; ok {
		t.Errorf("kept %+v without the local titles, want nothing kept", entry)
	}
}

// TestForeignReadNoCategories checks an article with no categories keeps the
// links its sentences about the shoot carry.
func TestForeignReadNoCategories(t *testing.T) {
	t.Parallel()
	var asks atomic.Int32
	srv := foreignServer(t, "[[\uc81c\uc8fc\ub3c4]]\uc5d0\uc11c\ub3c4 \ucd2c\uc601\ud588\ub2e4.", &asks)
	c := New(WithHTTPClient(srv.Client()), WithEndpoint(srv.URL))
	pages, err := c.foreignRead(t.Context(), "ko", []string{"Bare"})
	if err != nil {
		t.Fatalf("foreignRead: %v", err)
	}
	if diff := cmp.Diff([]string{"Jeju Island"}, pages["Bare"].mentioned); diff != "" {
		t.Errorf("mentioned mismatch (-want +got):\n%s", diff)
	}
}
