package wikipedia

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// aliasMin is the fewest letters a redirect's name, without its
// disambiguator, must have to count as another name of its place. Shorter
// ones are mostly abbreviations many places share.
const aliasMin = 4

// aliases returns, keyed by the title asked for, the titles of the redirects
// to each article: other names of the place it is about. A redirect to a
// section names a part of the place and is left out, and so is one whose
// name is shorter than aliasMin.
func (c *HTTPClient) aliases(ctx context.Context, titles []string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, batch := range titleBatches(titles, backingRevBatch) {
		q := url.Values{
			"action": {"query"}, "prop": {"redirects"}, "rdnamespace": {"0"}, "rdprop": {"title|fragment"},
			"rdlimit": {"max"}, "titles": {strings.Join(batch, "|")}, "redirects": {"1"},
			"format": {"json"}, "formatversion": {"2"},
		}
		err := c.everyPart(ctx, q, func(resp *foreignCategories) {
			back := askedTitles(batch, resp.Query.Normalized, resp.Query.Redirects)
			for _, p := range resp.Query.Pages {
				from, ok := back[p.Title]
				if !ok {
					continue
				}
				for _, r := range p.Redirects {
					bare, _, _ := strings.Cut(r.Title, " (")
					if r.Fragment != "" || utf8.RuneCountInString(strings.TrimSpace(bare)) < aliasMin {
						continue
					}
					out[from] = append(out[from], r.Title)
				}
			}
		})
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// placeAliases returns, keyed by English article title, the other names of
// each claimed place of the stale articles, and whether the lookup went
// through. A failed lookup leaves the places with no other names.
func (b *Backing) placeAliases(ctx context.Context, stale []string, byArticle map[string][]int,
	claims []Claim) (map[string][]string, bool) {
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
	if len(places) == 0 {
		return nil, true
	}
	sort.Strings(places)
	var got map[string][]string
	err := b.patiently(ctx, func() (err error) {
		got, err = b.client.aliases(ctx, places)
		return err
	})
	if err != nil {
		logutil.FromContext(ctx).Warn("place aliases incomplete: matching names only, stating no contrast",
			"places", len(places), "err", err)
		return got, false
	}
	return got, true
}
