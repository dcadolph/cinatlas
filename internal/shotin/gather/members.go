package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"

	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

// membersFile keeps the pages of each category.
const membersFile = "members.jsonl"

// member is one article in a category.
type member struct {
	// Page is the article's title.
	Page string `json:"p"`
	// Item is its Wikidata item, empty when it has none.
	Item string `json:"q,omitempty"`
}

// loadMembers returns the articles of every category in names.
func (g *gatherer) loadMembers(ctx context.Context, names []string) (map[string][]member, error) {
	saved, err := openJournal[[]member](g.Dir, membersFile)
	if err != nil {
		return nil, err
	}
	need := saved.lacks(names)
	for i, name := range need {
		pages, err := g.askMembers(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("members of %q: %w", name, err)
		}
		if err := saved.add(map[string][]member{name: pages}); err != nil {
			return nil, err
		}
		g.Progress(fmt.Sprintf("members: %d of %d, %d in %s", i+1, len(need), len(pages), name))
		if err := g.source.Sleep(ctx, wikibulk.Gap); err != nil {
			return nil, err
		}
	}
	return saved.have, nil
}

// askMembers lists the articles directly in one category. A redirect in it is
// left out: it is no article, so nothing on it can be checked.
func (g *gatherer) askMembers(ctx context.Context, name string) ([]member, error) {
	params := url.Values{
		"generator": {"categorymembers"}, "gcmtitle": {"Category:" + name}, "gcmnamespace": {"0"},
		"gcmlimit": {"500"}, "prop": {"info|pageprops"}, "ppprop": {"wikibase_item"},
	}
	at := map[string]int{}
	redirects := map[string]bool{}
	var out []member
	err := g.source.Query(ctx, params, func(raw json.RawMessage) error {
		var part struct {
			Pages []struct {
				Title     string `json:"title"`
				Redirect  bool   `json:"redirect"`
				PageProps struct {
					Item string `json:"wikibase_item"`
				} `json:"pageprops"`
			} `json:"pages"`
		}
		if err := json.Unmarshal(raw, &part); err != nil {
			return fmt.Errorf("decode members: %w", err)
		}
		for _, p := range part.Pages {
			if p.Redirect {
				redirects[p.Title] = true
			}
			i, seen := at[p.Title]
			if !seen {
				i = len(out)
				at[p.Title] = i
				out = append(out, member{Page: p.Title})
			}
			if itemID.MatchString(p.PageProps.Item) {
				out[i].Item = p.PageProps.Item
			}
		}
		return nil
	})
	return slices.DeleteFunc(out, func(m member) bool { return redirects[m.Page] }), err
}
