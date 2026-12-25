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
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/throttle"
)

// Claim is one place a film is recorded as shot at, to be checked against
// the film's own article.
type Claim struct {
	// Article is the film's Wikipedia article title.
	Article string
	// Wiki is the language code of the Wikipedia that holds Article, such as
	// "ko". Empty means English. In another language its shot-in categories
	// count through each category's English equivalent, and its sentences
	// about the shoot count when they name the place.
	Wiki string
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
	// Named lists the English article titles of the places the article puts
	// the shoot at: linked places in sentences about the shoot and the places
	// its shot-in categories name. A caller can match them to places inside
	// or around the claim's place.
	Named []string
	// Mentioned lists names that can only confirm a place, never rule one
	// out: unlinked names in English sentences about the shoot, and the
	// English article titles of the links in another language's sentences
	// about the shoot.
	Mentioned []string
	// Contrast is what the English article states against the place, read
	// only when it does not back the place.
	Contrast Contrast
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
	// backingTitleBytes caps the escaped length of the titles one request
	// names. Titles in other scripts escape to several times their length,
	// and a long enough list makes a URL the API refuses as too long.
	backingTitleBytes = 1500
	// backingReadBatch is how many articles one content request reads. Long
	// articles push a larger batch past the API's response size limit.
	backingReadBatch = 10
	// backingRules versions how verdicts are reached. Saved verdicts from
	// another version are read again.
	backingRules = 8
	// backingRest is how many times as long as it worked the check rests
	// after each article. It shares one small processor with the site, and a
	// full read with no rests leaves visitors waiting until it ends.
	backingRest = 9
	// backingSaveEvery is how many content requests pass between saves, so a
	// restart partway through a full read loses little of it.
	backingSaveEvery = 25
)

// wikiCode matches a Wikipedia language code.
var wikiCode = regexp.MustCompile(`^[a-z][a-z0-9-]{1,15}$`)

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
	// endpointFor returns the action API URL of the Wikipedia with a language
	// code other than English, a field so tests can serve it.
	endpointFor func(wiki string) string
}

// backingEntry is the verdicts read from one revision of an article.
type backingEntry struct {
	// Rev is the revision the verdicts were read from.
	Rev int64 `json:"r"`
	// Rules is the backingRules version the verdicts were reached under.
	Rules int `json:"k,omitempty"`
	// Verdicts maps a claim key to whether the article backs it.
	Verdicts map[string]bool `json:"v"`
	// Named lists the places the article puts the shoot at.
	Named []string `json:"n,omitempty"`
	// Mentioned lists the names that can only confirm a place.
	Mentioned []string `json:"m,omitempty"`
	// Blind reports an article in a language whose sentences are not read,
	// whose verdicts confirm a place but never rule one out.
	Blind bool `json:"b,omitempty"`
	// Contrasts maps a claim key to what the article states against its
	// place, for the claims it states anything against.
	Contrasts map[string]Contrast `json:"c,omitempty"`
}

// verdict returns the verdict the entry gives the claim with key, which the
// article backs or does not.
func (e backingEntry) verdict(key string, backed bool) Verdict {
	return Verdict{Known: backed || !e.Blind, Backed: backed, Named: e.Named, Mentioned: e.Mentioned,
		Contrast: e.Contrasts[key]}
}

