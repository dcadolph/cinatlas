package wikidata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// maxDoublesRows caps one stand-in query. A film records several filming
// locations and several settings, and the query pairs every one against every
// other, so the row count runs well ahead of the film count.
const maxDoublesRows = 800

// maxReverseRows caps a reverse stand-in query. A place as busy as New York is
// the setting of thousands of big films with many settings each, which the
// evidence check then sets aside, so the films that remain sit far down the
// list. A higher cap reaches them for a few more seconds of query time.
const maxReverseRows = 3000

// DoublesFinder reports the places a named place has stood in for on screen,
// or with reverse set, the places that have stood in for it.
type DoublesFinder interface {
	Doubles(ctx context.Context, place string, reverse bool) ([]Stand, error)
}

// DoublesFinderFunc adapts a function to the DoublesFinder interface.
type DoublesFinderFunc func(ctx context.Context, place string, reverse bool) ([]Stand, error)

// Doubles calls the underlying function.
func (f DoublesFinderFunc) Doubles(ctx context.Context, place string, reverse bool) ([]Stand, error) {
	return f(ctx, place, reverse)
}

// Stand is one place standing in for another on screen, with the films that
// did it. A film is counted once per pair no matter how many rows it produced.
type Stand struct {
	// Shot is the place the camera was actually at.
	Shot string
	// Played is the place the story claims to be.
	Played string
	// Films are the titles that made the swap, most sitelinked first.
	Films []Film
	// Spots are the specific places inside Shot that the camera recorded, when
	// Wikidata pins a venue rather than the city. Empty when the pin already
	// named the searched place.
	Spots []string
	// KM is the great-circle distance between the two places, zero when either
	// side has no coordinates.
	KM float64
}

// Doubles returns the places a named place has stood in for on screen, the
// place playing someone else. Passing reverse flips the question to which
// places have stood in for it.
//
// Both directions read the same two Wikidata properties, filming location and
// narrative location, and report only the disagreements. A film shot where it
// is set contributes nothing, and neither does a pair where one place holds the
// other: Toronto does not play Canada, and Brooklyn does not play New York.
//
// Wikidata never says which setting a shoot stood in for, so a film set in New
// York and Sicily and shot in Sicily would otherwise claim Sicily played New
// York. Each pairing must also pass the film's own evidence: the shooting place
// must not be playing one of the film's settings itself, and the film's
// settings must all lie in one region, so the shoot can only have played that.
func (c *HTTPClient) Doubles(ctx context.Context, place string, reverse bool) ([]Stand, error) {
	place = strings.TrimSpace(place)
	if place == "" {
		return nil, nil
	}
	ids, err := c.searchEntities(ctx, place)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if ids, err = c.samePlace(ctx, ids); err != nil {
		return nil, err
	}
	type ancestry struct {
		// ids are the places that hold a candidate.
		ids map[string]bool
		// err is the lookup error, nil on success.
		err error
	}
	ancCh := make(chan ancestry, 1)
	go func() {
		held, err := c.holders(ctx, ids)
		ancCh <- ancestry{ids: held, err: err}
	}()
	rows, err := c.query(ctx, doublesQuery(ids, reverse))
	anc := <-ancCh
	if err != nil {
		return nil, err
	}
	if anc.err != nil {
		return nil, anc.err
	}
	ev, err := c.evidence(ctx, rows)
	if err != nil {
		return nil, err
	}
	drop := ev.inside(rows.farIDs(reverse), ids)
	for _, id := range ids {
		drop[id] = true
	}
	for id := range anc.ids {
		drop[id] = true
	}
	return rows.genuine(ev).stands(place, reverse, drop), nil
}

// samePlace returns the best known of the given places, by how many wikis
// cover it, and those among the rest that hold it, sit inside it, or lie
// within sameCityKM of it. A name alone would answer for Venice, Italy with
// films shot in Venice, Los Angeles.
func (c *HTTPClient) samePlace(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) < 2 {
		return ids, nil
	}
	rows, err := c.query(ctx, `SELECT ?x ?links ?coord ?holder WHERE {
  VALUES ?x { `+entityValues(ids)+` }
  ?x wikibase:sitelinks ?links .
  OPTIONAL { ?x wdt:P625 ?coord . }
  OPTIONAL { ?x wdt:P131+ ?holder . VALUES ?holder { `+entityValues(ids)+` } }
}`)
	if err != nil {
		return nil, fmt.Errorf("place lookup failed: %w", err)
	}
	coords, held := make(map[string]string), make(map[[2]string]bool)
	best, most := "", -1
	for _, row := range rows.Results.Bindings {
		id := entityID(row["x"].Value)
		coords[id] = row["coord"].Value
		held[[2]string{id, entityID(row["holder"].Value)}] = true
		if links, err := strconv.Atoi(row["links"].Value); err == nil && links > most && coords[id] != "" {
			best, most = id, links
		}
	}
	if best == "" {
		return ids, nil
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		km := haversine(coords[best], coords[id])
		near := km > 0 && km < sameCityKM
		return id != best && !near && !held[[2]string{id, best}] && !held[[2]string{best, id}]
	}), nil
}

