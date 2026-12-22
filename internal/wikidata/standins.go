package wikidata

import (
	"context"
	"slices"
	"sort"

	"github.com/dcadolph/cinatlas/internal/model"
)

// Item ids of the classes a stand-in lookup tests places against.
const (
	// qCountry is the country class.
	qCountry = "Q6256"
	// qSovereignState is the sovereign state class.
	qSovereignState = "Q3624078"
	// qFirstLevel is the first-level subdivision class, such as a US state.
	qFirstLevel = "Q10864048"
	// qSecondLevel is the second-level subdivision class, such as a county.
	qSecondLevel = "Q13220204"
	// qCeremonialCounty is the ceremonial county of England class, which
	// Wikidata keeps outside the subdivision classes.
	qCeremonialCounty = "Q180673"
	// qIrishCounty is the county of Ireland class, likewise kept outside.
	qIrishCounty = "Q179872"
	// qUSState is the US state class.
	qUSState = "Q35657"
	// qUSCounty is the US county class.
	qUSCounty = "Q47168"
	// qSettlement is the human settlement class, which every city, town,
	// and village sits under.
	qSettlement = "Q486972"
)

// standInFilm keys the one film a stand-in lookup reads, so the evidence
// checks the doubles page runs across many films apply to it unchanged.
const standInFilm = "film"

// StandIns returns the filming places of one title that played a different
// place in its story, each paired with the place it played.
//
// It applies the doubles page's evidence to a single title. A shoot counts
// only when it is not one of the title's settings playing itself, and only
// when the title's specific settings all lie in one region, because Wikidata
// never says which setting a shoot stood in for. A title set in New York and
// Tokyo and shot in Toronto reports nothing rather than a guess.
//
// A shoot recorded only as a country, state, province, or county stands in for
// nothing, because a pin on a whole region says nothing about where the camera
// was. A story set in a state can still be played, since "the Overlook is in
// Colorado" is what the film claims, but a story set in a whole country cannot.
func (c *HTTPClient) StandIns(ctx context.Context, imdbID string) ([]model.StandIn, error) {
	rows, err := c.query(ctx, standInQuery(imdbID))
	if err != nil {
		return nil, err
	}
	return rows.standIns(), nil
}

// standInQuery builds the SPARQL text for one title's filming places and
// settings, with coordinates, whether each is a country or a region inside
// one, whether each is a human settlement, and the places that hold each one
// administratively or as its country.
func standInQuery(imdbID string) string {
	return `SELECT ?kind ?place ?placeLabel ?coord ?region ?town ?anc ?ancKind WHERE {
  ?film wdt:P345 "` + imdbID + `" .
  { ?film wdt:P915 ?place . BIND("filming" AS ?kind) }
  UNION { ?film wdt:P840 ?place . BIND("setting" AS ?kind) }
  OPTIONAL { ?place wdt:P625 ?coord . }
  OPTIONAL {
    ?place wdt:P31/wdt:P279? ?region .
    VALUES ?region { wd:` + qCountry + ` wd:` + qSovereignState + ` wd:` + qFirstLevel + ` wd:` + qSecondLevel + `
      wd:` + qCeremonialCounty + ` wd:` + qIrishCounty + ` wd:` + qUSState + ` wd:` + qUSCounty + ` }
  }
  BIND(EXISTS { ?place wdt:P31/wdt:P279* wd:` + qSettlement + ` } AS ?town)
  OPTIONAL {
    { ?place wdt:P131+ ?anc . BIND("admin" AS ?ancKind) }
    UNION { ?place wdt:P17 ?anc . BIND("country" AS ?ancKind) }
  }
  SERVICE wikibase:label {
    bd:serviceParam wikibase:language "` + labelLanguages + `" .
    ?place rdfs:label ?placeLabel .
  }
}`
}

// standInPlace is one filming place or setting read from a stand-in query.
type standInPlace struct {
	// id is the place's item id.
	id string
	// name is the readable label.
	name string
	// coord is the WKT point, empty when Wikidata has none.
	coord string
	// country reports that the place is itself a country.
	country bool
	// region reports that the place is a country or a state, province, or
	// county inside one.
	region bool
	// town reports that the place is a human settlement, such as a city,
	// town, or village. Berlin and Tokyo are towns and regions at once.
	town bool
}

// adminOnly reports whether the place is a state, province, or county and
// not a settlement as well.
func (p *standInPlace) adminOnly() bool {
	return p.region && !p.town
}

