package wikidata

import (
	"context"
	"strings"
)

// companyTypes are the item classes that mark a linked page as a company
// rather than a place: business, company, enterprise, public company, film
// and television production company, and animation studio. A studio lot
// such as Pinewood Studios is only a film studio, so it stays a place, while
// an effects house such as Framestore also counts as a production company.
const companyTypes = "wd:Q4830453 wd:Q783794 wd:Q6881511 wd:Q891723 wd:Q1762059 " +
	"wd:Q10689397 wd:Q1107679"

// Companies reports which of the given item ids are companies by
// companyTypes. Ids that are not item ids are ignored.
func (c *HTTPClient) Companies(ctx context.Context, items []string) (map[string]bool, error) {
	values := make([]string, 0, len(items))
	for _, id := range items {
		if bareID(id) {
			values = append(values, "wd:"+id)
		}
	}
	if len(values) == 0 {
		return map[string]bool{}, nil
	}
	resp, err := c.query(ctx, companiesQuery(values))
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(resp.Results.Bindings))
	for _, row := range resp.Results.Bindings {
		out[itemID(row["item"].Value)] = true
	}
	return out, nil
}

// companiesQuery builds the SPARQL text finding which of values are
// instances of a company type.
func companiesQuery(values []string) string {
	return `SELECT DISTINCT ?item WHERE {
  VALUES ?item { ` + strings.Join(values, " ") + ` }
  VALUES ?type { ` + companyTypes + ` }
  ?item wdt:P31 ?type .
}`
}
