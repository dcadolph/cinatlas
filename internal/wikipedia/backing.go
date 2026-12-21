package wikipedia

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/throttle"
)

// Claim is one place a film is recorded as shot at, to be checked against
// the film's own article.
type Claim struct {
	// Article is the film's English Wikipedia article title.
	Article string
	// Place is the place's own article title, empty when it has none.
	Place string
	// Label is the place's name.
	Label string
}

// key names the claim's place within its article's verdicts.
func (c Claim) key() string {
	return c.Place + "\x1f" + c.Label
}

// Verdict is what a film's article says about one claim.
type Verdict struct {
	// Known reports whether the article was read. Backed means nothing
	// without it.
	Known bool
	// Backed reports whether the article names the place as where shooting
	// happened, outside the sections that retell the story.
	Backed bool
}

const (
	// backingBusyWait is the first wait after Wikipedia turns a read away
	// as too busy. Each further refusal of the same batch doubles it.
	backingBusyWait = time.Minute
	// backingBusyTries is how many times one batch is asked for before its
	// articles are left unread for the night.
	backingBusyTries = 6
	// backingRevBatch is how many articles one revision lookup asks about,
	// the most the API takes.
	backingRevBatch = 50
	// backingReadBatch is how many articles one content request reads. Long
	// articles push a larger batch past the API's response size limit.
	backingReadBatch = 10
	// backingRules versions how verdicts are reached. Saved verdicts from
	// another version are read again.
	backingRules = 1
)

// categoryName matches a category tag in wikitext and captures its name.
var categoryName = regexp.MustCompile(`\[\[\s*[Cc]ategory\s*:\s*([^\]|]+)`)

// Backing checks claims against films' articles and remembers each verdict
// with the revision it came from, so a later check reads again only the
// articles that changed.
type Backing struct {
	// client reads the articles.
	client *HTTPClient
	// path is the saved verdict file, empty to keep none.
	path string
	// mu guards cache.
	mu sync.Mutex
	// cache maps an article title to its verdicts.
	cache map[string]backingEntry
	// busyWait is the first wait after a too-busy refusal, a field so tests
	// can shorten it.
	busyWait time.Duration
}

// backingEntry is the verdicts read from one revision of an article.
type backingEntry struct {
	// Rev is the revision the verdicts were read from.
	Rev int64 `json:"r"`
	// Rules is the backingRules version the verdicts were reached under.
	Rules int `json:"k,omitempty"`
	// Verdicts maps a claim key to whether the article backs it.
	Verdicts map[string]bool `json:"v"`
}

// NewBacking returns a Backing that reads through client and keeps its
// verdicts at path. It panics on a nil client, a developer error.
func NewBacking(client *HTTPClient, path string) *Backing {
	if client == nil {
		panic("wikipedia.NewBacking: client required")
	}
	return &Backing{client: client, path: path, cache: map[string]backingEntry{}, busyWait: backingBusyWait}
}

// Load reads the saved verdicts, if any. A missing file is not an error.
func (b *Backing) Load() error {
	if b.path == "" {
		return nil
	}
	f, err := os.Open(b.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open backing: %w", err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("read backing: %w", err)
	}
	cache := map[string]backingEntry{}
	if err := json.NewDecoder(zr).Decode(&cache); err != nil {
		return fmt.Errorf("decode backing: %w", err)
	}
	b.mu.Lock()
	b.cache = cache
	b.mu.Unlock()
	return nil
}

