package wikidata

import (
	"context"
	"net/url"
	"slices"
	"strings"
)

const (
	// londonItem is London, and greaterLondon the region Wikidata puts its
	// streets and stations in instead.
	londonItem, greaterLondon = "Q84", "Q23306"
	// cityClass is Wikidata's class of cities.
	cityClass = "Q515"
	// townClasses are its classes of towns, villages, and municipalities.
	townClasses = "wd:Q3957 wd:Q532 wd:Q15284"
)

// Nest says how a title's places sit inside one another.
type Nest struct {
	// Within lists, by item id, the other places of the title that hold one.
	Within map[string][]string
	// Cities marks the places that are cities.
	Cities map[string]bool
	// Towns marks the places that are towns, villages, or municipalities.
	Towns map[string]bool
}

// Nest returns which of items hold others of them, and which are cities or
// towns. Ids that are not Wikidata's are left out.
func (c *HTTPClient) Nest(ctx context.Context, items []string) (Nest, error) {
	out := Nest{Within: map[string][]string{}, Cities: map[string]bool{}, Towns: map[string]bool{}}
	var ids []string
	for _, item := range items {
		if itemPattern.MatchString(item) {
			ids = append(ids, item)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return out, nil
	}
	var resp sparqlResponse
	if err := c.getJSON(ctx, c.endpoint, url.Values{"query": {nestQuery(ids)}, "format": {"json"}},
		"application/sparql-results+json", &resp); err != nil {
		return Nest{}, err
	}
	hold := func(item, holder string) {
		if item != holder && slices.Contains(ids, holder) && !slices.Contains(out.Within[item], holder) {
			out.Within[item] = append(out.Within[item], holder)
		}
	}
	for _, row := range resp.Results.Bindings {
		item, holder := itemID(row["place"].Value), itemID(row["holder"].Value)
		switch class := itemID(row["class"].Value); {
		case class == cityClass:
			out.Cities[item] = true
		case class != "":
			out.Towns[item] = true
		case holder == greaterLondon:
			hold(item, greaterLondon)
			hold(item, londonItem)
		default:
			hold(item, holder)
		}
	}
	// A street may record its city and not the country the city records.
	for _, item := range ids {
		for i := 0; i < len(out.Within[item]); i++ {
			for _, above := range out.Within[out.Within[item][i]] {
				hold(item, above)
			}
		}
	}
	return out, nil
}

// nestQuery builds the SPARQL text Nest asks.
func nestQuery(ids []string) string {
	places := "wd:" + strings.Join(ids, " wd:")
	holders := places
	if slices.Contains(ids, londonItem) && !slices.Contains(ids, greaterLondon) {
		holders += " wd:" + greaterLondon
	}
	return `SELECT ?place ?holder ?class WHERE {
  { VALUES ?place { ` + places + ` } VALUES ?holder { ` + holders + ` } ?place wdt:P131+ ?holder . }
  UNION
  { VALUES ?place { ` + places + ` } VALUES ?holder { ` + holders + ` } ?place wdt:P17 ?holder . }
  UNION
  { VALUES ?place { ` + places + ` } VALUES ?class { wd:` + cityClass + ` ` + townClasses + ` }
    ?place wdt:P31/wdt:P279* ?class . }
}`
}
