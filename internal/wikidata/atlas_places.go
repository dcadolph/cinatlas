package wikidata

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/sameplace"
)

// maxPlaceChoices caps the remembered place choices. Past it the memory
// starts over, which costs one search per name.
const maxPlaceChoices = 10000

// itemIDPattern matches a Wikidata item id, which names its own place.
var itemIDPattern = regexp.MustCompile(`^Q[0-9]+$`)

// Namesake is another place that shares a searched name and has films.
type Namesake struct {
	// Name is the place's name with a qualifier that picks it out, such as
	// "Lagos, Portugal". Searched for, it opens that place's page.
	Name string
}

// placeChoice is what a place name resolves to.
type placeChoice struct {
	// main holds the place the name means, or every candidate when none has
	// films.
	main []string
	// items holds main and the places the includes list adds to it.
	items []string
	// namesakes lists the other places of the same name that have films.
	namesakes []Namesake
}

// placeFact is what a place page needs to know about one candidate.
type placeFact struct {
	// links is the item's sitelink count, which stands in for fame.
	links int
	// country is its country's name.
	country string
	// parent is the name of the place it lies directly within.
	parent string
	// label is its own name.
	label string
}

// WithIncludes adds, to the page of each place name, the films within the
// listed items, keyed by the name. A pin's films filed under a place beside
// it, such as a film set outside the town, then show on its page. Names
// match with accents and the okina folded away, so "Kauai" finds "Kauaʻi".
func WithIncludes(includes map[string][]string) AtlasOption {
	return func(a *Atlas) {
		a.includes = map[string][]string{}
		for name, items := range includes {
			key := fold.Name(name)
			a.includes[key] = append(a.includes[key], items...)
		}
	}
}

// choosePlace resolves a place name against data to the one place its page
// lists. An item id names itself. Among places that share the name, the one its
// plain address leads to wins, or the one with the most sitelinks when the name
// is not the atlas's own for any two, and the rest become namesakes. A name with a
// qualifier after its last comma, such as "Lagos, Portugal", picks the
// same-name place whose country or parent carries that name. Choices are
// remembered for the copy they were made against.
func (a *Atlas) choosePlace(ctx context.Context, data *atlasData, place string) (placeChoice, error) {
	place = strings.TrimSpace(place)
	key := strings.ToLower(place)
	a.choiceMu.Lock()
	if a.choicesFor != data {
		a.choicesFor, a.choices = data, map[string]placeChoice{}
	}
	choice, ok := a.choices[key]
	a.choiceMu.Unlock()
	if ok {
		return choice, nil
	}

	main, namesakes, err := a.mainPlace(ctx, data, place)
	if err != nil {
		return placeChoice{}, err
	}
	choice = placeChoice{main: main, namesakes: namesakes}
	name := place
	if itemIDPattern.MatchString(place) {
		// An item id takes in what its name does, unless a better known place
		// has the name.
		if name = data.spotLabel(place); !data.addresses.bestKnown(place, name) {
			name = ""
		}
	}
	choice.items = append(slices.Clone(main), a.includes[fold.Name(name)]...)
	for _, m := range main {
		choice.items = append(choice.items, data.hubsFor(m)...)
	}

	a.choiceMu.Lock()
	if a.choicesFor == data {
		if len(a.choices) >= maxPlaceChoices {
			a.choices = map[string]placeChoice{}
		}
		a.choices[key] = choice
	}
	a.choiceMu.Unlock()
	return choice, nil
}

// hubsFor returns the airports, ports, and stations named for a place that
// stand outside it, such as Marseille Provence Airport in Marignane for
// Marseille, so their films show on its page. A hub counts only when it lies
// within every place the named one does, which keeps a namesake city's
// airport off the page. A place that lies within no other, such as a ship,
// has none, since nothing would tell its namesakes' hubs from its own.
func (d *atlasData) hubsFor(item string) []string {
	var label string
	var around []string
	for _, s := range d.Spots {
		if len(s.Within) > 0 && s.Within[0] == item {
			label, around = s.Label, s.Within[1:]
			break
		}
	}
	if label == "" || len(around) == 0 {
		return nil
	}
	var hubs []string
	for _, s := range d.Spots {
		if len(s.Within) == 0 || slices.Contains(s.Within, item) || !namedFor(s.Label, label) {
			continue
		}
		if !slices.ContainsFunc(around, func(p string) bool { return !slices.Contains(s.Within, p) }) {
			hubs = append(hubs, s.Within[0])
		}
	}
	return hubs
}