// holders returns the ids of every place that administratively holds any of
// the given places, such as the state and country around a city.
func (c *HTTPClient) holders(ctx context.Context, ids []string) (map[string]bool, error) {
	rows, err := c.query(ctx, `SELECT DISTINCT ?anc WHERE {
  VALUES ?t { `+entityValues(ids)+` }
  ?t (wdt:P131|wdt:P17)+ ?anc .
}`)
	if err != nil {
		return nil, fmt.Errorf("holder lookup failed: %w", err)
	}
	held := make(map[string]bool, len(rows.Results.Bindings))
	for _, row := range rows.Results.Bindings {
		if id := entityID(row["anc"].Value); id != "" {
			held[id] = true
		}
	}
	return held, nil
}

// evidenceBatch caps the item ids in one evidence query, which keeps the GET
// request well inside URL length limits.
const evidenceBatch = 150

// sameCityKM is how near a place must be to the best known one of its name to
// count as the same place.
const sameCityKM = 30

// playedItselfKM is how near a setting must be to the shooting place for the
// shoot to count as that setting playing itself. It is wider than the 30 km
// asked of pairs read by hand, since nobody has yet ruled out two names for one
// area.
const playedItselfKM = 50

// regionKM is how far apart a film's settings may lie and still count as one
// region, such as New York City and the New Jersey shore.
const regionKM = 200

// setting is one narrative location a film records.
type setting struct {
	// id is the place's item id.
	id string
	// coord is the place's WKT point, empty when Wikidata has none.
	coord string
}

// evidence holds what a pairing is checked against: every setting each film
// records, and the parent places of every place involved.
type evidence struct {
	// settings maps a film's item id to all of its settings.
	settings map[string][]setting
	// admin maps a place's item id to the places that administratively hold it.
	admin map[string]map[string]bool
	// country maps a place's item id to its countries.
	country map[string]map[string]bool
}

// evidence gathers the settings of every film in rows and the parents of every
// place they name.
func (c *HTTPClient) evidence(ctx context.Context, rows sparqlResponse) (evidence, error) {
	ev := evidence{
		settings: make(map[string][]setting),
		admin:    make(map[string]map[string]bool),
		country:  make(map[string]map[string]bool),
	}
	films := rows.ids("film")
	for start := 0; start < len(films); start += evidenceBatch {
		batch := films[start:min(start+evidenceBatch, len(films))]
		got, err := c.query(ctx, `SELECT ?film ?set ?coord WHERE {
  VALUES ?film { `+entityValues(batch)+` }
  ?film wdt:P840 ?set .
  OPTIONAL { ?set wdt:P625 ?coord . }
}`)
		if err != nil {
			return ev, fmt.Errorf("setting lookup failed: %w", err)
		}
		seen := make(map[string]bool)
		for _, row := range got.Results.Bindings {
			film, id := entityID(row["film"].Value), entityID(row["set"].Value)
			if film == "" || id == "" || seen[film+"|"+id] {
				continue
			}
			seen[film+"|"+id] = true
			ev.settings[film] = append(ev.settings[film], setting{id: id, coord: row["coord"].Value})
		}
	}
	places := rows.ids("shot", "set")
	for _, list := range ev.settings {
		for _, st := range list {
			places = append(places, st.id)
		}
	}
	places = distinct(places)
	for start := 0; start < len(places); start += evidenceBatch {
		batch := places[start:min(start+evidenceBatch, len(places))]
		got, err := c.query(ctx, `SELECT ?x ?anc ?kind WHERE {
  VALUES ?x { `+entityValues(batch)+` }
  { ?x wdt:P131+ ?anc . BIND("admin" AS ?kind) }
  UNION
  { ?x wdt:P17 ?anc . BIND("country" AS ?kind) }
}`)
		if err != nil {
			return ev, fmt.Errorf("containment lookup failed: %w", err)
		}
		for _, row := range got.Results.Bindings {
			x, anc := entityID(row["x"].Value), entityID(row["anc"].Value)
			if x == "" || anc == "" || x == anc {
				continue
			}
			into := ev.admin
			if row["kind"].Value == "country" {
				into = ev.country
			}
			if into[x] == nil {
				into[x] = make(map[string]bool)
			}
			into[x][anc] = true
		}
	}
	return ev, nil
}

