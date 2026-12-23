package wikibulk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// Gap is the pause between Wikipedia requests.
	Gap = time.Second
	// maxRedirects is how many redirects lead from a title to its article.
	maxRedirects = 3
)

// pagesPart is the part of an answer that describes pages.
type pagesPart struct {
	// Normalized lists the titles the API spelled another way.
	Normalized []renamed `json:"normalized"`
	// Redirects lists the titles that lead to another page.
	Redirects []renamed `json:"redirects"`
	// Pages lists the pages themselves.
	Pages []struct {
		Title     string `json:"title"`
		PageProps struct {
			Item string `json:"wikibase_item"`
		} `json:"pageprops"`
		Revisions []struct {
			Slots struct {
				Main struct {
					Content string `json:"content"`
				} `json:"main"`
			} `json:"slots"`
		} `json:"revisions"`
	} `json:"pages"`
}

// renamed is a title the API answered under another name.
type renamed struct {
	// From is the title asked for.
	From string `json:"from"`
	// To is the title it leads to.
	To string `json:"to"`
}

// Page is one page as a bulk read returns it.
type Page struct {
	// Item is the page's Wikidata item id, empty when it has none.
	Item string
	// Text is the page's wikitext, empty when it was not asked for.
	Text string
}

// Articles returns the wikitext of every title in names, following redirects
// back to the title asked for. A title with no article maps to "".
func (s *Source) Articles(ctx context.Context, names []string) (map[string]string, error) {
	pages, err := s.pages(ctx, names, url.Values{
		"prop": {"revisions"}, "rvprop": {"content"}, "rvslots": {"main"}, "redirects": {"1"}})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		out[name] = pages[name].Text
	}
	return out, nil
}

// Pages returns the item and wikitext of every page in names as it stands, a
// redirect included.
func (s *Source) Pages(ctx context.Context, names []string) (map[string]Page, error) {
	return s.pages(ctx, names, url.Values{"prop": {"pageprops|revisions"}, "ppprop": {"wikibase_item"},
		"rvprop": {"content"}, "rvslots": {"main"}})
}

// Items returns the Wikidata item of every title in names that has one,
// following redirects back to the title asked for.
func (s *Source) Items(ctx context.Context, names []string) (map[string]string, error) {
	pages, err := s.pages(ctx, names, url.Values{
		"prop": {"pageprops"}, "ppprop": {"wikibase_item"}, "redirects": {"1"}})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		if item := pages[name].Item; item != "" {
			out[name] = item
		}
	}
	return out, nil
}

// pages asks for the pages in names and returns them under the names asked for.
func (s *Source) pages(ctx context.Context, names []string, params url.Values) (map[string]Page, error) {
	params.Set("titles", strings.Join(names, "|"))
	got, to := map[string]Page{}, map[string]string{}
	err := s.Query(ctx, params, func(raw json.RawMessage) error {
		var part pagesPart
		if err := json.Unmarshal(raw, &part); err != nil {
			return fmt.Errorf("decode pages: %w", err)
		}
		for _, m := range slices.Concat(part.Normalized, part.Redirects) {
			to[m.From] = m.To
		}
		for _, p := range part.Pages {
			page := got[p.Title]
			if p.PageProps.Item != "" {
				page.Item = p.PageProps.Item
			}
			if len(p.Revisions) > 0 {
				page.Text = p.Revisions[0].Slots.Main.Content
			}
			got[p.Title] = page
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]Page, len(names))
	for _, name := range names {
		final := name
		for range maxRedirects {
			if next, ok := to[final]; ok {
				final = next
			}
		}
		out[name] = got[final]
	}
	return out, nil
}
