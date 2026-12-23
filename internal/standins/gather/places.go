package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

const (
	// placesFile holds what Wikidata knows of every place.
	placesFile = "places.json"
	// placesBatch is how many places one query asks about.
	placesBatch = 200
	// sameCityKM is how near a setting may be to a filming place and still be
	// that place playing itself. It is wider than the 30 km asked of pairs read
	// by hand, since nobody has yet ruled out two names for one area.
	sameCityKM = 50
)

// countryClasses are the classes of whole countries. A shoot recorded only as
// a country says nothing about where the camera was.
var countryClasses = []string{"Q6256", "Q3624078"}

// plainNames gives the name to show for a place whose Wikidata label would
// puzzle a reader. The label stays on as an alias.
var plainNames = map[string]string{
	"Q599866":   "Astapovo", // Labeled Lev Tolstoy, which reads as the writer.
	"Q69309966": "Pretzsch", // Labeled Bahnhof Pretzsch, the town's station.
}

// place is what Wikidata knows of one place, in the shape of placesFile.
type place struct {
	// Label is the English name, or the one shared by every language.
	Label string `json:"label,omitempty"`
	// Title is the English article's title, empty when there is none.
	Title string `json:"title,omitempty"`
	// Names are the English aliases.
	Names []string `json:"names"`
	// Coord is the WKT point, empty when there is none.
	Coord string `json:"coord,omitempty"`
	// Anc lists the places that hold this one, each an item id and "admin" or
	// "country".
	Anc [][]string `json:"anc"`
	// Reg lists the region classes the place belongs to.
	Reg []string `json:"reg,omitempty"`
}

// point reads the place's coordinates.
func (p *place) point() (lat, lon float64, ok bool) {
	inner, found := strings.CutPrefix(p.Coord, "Point(")
	parts := strings.Fields(strings.TrimSuffix(inner, ")"))
	if !found || len(parts) != 2 {
		return 0, 0, false
	}
	lon, errLon := strconv.ParseFloat(parts[0], 64)
	lat, errLat := strconv.ParseFloat(parts[1], 64)
	return lat, lon, errLon == nil && errLat == nil
}

// country reports whether the place is a whole country.
func (p *place) country() bool {
	return slices.ContainsFunc(p.Reg, func(class string) bool { return slices.Contains(countryClasses, class) })
}

// prose returns the names prose may use for the place.
func (p *place) prose() []string {
	return wikipedia.ProseNames(p.Label, p.Title, p.Names...)
}

// atlas maps item ids to places.
type atlas map[string]*place

// within reports whether place a is b or sits inside it.
func (m atlas) within(a, b string) bool {
	return a == b || m[a] != nil && slices.ContainsFunc(m[a].Anc, func(h []string) bool { return h[0] == b })
}

// usable reports whether a pair can name and locate a place.
func (m atlas) usable(item string) bool {
	p := m[item]
	if p == nil || p.Label == "" {
		return false
	}
	_, _, ok := p.point()
	return ok
}

// km returns the distance between two usable places.
func (m atlas) km(a, b string) float64 {
	aLat, aLon, _ := m[a].point()
	bLat, bLon, _ := m[b].point()
	return model.DistanceKM(aLat, aLon, bLat, bLon)
}

// loadPlaces returns the work folder's places after asking for the ones among
// items it lacks.
func (g *gatherer) loadPlaces(ctx context.Context, items []string) (atlas, error) {
	path := filepath.Join(g.Dir, placesFile)
	places := atlas{}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("%w: %w", ErrWork, err)
	}
	if err == nil {
		if err := json.Unmarshal(raw, &places); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrWork, placesFile, err)
		}
	}
	return places, g.addPlaces(ctx, places, items)
}

// addPlaces asks for the places among items that places lacks and saves them
// all. Offline it only reports how many are missing.
func (g *gatherer) addPlaces(ctx context.Context, places atlas, items []string) error {
	var need []string
	for _, item := range items {
		if places[item] == nil {
			need = append(need, item)
		}
	}
	sort.Strings(need)
	need = slices.Compact(need)
	if len(need) == 0 {
		return nil
	}
	if g.Offline {
		g.Progress(fmt.Sprintf("%d places are missing from %s", len(need), placesFile))
		return nil
	}
	done := 0
	for batch := range slices.Chunk(need, placesBatch) {
		if err := g.askPlaces(ctx, places, batch); err != nil {
			return fmt.Errorf("places: %w", err)
		}
		raw, err := json.Marshal(places)
		if err != nil {
			return fmt.Errorf("encode places: %w", err)
		}
		if err := saveFile(filepath.Join(g.Dir, placesFile), raw); err != nil {
			return err
		}
		done += len(batch)
		g.Progress(fmt.Sprintf("places: %d of %d", done, len(need)))
	}
	return nil
}