// Backed returns a verdict for each claim, in order. Articles whose current
// revision was already read answer from memory. The rest are read in
// batches. A batch that fails leaves its claims unknown and the check goes
// on, and the failures come back joined with the verdicts.
func (b *Backing) Backed(ctx context.Context, claims []Claim) ([]Verdict, error) {
	verdicts := make([]Verdict, len(claims))
	byArticle := map[string][]int{}
	for i, c := range claims {
		if c.Article = strings.TrimSpace(c.Article); c.Article != "" {
			byArticle[c.Article] = append(byArticle[c.Article], i)
		}
	}
	articles := make([]string, 0, len(byArticle))
	for a := range byArticle {
		articles = append(articles, a)
	}
	sort.Strings(articles)

	var errs []error
	revs := map[string]int64{}
	for start := 0; start < len(articles); start += backingRevBatch {
		if err := ctx.Err(); err != nil {
			return verdicts, err
		}
		batch := articles[start:min(len(articles), start+backingRevBatch)]
		var got map[string]int64
		err := b.patiently(ctx, func() (err error) {
			got, err = b.client.revisions(ctx, batch)
			return err
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for a, r := range got {
			revs[a] = r
		}
	}

	var stale []string
	b.mu.Lock()
	for _, a := range articles {
		rev, ok := revs[a]
		if !ok {
			continue
		}
		entry, cached := b.cache[a]
		fresh := cached && entry.Rev == rev && entry.Rules == backingRules
		for _, i := range byArticle[a] {
			backed, seen := entry.Verdicts[claims[i].key()]
			if !fresh || !seen {
				fresh = false
				break
			}
			verdicts[i] = Verdict{Known: true, Backed: backed}
		}
		if !fresh {
			stale = append(stale, a)
		}
	}
	b.mu.Unlock()

	for start := 0; start < len(stale); start += backingReadBatch {
		if err := ctx.Err(); err != nil {
			return verdicts, err
		}
		batch := stale[start:min(len(stale), start+backingReadBatch)]
		var texts map[string]pageText
		err := b.patiently(ctx, func() (err error) {
			texts, err = b.client.contents(ctx, batch)
			return err
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		b.mu.Lock()
		for a, page := range texts {
			entry := backingEntry{Rev: page.rev, Rules: backingRules, Verdicts: map[string]bool{}}
			text, links := plainText(storyless(page.text))
			shotIn := shotInCategories(page.text)
			for _, i := range byArticle[a] {
				backed := placeBacked(text, links, shotIn, claims[i])
				entry.Verdicts[claims[i].key()] = backed
				verdicts[i] = Verdict{Known: true, Backed: backed}
			}
			b.cache[a] = entry
		}
		b.mu.Unlock()
	}
	if err := b.save(); err != nil {
		errs = append(errs, err)
	}
	return verdicts, errors.Join(errs...)
}

// patiently runs read, and while Wikipedia turns it away as too busy waits
// and runs it again, longer each time, up to backingBusyTries times. A bulk
// check runs in the background, so it waits out any pause Wikipedia asks for
// rather than leave articles unread.
func (b *Backing) patiently(ctx context.Context, read func() error) error {
	wait := b.busyWait
	for try := 1; ; try++ {
		err := read()
		if !errors.Is(err, throttle.ErrBusy) || try == backingBusyTries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
}

// placeBacked reports whether an article names the claim's place as where
// shooting happened: through a shot-in category naming the place exactly, a
// link to the place's own article in a sentence about the shoot, or its name
// or title in such a sentence. shotIn holds the places the article's shot-in
// categories name. A category may add a disambiguator the place's own title
// lacks, as "Rio de Janeiro (city)" does for Rio de Janeiro.
func placeBacked(text string, links []sectionLink, shotIn map[string]bool, c Claim) bool {
	if shotIn[c.Place] || shotIn[c.Label] {
		return true
	}
	if c.Place != "" && !strings.HasSuffix(c.Place, ")") {
		for place := range shotIn {
			if bare, _, ok := strings.Cut(place, " ("); ok && strings.HasSuffix(place, ")") && bare == c.Place {
				return true
			}
		}
	}
	if c.Place != "" {
		for _, l := range links {
			if l.title != c.Place {
				continue
			}
			if filmedAt(text, l.start) && !undoneAfter(text[l.end:]) || shootNear(text, l.start, l.end) {
				return true
			}
		}
	}
	if c.Label != "" && filmedNamed(text, c.Label) {
		return true
	}
	return c.Place != "" && c.Place != c.Label && filmedNamed(text, c.Place)
}

// shotInCategories returns the places named by an article's shot-in
// categories, such as "Paris" for [[Category:Films shot in Paris|Sort key]].
func shotInCategories(wikitext string) map[string]bool {
	places := map[string]bool{}
	for _, m := range categoryName.FindAllStringSubmatch(wikitext, -1) {
		name := strings.Join(strings.Fields(strings.ReplaceAll(m[1], "_", " ")), " ")
		if name == "" {
			continue
		}
		name = strings.ToUpper(name[:1]) + name[1:]
		if place, ok := shotInPlace("Category:" + name); ok {
			places[place] = true
		}
	}
	return places
}

// save writes the verdicts beside their final path and renames them into
// place, so a crash mid-write never leaves a broken file.
func (b *Backing) save() error {
	if b.path == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return fmt.Errorf("save backing: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.path), ".backing-*")
	if err != nil {
		return fmt.Errorf("save backing: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	zw := gzip.NewWriter(tmp)
	if err := json.NewEncoder(zw).Encode(b.cache); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save backing: %w", err)
	}
	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save backing: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save backing: %w", err)
	}
	if err := os.Rename(tmp.Name(), b.path); err != nil {
		return fmt.Errorf("save backing: %w", err)
	}
	return nil
}

// pageText is one article's wikitext and the revision it came from.
type pageText struct {
	// rev is the revision id.
	rev int64
	// text is the wikitext.
	text string
}

// revisionPages is the part of a query response that revision lookups read.
type revisionPages struct {
	Query struct {
		Normalized []redirect `json:"normalized"`
		Redirects  []redirect `json:"redirects"`
		Pages      []struct {
			Title     string `json:"title"`
			Missing   bool   `json:"missing"`
			Revisions []struct {
				RevID int64 `json:"revid"`
				Slots struct {
					Main struct {
						Content string `json:"content"`
					} `json:"main"`
				} `json:"slots"`
			} `json:"revisions"`
		} `json:"pages"`
	} `json:"query"`
}

// asked maps each page title the response holds back to the title that was
// asked for, through any normalizing and redirect.
func (r revisionPages) asked(titles []string) map[string]string {
	back := make(map[string]string, len(titles))
	for _, t := range titles {
		back[t] = t
	}
	for _, step := range [][]redirect{r.Query.Normalized, r.Query.Redirects} {
		for _, s := range step {
			if from, ok := back[s.From]; ok {
				back[s.To] = from
			}
		}
	}
	return back
}

// revisions returns the current revision id of each article that exists,
// keyed by the title asked for.
func (c *HTTPClient) revisions(ctx context.Context, titles []string) (map[string]int64, error) {
	var out revisionPages
	q := url.Values{
		"action": {"query"}, "prop": {"revisions"}, "rvprop": {"ids"},
		"titles": {strings.Join(titles, "|")}, "redirects": {"1"},
		"format": {"json"}, "formatversion": {"2"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return nil, err
	}
	back := out.asked(titles)
	revs := make(map[string]int64, len(titles))
	for _, p := range out.Query.Pages {
		if from, ok := back[p.Title]; ok && !p.Missing && len(p.Revisions) > 0 {
			revs[from] = p.Revisions[0].RevID
		}
	}
	return revs, nil
}

// contents returns the current wikitext of each article that came back
// whole, keyed by the title asked for. An article the response cut for size
// is left out.
func (c *HTTPClient) contents(ctx context.Context, titles []string) (map[string]pageText, error) {
	var out revisionPages
	q := url.Values{
		"action": {"query"}, "prop": {"revisions"}, "rvprop": {"ids|content"}, "rvslots": {"main"},
		"titles": {strings.Join(titles, "|")}, "redirects": {"1"},
		"format": {"json"}, "formatversion": {"2"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return nil, err
	}
	back := out.asked(titles)
	texts := make(map[string]pageText, len(titles))
	for _, p := range out.Query.Pages {
		from, ok := back[p.Title]
		if !ok || p.Missing || len(p.Revisions) == 0 || p.Revisions[0].Slots.Main.Content == "" {
			continue
		}
		rev := p.Revisions[0]
		texts[from] = pageText{rev: rev.RevID, text: rev.Slots.Main.Content}
	}
	return texts, nil
}