// standIns reads a stand-in query's rows and keeps the shoots that stood in
// for the title's one region of settings.
func (r sparqlResponse) standIns() []model.StandIn {
	ev := evidence{
		settings: make(map[string][]setting),
		admin:    make(map[string]map[string]bool),
		country:  make(map[string]map[string]bool),
	}
	places := make(map[string]*standInPlace)
	var shots, sets []string
	seen := make(map[string]bool)
	for _, row := range r.Results.Bindings {
		id := entityID(row["place"].Value)
		if id == "" {
			continue
		}
		p := places[id]
		if p == nil {
			p = &standInPlace{id: id, name: readableLabel(row["placeLabel"].Value)}
			places[id] = p
		}
		if p.coord == "" {
			p.coord = row["coord"].Value
		}
		p.town = p.town || row["town"].Value == "true"
		switch entityID(row["region"].Value) {
		case "":
		case qCountry, qSovereignState:
			p.country, p.region = true, true
		default:
			p.region = true
		}
		if anc := entityID(row["anc"].Value); anc != "" && anc != id {
			into := ev.admin
			if row["ancKind"].Value == "country" {
				into = ev.country
			}
			if into[id] == nil {
				into[id] = make(map[string]bool)
			}
			into[id][anc] = true
		}
		kind := row["kind"].Value
		if seen[kind+"|"+id] {
			continue
		}
		seen[kind+"|"+id] = true
		switch kind {
		case "filming":
			shots = append(shots, id)
		case "setting":
			sets = append(sets, id)
		}
	}
	for _, id := range sets {
		ev.settings[standInFilm] = append(ev.settings[standInFilm], setting{id: id, coord: places[id].coord})
	}
	played, region := standInTarget(ev, sets, places)
	if played == nil {
		return nil
	}
	nearby := nearbySettings(played, region)
	playedLat, playedLon, _ := parsePoint(played.coord)
	out := make([]model.StandIn, 0, len(shots))
	for _, id := range shots {
		shot := places[id]
		lat, lon, ok := parsePoint(shot.coord)
		if !ok || shot.name == "" || shot.region {
			continue
		}
		if ev.playsItself(standInFilm, id, shot.coord) || heldBySetting(ev, id, sets) ||
			holdsAnother(ev, id, shots) {
			continue
		}
		out = append(out, model.StandIn{
			Shot:   model.ResolvedLocation(shot.name, "wikidata", lat, lon),
			Played: model.ResolvedLocation(played.name, "wikidata", playedLat, playedLon),
			KM:     haversine(shot.coord, played.coord),
			Nearby: nearby,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].KM > out[j].KM })
	return out
}

// holdsAnother reports whether a shooting place holds another of the title's
// shooting places, which names the same shoot less precisely.
func holdsAnother(ev evidence, shot string, shots []string) bool {
	for _, other := range shots {
		if other != shot && ev.holds(shot, other) {
			return true
		}
	}
	return false
}

// heldBySetting reports whether any setting holds the shooting place as its
// country, which playsItself leaves to the administrative tree alone.
func heldBySetting(ev evidence, shot string, sets []string) bool {
	for _, set := range sets {
		if ev.holds(set, shot) {
			return true
		}
	}
	return false
}

// standInTarget returns the one setting every stand-in played and the
// title's specific settings in its region, or nil when the settings do not
// settle on one region. Among several specific settings in one region it
// picks the most central, so arcs meet at one point. A city or smaller place
// leads over a state, province, or county, so the pick is made among those
// alone unless every setting is a state.
func standInTarget(ev evidence, sets []string, places map[string]*standInPlace) (*standInPlace, []*standInPlace) {
	var region []*standInPlace
	for _, id := range sets {
		p := places[id]
		if p.country || p.name == "" {
			continue
		}
		if _, _, ok := parsePoint(p.coord); !ok {
			continue
		}
		if ev.standsFor(standInFilm, id) && !broadSetting(ev, id, sets) {
			region = append(region, p)
		}
	}
	if len(region) == 0 {
		return nil, nil
	}
	leads := slices.DeleteFunc(slices.Clone(region), (*standInPlace).adminOnly)
	if len(leads) == 0 {
		leads = region
	}
	best, bestSum := leads[0], -1.0
	for _, p := range leads {
		sum := 0.0
		for _, q := range leads {
			sum += haversine(p.coord, q.coord)
		}
		if bestSum < 0 || sum < bestSum {
			best, bestSum = p, sum
		}
	}
	return best, region
}

// nearbySettings returns the names of the region's settings other than the
// played one, nearest to it first.
func nearbySettings(played *standInPlace, region []*standInPlace) []string {
	others := make([]*standInPlace, 0, len(region))
	for _, p := range region {
		if p != played {
			others = append(others, p)
		}
	}
	sort.SliceStable(others, func(i, j int) bool {
		return haversine(played.coord, others[i].coord) < haversine(played.coord, others[j].coord)
	})
	names := make([]string, 0, len(others))
	for _, p := range others {
		names = append(names, p.name)
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

// broadSetting reports whether a setting holds another of the title's
// settings, such as a state around the city the story names.
func broadSetting(ev evidence, id string, sets []string) bool {
	for _, other := range sets {
		if other != id && ev.holds(id, other) {
			return true
		}
	}
	return false
}
