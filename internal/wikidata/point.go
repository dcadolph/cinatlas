package wikidata

import (
	"context"
	"net/url"
	"regexp"
)

// itemPattern matches a Wikidata item id.
var itemPattern = regexp.MustCompile(`^Q[1-9][0-9]*$`)

// Point returns where an item is, and false when Wikidata has no coordinates
// for it.
func (c *HTTPClient) Point(ctx context.Context, item string) (lat, lon float64, ok bool, err error) {
	if !itemPattern.MatchString(item) {
		return 0, 0, false, nil
	}
	query := `SELECT ?coord WHERE { wd:` + item + ` wdt:P625 ?coord . }`
	var out sparqlResponse
	if err := c.getJSON(ctx, c.endpoint, url.Values{"query": {query}, "format": {"json"}},
		"application/sparql-results+json", &out); err != nil {
		return 0, 0, false, err
	}
	for _, row := range out.Results.Bindings {
		if lat, lon, ok := ParsePoint(row["coord"].Value); ok {
			return lat, lon, true, nil
		}
	}
	return 0, 0, false, nil
}
