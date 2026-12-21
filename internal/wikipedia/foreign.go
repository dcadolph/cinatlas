package wikipedia

import (
	"context"
	"maps"
	"net/url"
	"sort"
	"strings"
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
			} `json:"revisions"`
			// Categories holds the page's visible categories.
			Categories []struct {
				// Title is the category's title.
				Title string `json:"title"`
			} `json:"categories"`
			// LangLinks holds the page's English equivalent.
			LangLinks []struct {
				// Title is the English page's title.
				Title string `json:"title"`
			} `json:"langlinks"`
		} `json:"pages"`
	} `json:"query"`
}

// foreignShotIn reads articles on another language's Wikipedia for the
// places their shot-in categories name, keyed by the title asked for. A
// category counts through the English category it links to. Prose is not
// read.
func (c *HTTPClient) foreignShotIn(ctx context.Context, titles []string) (map[string]readPage, error) {
	revs := map[string]int64{}
	cats := map[string][]string{}
	q := url.Values{
		"action": {"query"}, "prop": {"revisions|categories"}, "rvprop": {"ids"},
		"clshow": {"!hidden"}, "cllimit": {"max"}, "titles": {strings.Join(titles, "|")},
		"redirects": {"1"}, "format": {"json"}, "formatversion": {"2"},
	}
	err := c.everyPart(ctx, q, func(out *foreignCategories) {
		back := askedTitles(titles, out.Query.Normalized, out.Query.Redirects)
		for _, p := range out.Query.Pages {
			from, ok := back[p.Title]
			if !ok || p.Missing {
				continue
			}
			if len(p.Revisions) > 0 {
				revs[from] = p.Revisions[0].RevID
			}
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
	all := make([]string, 0, len(unique))
	for cat := range unique {
		all = append(all, cat)
	}
	sort.Strings(all)
	english := map[string]string{}
	for start := 0; start < len(all); start += backingRevBatch {
		batch := all[start:min(len(all), start+backingRevBatch)]
		q := url.Values{
			"action": {"query"}, "prop": {"langlinks"}, "lllang": {"en"}, "lllimit": {"max"},
			"titles": {strings.Join(batch, "|")}, "format": {"json"}, "formatversion": {"2"},
		}
		err := c.everyPart(ctx, q, func(out *foreignCategories) {
			for _, p := range out.Query.Pages {
				if len(p.LangLinks) > 0 {
					english[p.Title] = p.LangLinks[0].Title
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}

	pages := make(map[string]readPage, len(revs))
	for title, rev := range revs {
		shotIn := map[string]bool{}
		for _, cat := range cats[title] {
			if place, ok := shotInPlace(english[cat]); ok {
				shotIn[place] = true
			}
		}
		pages[title] = readPage{rev: rev, shotIn: shotIn}
	}
	return pages, nil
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
