package wikidata

import (
	"context"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// notIn lists, by spot item, the country Wikidata's chain of parents puts a
// spot in by mistake, through a district or a state that is no more. Each spot
// stays in the country its own record names. Places whose country is disputed,
// and places that do cross a border, are not slips and are never listed.
var notIn = map[string]string{
	"Q4065":     "Q35",  // Stralsund, Germany, is not in Denmark.
	"Q421806":   "Q212", // St. Paraskevi Church, Radruż, Poland, is not in Ukraine.
	"Q16913424": "Q212", // Museum of Kresy, Lubaczów, Poland, is not in Ukraine.
	"Q11359590": "Q865", // Shanghai County, China, is not in Taiwan.
}

// countriesOf returns the items of the countries among the places a spot lies
// within, a state or province counting as its country, in item order.
func countriesOf(within []string) []string {
	var out []string
	for _, item := range within {
		d, ok := divisions()[item]
		if !ok {
			continue
		}
		if d.country != "" {
			item = d.country
		}
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	slices.Sort(out)
	return out
}

// logNewTies logs each spot in several countries that the last copy did not
// have in the same ones, so a person can tell a slip from a border. With no
// last copy there is nothing to compare, and nothing is logged.
func logNewTies(ctx context.Context, last, data *atlasData) {
	if last == nil {
		return
	}
	known := map[string]string{}
	for _, s := range last.Spots {
		if len(s.Within) > 0 {
			known[s.Within[0]] = strings.Join(countriesOf(s.Within), " ")
		}
	}
	log := logutil.FromContext(ctx)
	for _, s := range data.Spots {
		countries := countriesOf(s.Within)
		if len(countries) < 2 || known[s.Within[0]] == strings.Join(countries, " ") {
			continue
		}
		names := make([]string, len(countries))
		for i, c := range countries {
			names[i] = divisions()[c].name
		}
		slices.Sort(names)
		log.Warn("atlas place newly in several countries", "item", s.Within[0], "place", s.Label,
			"countries", strings.Join(names, ", "))
	}
}