// mainPlace returns the place a name means and its namesakes.
func (a *Atlas) mainPlace(ctx context.Context, data *atlasData, place string) ([]string, []Namesake, error) {
	if itemIDPattern.MatchString(place) {
		return []string{sameplace.Of(place)}, nil, nil
	}
	if item := sameplace.Named(place); data.addresses.hasPage(item) {
		return []string{item}, nil, nil
	}
	head, qualifier, qualified := cutQualifier(place)
	if qualified || strings.HasSuffix(place, ")") {
		// The site's own name for a place, such as "Austin, Texas", needs no search.
		if at, ok := data.addresses.bySlug[fold.Slug(place)]; ok {
			return []string{data.addresses.all[at].Item}, nil, nil
		}
	}
	ids, exact, err := a.client.searchPlace(ctx, place)
	if err != nil {
		return nil, nil, err
	}
	for i, id := range ids {
		ids[i] = sameplace.Of(id)
	}
	if !exact && qualified {
		picked, err := a.qualifiedPlace(ctx, head, qualifier)
		if err != nil {
			return nil, nil, err
		}
		if picked != "" {
			return []string{picked}, nil, nil
		}
	}
	// The search stops at a few candidates, so a common name can leave out the
	// place that has the films. The atlas adds its own places of the name.
	candidates := append(slices.Clone(ids), data.addresses.named(place, maxPlaceCandidates)...)
	var filmed []string
	for _, id := range candidates {
		if len(data.places[id]) > 0 && !slices.Contains(filmed, id) {
			filmed = append(filmed, id)
		}
	}
	if len(filmed) == 0 {
		return ids, nil, nil
	}
	// A place with no page of its own does not take a name from one that has.
	if slices.ContainsFunc(filmed, data.addresses.hasPage) {
		filmed = slices.DeleteFunc(filmed, func(id string) bool { return !data.addresses.hasPage(id) })
	}
	if len(filmed) == 1 {
		return filmed, nil, nil
	}
	facts, err := a.client.placeFacts(ctx, filmed)
	if err != nil {
		return nil, nil, err
	}
	main := filmed[0]
	if owner := data.addresses.owner(place); slices.Contains(filmed, owner) {
		main = owner
	} else {
		for _, id := range filmed[1:] {
			if facts[id].links > facts[main].links {
				main = id
			}
		}
	}
	var namesakes []Namesake
	for _, id := range filmed {
		if id == main {
			continue
		}
		fact := facts[id]
		qualifier := fact.country
		if qualifier == "" || strings.EqualFold(qualifier, facts[main].country) {
			qualifier = fact.parent
		}
		if qualifier == "" || fact.label == "" {
			continue
		}
		namesakes = append(namesakes, Namesake{Name: fact.label + ", " + qualifier})
	}
	return []string{main}, namesakes, nil
}

// qualifiedPlace returns the place named head whose country or parent is
// named qualifier, or nothing when none is.
func (a *Atlas) qualifiedPlace(ctx context.Context, head, qualifier string) (string, error) {
	ids, exact, err := a.client.searchPlace(ctx, head)
	if err != nil || !exact {
		return "", err
	}
	facts, err := a.client.placeFacts(ctx, ids)
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		fact := facts[id]
		if strings.EqualFold(fact.country, qualifier) || strings.EqualFold(fact.parent, qualifier) {
			return sameplace.Of(id), nil
		}
	}
	return "", nil
}

// cutQualifier splits a name at its last comma into the place and the
// qualifier that picks it out.
func cutQualifier(name string) (string, string, bool) {
	at := strings.LastIndex(name, ",")
	if at < 0 {
		return "", "", false
	}
	head, qualifier := strings.TrimSpace(name[:at]), strings.TrimSpace(name[at+1:])
	if head == "" || qualifier == "" {
		return "", "", false
	}
	return head, qualifier, true
}

// placeFacts looks up each item's sitelink count, name, country, and the
// place it lies directly within.
func (c *HTTPClient) placeFacts(ctx context.Context, ids []string) (map[string]placeFact, error) {
	values := make([]string, 0, len(ids))
	for _, id := range ids {
		values = append(values, "wd:"+id)
	}
	rows, err := c.query(ctx, `SELECT ?item ?links ?itemLabel ?countryLabel ?parentLabel WHERE {
  VALUES ?item { `+strings.Join(values, " ")+` }
  ?item wikibase:sitelinks ?links .
  OPTIONAL { ?item wdt:P17 ?country . }
  OPTIONAL { ?item wdt:P131 ?parent . }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "`+labelLanguages+`" . }
}`)
	if err != nil {
		return nil, err
	}
	facts := map[string]placeFact{}
	for _, row := range rows.Results.Bindings {
		id := itemID(row["item"].Value)
		fact, seen := facts[id]
		if !seen {
			fact.links, _ = strconv.Atoi(row["links"].Value)
			fact.label = readableLabel(row["itemLabel"].Value)
		}
		if fact.country == "" {
			fact.country = readableLabel(row["countryLabel"].Value)
		}
		if fact.parent == "" {
			fact.parent = readableLabel(row["parentLabel"].Value)
		}
		facts[id] = fact
	}
	return facts, nil
}

// Namesakes returns the other places with films that share the named
// place's name, or nothing while no copy is loaded.
func (a *Atlas) Namesakes(ctx context.Context, place string) ([]Namesake, error) {
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	if data == nil || strings.TrimSpace(place) == "" {
		return nil, nil
	}
	choice, err := a.choosePlace(ctx, data, place)
	if err != nil {
		return nil, err
	}
	return choice.namesakes, nil
}