// inside returns the ids among places that sit inside any target place, such
// as a borough inside its city.
func (e evidence) inside(places, targets []string) map[string]bool {
	out := make(map[string]bool)
	for _, id := range places {
		for _, target := range targets {
			if e.admin[id][target] {
				out[id] = true
			}
		}
	}
	return out
}

// holds reports whether place a holds place b, administratively or as its
// country.
func (e evidence) holds(a, b string) bool {
	return e.admin[b][a] || e.country[b][a]
}

// playsItself reports whether one of the film's own settings explains a shoot
// at shot: the shooting place is a setting, sits inside one, holds one, or lies
// within playedItselfKM of one.
func (e evidence) playsItself(film, shot, shotCoord string) bool {
	for _, st := range e.settings[film] {
		if st.id == shot || e.admin[shot][st.id] || e.admin[st.id][shot] {
			return true
		}
		if km := haversine(shotCoord, st.coord); km > 0 && km < playedItselfKM {
			return true
		}
	}
	return false
}

// standsFor reports whether a film's shoot elsewhere can only have stood in
// for set: every specific setting the film records lies within regionKM of set.
// Broad settings, such as a country holding another of the film's settings,
// are left out first. Wikidata never says which setting a shoot played, so a
// film set in New York, Los Angeles, and Tokyo cannot say which one a shoot in
// Toronto stood in for, and it is left out rather than guessed.
func (e evidence) standsFor(film, set string) bool {
	all := e.settings[film]
	var claimed setting
	specific := make([]setting, 0, len(all))
	for _, st := range all {
		if st.id == set {
			claimed = st
		}
		broad := false
		for _, other := range all {
			if other.id != st.id && e.holds(st.id, other.id) {
				broad = true
				break
			}
		}
		if !broad {
			specific = append(specific, st)
		}
	}
	if claimed.id == "" {
		return false
	}
	for _, st := range specific {
		if st.id == set {
			continue
		}
		if km := haversine(claimed.coord, st.coord); km == 0 || km > regionKM {
			return false
		}
	}
	return true
}

// genuine keeps the rows that pass the film's own evidence: the shoot is not
// one of the film's settings playing itself, and the setting is the only one
// the shoot can have stood in for.
func (r sparqlResponse) genuine(ev evidence) sparqlResponse {
	var out sparqlResponse
	for _, row := range r.Results.Bindings {
		film := entityID(row["film"].Value)
		shot, set := entityID(row["shot"].Value), entityID(row["set"].Value)
		shotCoord := row["shotCoord"].Value
		if ev.playsItself(film, shot, shotCoord) || !ev.standsFor(film, set) {
			continue
		}
		out.Results.Bindings = append(out.Results.Bindings, row)
	}
	return out
}

// ids returns the distinct item ids found under any of the given keys.
func (r sparqlResponse) ids(keys ...string) []string {
	out := make([]string, 0)
	for _, row := range r.Results.Bindings {
		for _, key := range keys {
			if id := entityID(row[key].Value); id != "" {
				out = append(out, id)
			}
		}
	}
	return distinct(out)
}

// distinct returns the ids sorted with duplicates removed.
func distinct(ids []string) []string {
	sort.Strings(ids)
	return slices.Compact(ids)
}

// entityValues renders item ids as a SPARQL VALUES body, such as "wd:Q1 wd:Q2".
func entityValues(ids []string) string {
	values := make([]string, 0, len(ids))
	for _, id := range ids {
		values = append(values, "wd:"+id)
	}
	return strings.Join(values, " ")
}

// entityID returns the item id at the end of a Wikidata entity URI, such as
// Q172 from http://www.wikidata.org/entity/Q172.
func entityID(uri string) string {
	return uri[strings.LastIndex(uri, "/")+1:]
}

// farIDs returns the distinct item ids on the far side of the rows: the
// setting by default, or the filming place when reverse is set.
func (r sparqlResponse) farIDs(reverse bool) []string {
	if reverse {
		return r.ids("shot")
	}
	return r.ids("set")
}