// NewBacking returns a Backing that reads through client and keeps its
// verdicts at path. It panics on a nil client, a developer error.
func NewBacking(client *HTTPClient, path string) *Backing {
	if client == nil {
		panic("wikipedia.NewBacking: client required")
	}
	return &Backing{
		client: client, path: path, cache: map[string]backingEntry{}, busyWait: backingBusyWait,
		endpointFor: func(wiki string) string { return "https://" + wiki + ".wikipedia.org/w/api.php" },
	}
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
// on, and the failures come back joined with the verdicts. A claim with no
// article, or with a language code that is not one, stays unknown.
func (b *Backing) Backed(ctx context.Context, claims []Claim) ([]Verdict, error) {
	verdicts := make([]Verdict, len(claims))
	byWiki := map[string]map[string][]int{}
	for i, c := range claims {
		article, wiki := strings.TrimSpace(c.Article), c.Wiki
		if wiki == "" {
			wiki = "en"
		}
		if article == "" || !wikiCode.MatchString(wiki) {
			continue
		}
		if byWiki[wiki] == nil {
			byWiki[wiki] = map[string][]int{}
		}
		byWiki[wiki][article] = append(byWiki[wiki][article], i)
	}
	wikis := make([]string, 0, len(byWiki))
	for w := range byWiki {
		wikis = append(wikis, w)
	}
	sort.Strings(wikis)

	var errs []error
	for _, wiki := range wikis {
		if err := ctx.Err(); err != nil {
			return verdicts, err
		}
		if err := b.backedIn(ctx, wiki, byWiki[wiki], claims, verdicts); err != nil {
			errs = append(errs, err)
		}
	}
	if err := b.save(); err != nil {
		errs = append(errs, err)
	}
	return verdicts, errors.Join(errs...)
}

// backedIn fills the verdicts of the claims whose articles are on one
// Wikipedia, byArticle mapping each article to its claims' indexes.
func (b *Backing) backedIn(ctx context.Context, wiki string, byArticle map[string][]int, claims []Claim,
	verdicts []Verdict) error {
	client := b.client
	if wiki != "en" {
		client = &HTTPClient{endpoint: b.endpointFor(wiki), httpClient: b.client.httpClient}
	}
	articles := make([]string, 0, len(byArticle))
	for a := range byArticle {
		articles = append(articles, a)
	}
	sort.Strings(articles)

	var errs []error
	revs := map[string]int64{}
	for _, batch := range titleBatches(articles, backingRevBatch) {
		if err := ctx.Err(); err != nil {
			return err
		}
		var got map[string]int64
		err := b.patiently(ctx, func() (err error) {
			got, err = client.revisions(ctx, batch)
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
		entry, cached := b.cache[cacheKey(wiki, a)]
		fresh := cached && entry.Rev == rev && entry.Rules == backingRules
		for _, i := range byArticle[a] {
			backed, seen := entry.Verdicts[claims[i].key()]
			if !fresh || !seen {
				fresh = false
				break
			}
			verdicts[i] = entry.verdict(claims[i].key(), backed)
		}
		if !fresh {
			stale = append(stale, a)
		}
	}
	b.mu.Unlock()

	var local map[string]string
	localized := true
	if wiki != "en" && len(stale) > 0 {
		local, localized = b.localTitles(ctx, wiki, stale, byArticle, claims)
	}
	var aliases map[string][]string
	aliased := true
	if wiki == "en" && len(stale) > 0 {
		aliases, aliased = b.placeAliases(ctx, stale, byArticle, claims)
	}
	for n, batch := range titleBatches(stale, backingReadBatch) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > 0 && n%backingSaveEvery == 0 {
			began := time.Now()
			if err := b.save(); err != nil {
				errs = append(errs, err)
			}
			rest(ctx, time.Since(began))
		}
		var pages map[string]readPage
		err := b.patiently(ctx, func() (err error) {
			pages, err = client.readPages(ctx, wiki, batch)
			return err
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for a, page := range pages {
			began := time.Now()
			entry := backingEntry{Rev: page.rev, Rules: backingRules, Verdicts: map[string]bool{},
				Named: page.named(), Mentioned: page.mentioned, Blind: page.blind}
			for _, i := range byArticle[a] {
				c := claims[i]
				other := aliases[c.Place]
				backed := placeBacked(page.text, page.links, page.shotIn, c, other) ||
					page.filmedHere(local[c.Place], c.Label)
				entry.Verdicts[c.key()] = backed
				if wiki == "en" && aliased && !backed {
					if contrast := contrastFor(page.text, claimNames(c, other)); contrast.says() {
						if entry.Contrasts == nil {
							entry.Contrasts = map[string]Contrast{}
						}
						entry.Contrasts[c.key()] = contrast
					}
				}
				verdicts[i] = entry.verdict(c.key(), backed)
			}
			if aliased && localized {
				b.mu.Lock()
				b.cache[cacheKey(wiki, a)] = entry
				b.mu.Unlock()
			}
			rest(ctx, time.Since(began))
		}
	}
	return errors.Join(errs...)
}

// rest waits backingRest times as long as the work just done took, or until
// ctx ends. Work slowed by a busy processor earns a longer rest.
func rest(ctx context.Context, worked time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(worked * backingRest):
	}
}

// titleBatches splits titles, in order, into batches of at most size titles
// whose escaped lengths, separators included, add up to at most
// backingTitleBytes. A title longer than that goes in a batch of its own.
func titleBatches(titles []string, size int) [][]string {
	var batches [][]string
	var batch []string
	bytes := 0
	for _, t := range titles {
		n := len(url.QueryEscape(t)) + len(url.QueryEscape("|"))
		if len(batch) > 0 && (len(batch) == size || bytes+n > backingTitleBytes) {
			batches = append(batches, batch)
			batch, bytes = nil, 0
		}
		batch = append(batch, t)
		bytes += n
	}
	if len(batch) > 0 {
		batches = append(batches, batch)
	}
	return batches
}

// localTitles returns, keyed by English article title, the title of each
// claimed place's own article on the Wikipedia with language code wiki, for
// the claims of the stale articles, and whether the lookup worked. A failed one
// leaves the places out, so only their English names are matched, and what is
// then found is not kept.
func (b *Backing) localTitles(ctx context.Context, wiki string, stale []string, byArticle map[string][]int,
	claims []Claim) (map[string]string, bool) {
	seen := map[string]bool{}
	var places []string
	for _, a := range stale {
		for _, i := range byArticle[a] {
			if p := claims[i].Place; p != "" && !seen[p] {
				seen[p] = true
				places = append(places, p)
			}
		}
	}
	sort.Strings(places)
	var local map[string]string
	err := b.patiently(ctx, func() (err error) {
		local, err = b.client.langTitles(ctx, places, wiki)
		return err
	})
	if err != nil {
		logutil.FromContext(ctx).Warn("local place titles incomplete: matching English names only",
			"wiki", wiki, "err", err)
	}
	return local, err == nil
}

// cacheKey names an article's saved verdicts: its title alone in English,
// and its language code and title elsewhere.
func cacheKey(wiki, article string) string {
	if wiki == "en" {
		return article
	}
	return wiki + ":" + article
}

// readPage is what one article says about where it was shot.
type readPage struct {
	// rev is the revision read.
	rev int64
	// text is the article's plain text outside the story sections, empty
	// when only its categories were read.
	text string
	// links are the links in text.
	links []sectionLink
	// shotIn holds the places its shot-in categories name.
	shotIn map[string]bool
	// mentioned lists the names that can only confirm a place.
	mentioned []string
	// filmLines holds, folded, the sentences about the shoot of an article
	// read in another language.
	filmLines []string
	// filmLinks holds the titles of the links in filmLines.
	filmLinks []string
	// unspaced reports a language written without spaces between words.
	unspaced bool
	// blind reports an article in a language whose sentences are not read.
	blind bool
}

// filmedHere reports whether a sentence about the shoot, in an article read
// in another language, names a place by its own article title there or by
// its name.
func (p readPage) filmedHere(names ...string) bool {
	for _, name := range names {
		bare, _, _ := strings.Cut(name, " (")
		if bare = fold.Name(bare); bare == "" {
			continue
		}
		if slices.ContainsFunc(p.filmLinks, func(l string) bool { return l == name }) {
			return true
		}
		for _, line := range p.filmLines {
			if p.unspaced && strings.Contains(line, bare) ||
				strings.Contains(" "+line+" ", " "+bare+" ") {
				return true
			}
		}
	}
	return false
}

// named returns the English titles of the places the page puts the shoot
// at, sorted.
func (p readPage) named() []string {
	seen := map[string]bool{}
	for place := range p.shotIn {
		seen[place] = true
	}
	for _, l := range p.links {
		if filmedAt(p.text, l.start) && !undoneAfter(p.text[l.end:]) || shootNear(p.text, l.start, l.end) {
			seen[l.title] = true
		}
	}
	named := make([]string, 0, len(seen))
	for place := range seen {
		named = append(named, place)
	}
	sort.Strings(named)
	return named
}

// readPages reads the articles of one batch, keyed by the title asked for.
// An English article is read whole. Another language's article is read for
// its shot-in categories only, through their English equivalents.
func (c *HTTPClient) readPages(ctx context.Context, wiki string, titles []string) (map[string]readPage, error) {
	if wiki != "en" {
		return c.foreignRead(ctx, wiki, titles)
	}
	texts, err := c.contents(ctx, titles)
	if err != nil {
		return nil, err
	}
	pages := make(map[string]readPage, len(texts))
	for a, page := range texts {
		began := time.Now()
		text, links := plainText(storyless(page.text))
		pages[a] = readPage{rev: page.rev, text: text, links: links, shotIn: shotInCategories(page.text),
			mentioned: mentions(text, links)}
		rest(ctx, time.Since(began))
	}
	return pages, nil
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
// lacks, as "Rio de Janeiro (city)" does for Rio de Janeiro. A leading "The"
// is dropped from the claim as shotInPlace drops it from the category. The
// place's aliases, the titles of the redirects to its article, count as its
// title in each of these.
func placeBacked(text string, links []sectionLink, shotIn map[string]bool, c Claim, aliases []string) bool {
	if shotIn[strings.TrimPrefix(c.Place, "The ")] || shotIn[strings.TrimPrefix(c.Label, "The ")] {
		return true
	}
	for _, alias := range aliases {
		if shotIn[strings.TrimPrefix(alias, "The ")] {
			return true
		}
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
			if l.title != c.Place && !slices.Contains(aliases, l.title) {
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
	if c.Place != "" && c.Place != c.Label && filmedNamed(text, c.Place) {
		return true
	}
	for _, alias := range aliases {
		if filmedNamedWhole(text, alias) {
			return true
		}
	}
	return false
}

// shotInCategories returns the places named by an article's shot-in
// categories, such as "Paris" for [[Category:Films shot in Paris|Sort key]].
// One inside a hidden comment is not the article's.
func shotInCategories(wikitext string) map[string]bool {
	places := map[string]bool{}
	for _, m := range categoryName.FindAllStringSubmatch(hiddenComment.ReplaceAllString(wikitext, ""), -1) {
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
	return askedTitles(titles, r.Query.Normalized, r.Query.Redirects)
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
