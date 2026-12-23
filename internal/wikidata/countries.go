package wikidata

import (
	"context"
	"sort"
	"strconv"
	"strings"
)

// FilmingCountries returns the item ids of the countries the given titles
// were filmed in, by the countries of their recorded filming places, joined
// with the countries of the given place items. Titles are IMDB ids. Ids that
// are neither are left out, and no ids asks nothing.
func (c *HTTPClient) FilmingCountries(ctx context.Context, imdbIDs, items []string) ([]string, error) {
	titles := make([]string, 0, len(imdbIDs))
	for _, id := range dedupe(imdbIDs) {
		if strings.HasPrefix(id, "tt") {
			titles = append(titles, strconv.Quote(id))
		}
	}
	places := make([]string, 0, len(items))
	for _, id := range dedupe(items) {
		if bareID(id) {
			places = append(places, "wd:"+id)
		}
	}
	if len(titles) == 0 && len(places) == 0 {
		return nil, nil
	}
	resp, err := c.query(ctx, filmingCountriesQuery(titles, places))
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(resp.Results.Bindings))
	var out []string
	for _, row := range resp.Results.Bindings {
		if id := itemID(row["country"].Value); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out, nil
}

// filmingCountriesQuery builds the SPARQL text finding the countries of the
// filming places of titles and of the places themselves. Wikidata records a
// country as its own country, and a title with only the country recorded says
// too little to count, so a title's place must lie inside the country.
func filmingCountriesQuery(titles, places []string) string {
	var parts []string
	if len(titles) > 0 {
		parts = append(parts, `{ VALUES ?imdb { `+strings.Join(titles, " ")+` }
    ?film wdt:P345 ?imdb ; wdt:P915 ?place . ?place wdt:P17 ?country . FILTER(?place != ?country) }`)
	}
	if len(places) > 0 {
		parts = append(parts, `{ VALUES ?place { `+strings.Join(places, " ")+` }
    ?place wdt:P17 ?country . }`)
	}
	return `SELECT DISTINCT ?country WHERE {
  ` + strings.Join(parts, "\n  UNION\n  ") + `
}`
}

// dedupe returns ids with repeats removed, first seen first.
func dedupe(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
