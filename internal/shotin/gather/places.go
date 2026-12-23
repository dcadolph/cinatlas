package gather

import (
	"context"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/shotin"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// placesFile keeps what Wikidata knows of each category's place.
	placesFile = "places.jsonl"
	// kindsFile keeps what each place the data holds is.
	kindsFile = "kinds.jsonl"
	// placeBatch is how many places one query asks about.
	placeBatch = 100
	// continentClass is the class of continents, too large to say anything.
	continentClass = "Q5107"
)

// wideClasses are the classes of places too large to pin to a spot:
// countries, first-level divisions such as states, and counties.
var wideClasses = []string{"Q6256", "Q3624078", "Q3336843", "Q10864048", "Q28575"}

// cityClasses are the classes of settlements, which are spots even when they
// are also a state, as Berlin is.
var cityClasses = []string{"Q515", "Q3957", "Q532"}

// countryClasses are the classes of whole countries.
var countryClasses = []string{"Q6256", "Q3624078"}

// misled lists places a category page links that are not the place it is
// about, found by reading the list: a film company named on the page of the
// studios it used, and the island region that shares a country's name.
var misled = map[string]string{
	"Q30166817": "place is a company",
	"Q3359409":  "place is a region, not the country",
}

// place is what Wikidata knows of one place.
type place struct {
	// Label is the English name, or the one shared by every language.
	Label string `json:"label,omitempty"`
	// Coord is the WKT point, empty when there is none.
	Coord string `json:"coord,omitempty"`
	// Within lists the items of the places that hold this one.
	Within []string `json:"within,omitempty"`
	// Classes lists which of the classes above the place belongs to.
	Classes []string `json:"classes,omitempty"`
}

// wide reports whether the place is too large to pin to a spot.
func (p place) wide() bool {
	is := func(class string) bool { return slices.Contains(p.Classes, class) }
	return slices.ContainsFunc(wideClasses, is) && !slices.ContainsFunc(cityClasses, is)
}

// country reports whether the place is a whole country.
func (p place) country() bool {
	return slices.ContainsFunc(countryClasses, func(class string) bool { return slices.Contains(p.Classes, class) })
}

// skip returns why the data cannot hold the place, or "".
func (p place) skip() string {
	_, _, ok := wikidata.ParsePoint(p.Coord)
	switch {
	case p.Label == "":
		return "place has no name"
	case !ok:
		return "place has no coordinates"
	case slices.Contains(p.Classes, continentClass):
		return "place is a continent"
	}
	return ""
}

// unfit returns why the named category cannot count as shot at its place, or
// "". A country found for a category named for a city inside it, as Finland is
// for Helsinki, says less than the category does.
func unfit(name string, c category, p place) string {
	if why := p.skip(); why != "" {
		return why
	}
	if why := misled[c.Place]; why != "" {
		return why
	}
	head, _, _ := strings.Cut(placeName(name), ", ")
	if !sharesWord(head, p.Label) && p.country() {
		return "place is the country around the one named"
	}
	return ""
}

// loadPlaces returns what Wikidata knows of every item in items.
func (g *gatherer) loadPlaces(ctx context.Context, items []string) (map[string]place, error) {
	return load(ctx, g, placesFile, "places", placeBatch, items, g.askPlaces)
}

// askPlaces asks Wikidata about one batch of places.
func (g *gatherer) askPlaces(ctx context.Context, batch []string) (map[string]place, error) {
	got := make(map[string]place, len(batch))
	for _, item := range batch {
		got[item] = place{}
	}
	values := "VALUES ?x { " + entities(batch) + " } "
	classes := slices.Concat(wideClasses, cityClasses, []string{continentClass})
	err := g.ask(ctx, []question{{
		text: `SELECT ?x ?l ?m ?c WHERE { ` + values + `
  OPTIONAL { ?x rdfs:label ?l FILTER(LANG(?l) = "en") } OPTIONAL { ?x rdfs:label ?m FILTER(LANG(?m) = "mul") }
  OPTIONAL { ?x wdt:P625 ?c } }`,
		add: func(item string, row map[string]string) {
			p := got[item]
			if p.Label = row["l"]; p.Label == "" {
				p.Label = row["m"]
			}
			if p.Coord == "" || row["c"] != "" && row["c"] < p.Coord {
				p.Coord = row["c"]
			}
			got[item] = p
		},
	}, {
		text: `SELECT DISTINCT ?x ?a WHERE { ` + values + `{ ?x wdt:P131+ ?a } UNION { ?x wdt:P17 ?a } }`,
		add: func(item string, row map[string]string) {
			p := got[item]
			if a := wikibulk.ItemID(row["a"]); a != item && !slices.Contains(p.Within, a) {
				p.Within = append(p.Within, a)
				slices.Sort(p.Within)
			}
			got[item] = p
		},
	}, {
		text: `SELECT DISTINCT ?x ?k WHERE { ` + values + `VALUES ?k { ` + entities(classes) + ` } ?x wdt:P31/wdt:P279* ?k }`,
		add: func(item string, row map[string]string) {
			p := got[item]
			p.Classes = append(p.Classes, wikibulk.ItemID(row["k"]))
			slices.Sort(p.Classes)
			got[item] = p
		},
	}})
	return got, err
}

// addKinds notes on each place what Wikidata says it is.
func (g *gatherer) addKinds(ctx context.Context, places []shotin.Place) error {
	items := make([]string, len(places))
	for i, p := range places {
		items[i] = p.Item
	}
	kinds, err := load(ctx, g, kindsFile, "kinds", placeBatch, items, g.askKinds)
	if err != nil {
		return err
	}
	for i, p := range places {
		places[i].Kinds = kinds[p.Item]
	}
	return nil
}

// askKinds asks Wikidata what one batch of places are.
func (g *gatherer) askKinds(ctx context.Context, batch []string) (map[string][]string, error) {
	got := make(map[string][]string, len(batch))
	for _, item := range batch {
		got[item] = nil
	}
	err := g.ask(ctx, []question{{
		text: `SELECT DISTINCT ?x ?kind WHERE { VALUES ?x { ` + entities(batch) + ` } ?x wdt:P31 ?kind }`,
		add: func(item string, row map[string]string) {
			got[item] = append(got[item], wikibulk.ItemID(row["kind"]))
			slices.Sort(got[item])
		},
	}})
	return got, err
}