// askPlaces asks Wikidata about one batch and adds it to places only once
// every answer is in.
func (g *gatherer) askPlaces(ctx context.Context, places atlas, batch []string) error {
	values := " VALUES ?x { wd:" + strings.Join(batch, " wd:") + " } "
	got := make(atlas, len(batch))
	for _, item := range batch {
		got[item] = &place{Names: []string{}, Anc: [][]string{}}
	}
	queries := []struct {
		text string
		add  func(p *place, row map[string]string)
	}{{
		text: `SELECT ?x ?l ?m ?c ?t WHERE {` + values + `
  OPTIONAL { ?x rdfs:label ?l FILTER(LANG(?l) = "en") }
  OPTIONAL { ?x rdfs:label ?m FILTER(LANG(?m) = "mul") }
  OPTIONAL { ?x wdt:P625 ?c }
  OPTIONAL { ?t schema:about ?x ; schema:isPartOf <https://en.wikipedia.org/> } }`,
		add: func(p *place, row map[string]string) {
			if p.Label = row["l"]; p.Label == "" {
				p.Label = row["m"]
			}
			if p.Coord == "" || row["c"] != "" && row["c"] < p.Coord {
				p.Coord = row["c"]
			}
			if _, page, ok := strings.Cut(row["t"], "/wiki/"); ok {
				if name, err := url.PathUnescape(page); err == nil {
					p.Title = strings.ReplaceAll(name, "_", " ")
				}
			}
		},
	}, {
		text: `SELECT ?x ?a WHERE {` + values + `?x skos:altLabel ?a FILTER(LANG(?a) = "en") }`,
		add:  func(p *place, row map[string]string) { p.Names = append(p.Names, row["a"]) },
	}, {
		text: `SELECT DISTINCT ?x ?a ?k WHERE {` + values + `{ ?x wdt:P131+ ?a BIND("admin" AS ?k) }
  UNION { ?x wdt:P17 ?a BIND("country" AS ?k) } }`,
		add: func(p *place, row map[string]string) {
			p.Anc = append(p.Anc, []string{wikibulk.ItemID(row["a"]), row["k"]})
		},
	}, {
		text: `SELECT DISTINCT ?x ?g WHERE {` + values + `
  VALUES ?g { wd:Q6256 wd:Q3624078 wd:Q10864048 wd:Q13220204 wd:Q180673 wd:Q179872 wd:Q35657 wd:Q47168 }
  ?x wdt:P31/wdt:P279? ?g }`,
		add: func(p *place, row map[string]string) { p.Reg = append(p.Reg, wikibulk.ItemID(row["g"])) },
	}}
	for _, q := range queries {
		rows, err := g.source.Rows(ctx, q.text)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if p := got[wikibulk.ItemID(row["x"])]; p != nil {
				q.add(p, row)
			}
		}
	}
	for item, p := range got {
		places[item] = p
	}
	return nil
}

// candidate is one filming place that may have played one setting.
type candidate struct {
	// shot is the filming place's item id.
	shot string
	// story is the setting's item id.
	story string
}

// candidates returns the pairs of a title that could be stand-ins. A filming
// place is left out when it is a whole country, or when it is, holds, sits in,
// or is near one of the title's settings, since it then played itself. A
// story set in a whole country does not explain a shoot inside it that way,
// but no place inside a country can play that country.
func (m atlas) candidates(t title) []candidate {
	var out []candidate
	for _, shot := range t.shots {
		if !m.usable(shot) || m[shot].country() || slices.ContainsFunc(t.sets, func(set string) bool {
			return m.playedItself(shot, set)
		}) {
			continue
		}
		for _, set := range t.sets {
			if m.usable(set) && !m.within(shot, set) && !m.within(set, shot) {
				out = append(out, candidate{shot: shot, story: set})
			}
		}
	}
	return out
}

// playedItself reports whether a setting explains a shoot at shot.
func (m atlas) playedItself(shot, set string) bool {
	if m[set] == nil {
		return shot == set
	}
	_, _, located := m[set].point()
	return shot == set || m.within(set, shot) || m.within(shot, set) && !m[set].country() ||
		located && m.km(shot, set) < sameCityKM
}
