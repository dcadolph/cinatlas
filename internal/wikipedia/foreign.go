package wikipedia

import (
	"context"
	"maps"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// foreignCategories is the part of a query response that a category read on
// another language's Wikipedia reads.
type foreignCategories struct {
	// Continue holds the parameters that fetch the rest of a cut answer.
	Continue map[string]string `json:"continue"`
	// Query holds the pages.
	Query struct {
		// Normalized maps titles as asked to their written form.
		Normalized []redirect `json:"normalized"`
		// Redirects maps redirect titles to their targets.
		Redirects []redirect `json:"redirects"`
		// Pages holds each page's revision, categories, and English links.
		Pages []struct {
			// Title is the page title.
			Title string `json:"title"`
			// Missing reports a page that does not exist.
			Missing bool `json:"missing"`
			// Revisions holds the current revision.
			Revisions []struct {
				// RevID is the revision id.
				RevID int64 `json:"revid"`
				// Slots holds the revision's content, when asked for.
				Slots struct {
					// Main is the article's own slot.
					Main struct {
						// Content is the wikitext.
						Content string `json:"content"`
					} `json:"main"`
				} `json:"slots"`
			} `json:"revisions"`
			// Categories holds the page's visible categories.
			Categories []struct {
				// Title is the category's title.
				Title string `json:"title"`
			} `json:"categories"`
			// Redirects holds the redirects to the page, when asked for.
			Redirects []struct {
				// Title is the redirect's title.
				Title string `json:"title"`
				// Fragment is the section the redirect leads to, empty for
				// the whole page.
				Fragment string `json:"fragment"`
			} `json:"redirects"`
			// LangLinks holds the page's equivalent in the language asked for.
			LangLinks []struct {
				// Title is the equivalent page's title.
				Title string `json:"title"`
			} `json:"langlinks"`
		} `json:"pages"`
	} `json:"query"`
}

// foreignFilming holds, for each language read, the words that mark a
// sentence about the shoot. An article in a language missing here is read
// for its categories only, and keeps every place it does not confirm.
var foreignFilming = map[string]*regexp.Regexp{
	"fr": regexp.MustCompile(`(?i)\btourn(é|ée|és|ées|age)|\bfilmé`),
	"de": regexp.MustCompile(`(?i)\b(gedreht|dreharbeiten|drehort|gefilmt)`),
	"es": regexp.MustCompile(`(?i)\b(rodad[oa]s?|rodaje|filmad[oa]s?|grabad[oa]s?|filmaci)`),
	"it": regexp.MustCompile(`(?i)\b(girat[oaie]|riprese)`),
	"pt": regexp.MustCompile(`(?i)\b(filmad[oa]s?|gravad[oa]s?|filmage(m|ns)|rodad[oa]s?)`),
	"ca": regexp.MustCompile(`(?i)\b(rodat\w*|filmat\w*|rodatge)`),
	"nl": regexp.MustCompile(`(?i)\b(opgenomen|gefilmd|opnamen|opnames)`),
	"sv": regexp.MustCompile(`(?i)\b(inspelad|inspelning|filmad)`),
	"da": regexp.MustCompile(`(?i)\b(optaget|optagelse|indspillet|filmet)`),
	"no": regexp.MustCompile(`(?i)\b(spilt inn|innspilling|filmet)`),
	"fi": regexp.MustCompile(`(?i)\b(kuvattiin|kuvaukset|kuvauks)`),
	"pl": regexp.MustCompile(`(?i)(kręcon|zdjęcia)`),
	"cs": regexp.MustCompile(`(?i)(natáčen|natočen)`),
	"hu": regexp.MustCompile(`(?i)\bforgat`),
	"ro": regexp.MustCompile(`(?i)\b(filmat|filmăr)`),
	"tr": regexp.MustCompile(`(?i)(çekil|çekim)`),
	"ja": regexp.MustCompile(`撮影|ロケ`),
	"ko": regexp.MustCompile(`촬영`),
	"zh": regexp.MustCompile(`拍攝|拍摄|取景`),
	"hi": regexp.MustCompile(`फ़िल्मा|फिल्मा|शूटिंग|फ़िल्मांकन|फिल्मांकन`),
}

// unspaced holds the languages written without spaces between words, where
// a name is matched anywhere in a sentence rather than as whole words.
var unspaced = map[string]bool{"ja": true, "zh": true, "ko": true, "th": true}

// foreignSentenceEnd matches the end of a sentence or line in any script.
var foreignSentenceEnd = regexp.MustCompile(`[.!?。！？]["'»”」)]?\s*|\n`)

// foreignRead reads articles on another language's Wikipedia, keyed by the
// title asked for: the places their shot-in categories name, through each
// category's English equivalent, and their sentences about the shoot, with
// the English equivalents of the links in them.
func (c *HTTPClient) foreignRead(ctx context.Context, wiki string, titles []string) (map[string]readPage, error) {
	pages := map[string]readPage{}
	cats := map[string][]string{}
	q := url.Values{
		"action": {"query"}, "prop": {"revisions|categories"}, "rvprop": {"ids|content"},
		"rvslots": {"main"}, "clshow": {"!hidden"}, "cllimit": {"max"},
		"titles": {strings.Join(titles, "|")}, "redirects": {"1"}, "format": {"json"}, "formatversion": {"2"},
	}
	matcher := foreignFilming[wiki]
	err := c.everyPart(ctx, q, func(out *foreignCategories) {
		back := askedTitles(titles, out.Query.Normalized, out.Query.Redirects)
		for _, p := range out.Query.Pages {
			from, ok := back[p.Title]
			if !ok || p.Missing {
				continue
			}
			page := pages[from]
			if len(p.Revisions) > 0 && page.rev == 0 {
				page.rev = p.Revisions[0].RevID
				page.blind = matcher == nil
				if matcher != nil {
					began := time.Now()
					page.filmLines, page.filmLinks = filmingLines(p.Revisions[0].Slots.Main.Content, matcher)
					rest(ctx, time.Since(began))
				}
			}
			pages[from] = page
			for _, cat := range p.Categories {
				cats[from] = append(cats[from], cat.Title)
			}
		}
	})
	if err != nil {
		return nil, err
	}

	unique := map[string]bool{}
	for _, list := range cats {
		for _, cat := range list {
			unique[cat] = true
		}
	}
	for _, page := range pages {
		for _, link := range page.filmLinks {
			unique[link] = true
		}
	}
	all := make([]string, 0, len(unique))
	for t := range unique {
		all = append(all, t)
	}
	sort.Strings(all)
	english, err := c.langTitles(ctx, all, "en")
	if err != nil {
		return nil, err
	}

	for title, page := range pages {
		page.shotIn = map[string]bool{}
		for _, cat := range cats[title] {
			if place, ok := shotInPlace(english[cat]); ok {
				page.shotIn[place] = true
			}
		}
		seen := map[string]bool{}
		for _, link := range page.filmLinks {
			if en := english[link]; en != "" && !seen[en] {
				seen[en] = true
				page.mentioned = append(page.mentioned, en)
			}
		}
		sort.Strings(page.mentioned)
		page.unspaced = unspaced[wiki]
		pages[title] = page
	}
	return pages, nil
}

// langTitles returns the title of each page's equivalent on the Wikipedia
// with language code lang, keyed by the title asked for. Pages with none are
// left out.
func (c *HTTPClient) langTitles(ctx context.Context, titles []string, lang string) (map[string]string, error) {
	out := map[string]string{}
	for _, batch := range titleBatches(titles, backingRevBatch) {
		q := url.Values{
			"action": {"query"}, "prop": {"langlinks"}, "lllang": {lang}, "lllimit": {"max"},
			"titles": {strings.Join(batch, "|")}, "redirects": {"1"}, "format": {"json"}, "formatversion": {"2"},
		}
		err := c.everyPart(ctx, q, func(resp *foreignCategories) {
			back := askedTitles(batch, resp.Query.Normalized, resp.Query.Redirects)
			for _, p := range resp.Query.Pages {
				if from, ok := back[p.Title]; ok && len(p.LangLinks) > 0 {
					out[from] = p.LangLinks[0].Title
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// filmingLines returns the sentences of an article that matcher marks as
// about the shoot, folded, and the titles of the links in them.
func filmingLines(wikitext string, matcher *regexp.Regexp) ([]string, []string) {
	text, links := plainText(wikitext)
	var lines, titles []string
	seen := map[string]bool{}
	start := 0
	ends := foreignSentenceEnd.FindAllStringIndex(text, -1)
	ends = append(ends, []int{len(text), len(text)})
	for _, end := range ends {
		line := text[start:end[0]]
		if matcher.MatchString(line) {
			lines = append(lines, fold.Name(line))
			for _, l := range links {
				if l.start >= start && l.start < end[0] && !seen[l.title] {
					seen[l.title] = true
					titles = append(titles, l.title)
				}
			}
		}
		start = end[1]
	}
	return lines, titles
}

// everyPart runs a query and each continuation the API asks for, handing
// every part to take.
func (c *HTTPClient) everyPart(ctx context.Context, q url.Values, take func(*foreignCategories)) error {
	q = maps.Clone(q)
	for {
		var out foreignCategories
		if err := c.get(ctx, q, &out); err != nil {
			return err
		}
		take(&out)
		if len(out.Continue) == 0 {
			return nil
		}
		for k, v := range out.Continue {
			q.Set(k, v)
		}
	}
}

// askedTitles maps each page title an answer holds back to the title that
// was asked for, through any normalizing and redirect steps.
func askedTitles(titles []string, steps ...[]redirect) map[string]string {
	back := make(map[string]string, len(titles))
	for _, t := range titles {
		back[t] = t
	}
	for _, step := range steps {
		for _, s := range step {
			if from, ok := back[s.From]; ok {
				back[s.To] = from
			}
		}
	}
	return back
}