// query runs one SPARQL request and returns the decoded result set.
func (c *HTTPClient) query(ctx context.Context, sparql string) (sparqlResponse, error) {
	var out sparqlResponse
	q := url.Values{"query": {sparql}, "format": {"json"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return out, fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", "application/sparql-results+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return out, fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return out, nil
}

// doublesQuery builds the SPARQL text for stand-in pairs involving any
// candidate place. The place is bound on the filming side by default and on
// the setting side when reverse is set.
//
// P131* walks the administrative tree so a pin on a studio lot still answers
// for the city it sits in. Only the far side is required to differ, which is
// what keeps a film shot where it is set out of the results.
//
// The bound side is written before the film pattern on purpose. Leading with
// the film pattern makes the planner walk every film holding both properties
// and test each one, which times out on a place as busy as New York. Starting
// from the handful of matching places instead answers in a few seconds.
func doublesQuery(ids []string, reverse bool) string {
	bind, limit := `?shot wdt:P131* ?target .`, maxDoublesRows
	if reverse {
		bind, limit = `?set wdt:P131* ?target .`, maxReverseRows
	}
	return `SELECT ?film ?shot ?set ?filmLabel ?imdb ?date ?links ?shotLabel ?setLabel ?shotCoord ?setCoord WHERE {
  VALUES ?target { ` + entityValues(ids) + ` }
  ` + bind + `
  ?film wdt:P915 ?shot ; wdt:P840 ?set ; wdt:P345 ?imdb ; wikibase:sitelinks ?links .
  FILTER(?shot != ?set)
  OPTIONAL { ?film wdt:P577 ?date . }
  OPTIONAL { ?shot wdt:P625 ?shotCoord . }
  OPTIONAL { ?set wdt:P625 ?setCoord . }
  SERVICE wikibase:label {
    bd:serviceParam wikibase:language "` + labelLanguages + `" .
    ?film rdfs:label ?filmLabel .
    ?shot rdfs:label ?shotLabel .
    ?set rdfs:label ?setLabel .
  }
}
ORDER BY DESC(?links)
LIMIT ` + strconv.Itoa(limit)
}

// stands folds stand-in rows into one entry per far-side place, ordered by how
// many films made the swap.
//
// Grouping is by the far side alone, with anchor standing in for the near side.
// Wikidata pins filming at whatever granularity an editor chose, so a single
// film shot across seven Prague venues arrives as seven rows naming Strahov
// Library, Wenceslas Square, and the rest. Keying on both sides would file each
// venue as its own pairing and report one film seven times. The venue labels are
// kept as Spots, since they are the interesting part once the count is right.
//
// Rows whose far-side item id is in drop are skipped: the searched place
// itself, the places that hold it, and the places inside it.
func (r sparqlResponse) stands(anchor string, reverse bool, drop map[string]bool) []Stand {
	group := map[string]*Stand{}
	seen := map[string]bool{}
	spots := map[string]map[string]bool{}
	for _, row := range r.Results.Bindings {
		shot, played := row["shotLabel"].Value, row["setLabel"].Value
		imdbID, title := titleID(row["imdb"].Value), row["filmLabel"].Value
		if imdbID == "" || shot == played || noName(shot) || noName(played) || noName(title) ||
			adultTitles()[imdbID] {
			continue
		}
		far, near, farKey := played, shot, "set"
		if reverse {
			far, near, farKey = shot, played, "shot"
		}
		if drop[entityID(row[farKey].Value)] {
			continue
		}
		if spots[far] == nil {
			spots[far] = map[string]bool{}
		}
		if !strings.EqualFold(near, anchor) {
			spots[far][near] = true
		}
		if seen[far+"|"+imdbID] {
			continue
		}
		seen[far+"|"+imdbID] = true
		s := group[far]
		if s == nil {
			s = &Stand{Shot: anchor, Played: far,
				KM: haversine(row["shotCoord"].Value, row["setCoord"].Value)}
			if reverse {
				s.Shot, s.Played = far, anchor
			}
			group[far] = s
		}
		year := 0
		if date := row["date"].Value; len(date) >= 4 {
			if y, err := strconv.Atoi(date[:4]); err == nil {
				year = y
			}
		}
		s.Films = append(s.Films, Film{Title: title, Year: year, IMDBID: imdbID, Place: shot})
	}
	out := make([]Stand, 0, len(group))
	for far, s := range group {
		for spot := range spots[far] {
			s.Spots = append(s.Spots, spot)
		}
		sort.Strings(s.Spots)
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Films) != len(out[j].Films) {
			return len(out[i].Films) > len(out[j].Films)
		}
		return out[i].Played < out[j].Played
	})
	return out
}
