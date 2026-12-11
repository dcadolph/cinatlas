package wikipedia

import (
	"context"
	"net/url"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

// CategoryLocator finds the places a film's Wikipedia categories say it was
// shot in.
type CategoryLocator interface {
	ShotIn(ctx context.Context, articleTitle string) ([]model.Location, error)
}

// CategoryLocatorFunc adapts a function to the CategoryLocator interface.
type CategoryLocatorFunc func(ctx context.Context, articleTitle string) ([]model.Location, error)

// ShotIn calls the underlying function.
func (f CategoryLocatorFunc) ShotIn(ctx context.Context, articleTitle string) ([]model.Location, error) {
	return f(ctx, articleTitle)
}

// shotInPrefixes open the category names that record where a title was shot.
var shotInPrefixes = []string{
	"Category:Films shot in ",
	"Category:Television shows filmed in ",
	"Category:Television shows shot in ",
}

// ShotIn returns the places named by the article's "Films shot in" and
// "Television shows filmed in" categories, resolved to coordinates. Editors
// add these categories for where a title was shot, so unlike links in prose
// they name filming places and nothing else. Places without coordinates are
// dropped. It returns nothing, without error, for a blank title or an article
// with no such category.
func (c *HTTPClient) ShotIn(ctx context.Context, articleTitle string) ([]model.Location, error) {
	articleTitle = strings.TrimSpace(articleTitle)
	if articleTitle == "" {
		return nil, nil
	}
	var out struct {
		Query struct {
			Pages []struct {
				Categories []struct {
					Title string `json:"title"`
				} `json:"categories"`
			} `json:"pages"`
		} `json:"query"`
	}
	q := url.Values{
		"action": {"query"}, "titles": {articleTitle}, "prop": {"categories"},
		"cllimit": {"max"}, "clshow": {"!hidden"},
		"format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return nil, err
	}
	var places []string
	for _, p := range out.Query.Pages {
		for _, cat := range p.Categories {
			if place, ok := shotInPlace(cat.Title); ok {
				places = append(places, place)
			}
		}
	}
	if len(places) == 0 {
		return nil, nil
	}
	if len(places) > maxPlaceTitles {
		places = places[:maxPlaceTitles]
	}
	locations, err := c.coordinates(ctx, places, true)
	if err != nil {
		return nil, err
	}
	link := ArticleURL(articleTitle, "")
	for i := range locations {
		locations[i].SourceURL = link
	}
	return locations, nil
}

// shotInPlace returns the place a shot-in category names, such as "Mexico
// City" for "Category:Films shot in Mexico City", and whether the category is
// one. A leading "the" is dropped, so "the Philippines" asks for the
// Philippines article.
func shotInPlace(category string) (string, bool) {
	for _, prefix := range shotInPrefixes {
		place, ok := strings.CutPrefix(category, prefix)
		if !ok {
			continue
		}
		place = strings.TrimSpace(strings.TrimPrefix(place, "the "))
		return place, place != ""
	}
	return "", false
}
