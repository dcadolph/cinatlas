package wikidata

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// AtlasRefreshEvery is how often the atlas pulls a fresh copy of every
// filming location. Wikidata changes slowly, and a pull costs about twenty
// seconds of query time.
const AtlasRefreshEvery = 24 * time.Hour

// atlasMaxFilms caps the films one place answers, most famous first.
const atlasMaxFilms = 500

// atlasPullTimeout bounds one bulk pull. The largest takes about fifteen
// seconds.
const atlasPullTimeout = 2 * time.Minute

// entityPrefix starts every Wikidata item URI in query results.
const entityPrefix = "http://www.wikidata.org/entity/"

// atlasFilmsQuery pulls every film with a recorded filming location and an
// IMDB id: one row per film and spot, with labels and fame.
const atlasFilmsQuery = `SELECT ?film ?filmLabel ?imdb ?links ?spot ?spotLabel WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wikibase:sitelinks ?links .
  SERVICE wikibase:label { bd:serviceParam wikibase:language "` + labelLanguages + `" . }
}`

// atlasDatesQuery pulls each such film's earliest release date.
const atlasDatesQuery = `SELECT ?film (MIN(?released) AS ?date) WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wdt:P577 ?released .
}
GROUP BY ?film`

// atlasSeriesQuery pulls the series of every television episode with a
// recorded filming location, so an episode counts as its series.
const atlasSeriesQuery = `SELECT ?film ?seriesLabel ?seriesImdb ?seriesLinks ?seriesStart WHERE {
  ?film wdt:P915 ?spot ; wdt:P31 wd:Q21191270 ; wdt:P179 ?series .
  ?series wdt:P345 ?seriesImdb ; wikibase:sitelinks ?seriesLinks .
  OPTIONAL { ?series wdt:P580 ?seriesStart . }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "` + labelLanguages + `" . }
}`

// atlasAncestryQuery pulls every place each filming spot lies within: the
// spot itself, each place up its chain of administrative parents, and its
// country.
const atlasAncestryQuery = `SELECT DISTINCT ?spot ?anc WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  { ?spot wdt:P131* ?anc . } UNION { ?spot wdt:P17 ?anc . }
}`

// Atlas answers which films were shot at a place from its own copy of every
// filming location on Wikidata, held in memory, saved to disk, and refreshed
// daily. Asking Wikidata live meant walking every street and building inside
// a place on each request: 15 to 40 seconds for a city, and a whole country
// such as the United States timed out. Until a copy loads, it asks live.
type Atlas struct {
	// client resolves place names to Wikidata items and runs the pulls.
	client *HTTPClient
	// pull performs the bulk queries, with a longer timeout than lookups.
	pull *http.Client
	// live answers while no copy is loaded.
	live PlaceSearcher
	// path is the saved copy, empty to keep none.
	path string

	// mu guards data.
	mu sync.RWMutex
	// data is the loaded copy, nil until one loads.
	data *atlasData
}

// AtlasOption configures an Atlas.
type AtlasOption func(*Atlas)

// WithAtlasFile saves and loads the copy at path.
func WithAtlasFile(path string) AtlasOption {
	return func(a *Atlas) { a.path = path }
}

// WithAtlasPullClient overrides the HTTP client for bulk pulls, mainly for
// tests.
func WithAtlasPullClient(h *http.Client) AtlasOption {
	return func(a *Atlas) { a.pull = h }
}

// NewAtlas returns an Atlas that resolves names and asks live through client
// until it holds a copy.
func NewAtlas(client *HTTPClient, opts ...AtlasOption) *Atlas {
	a := &Atlas{
		client: client,
		pull:   &http.Client{Timeout: atlasPullTimeout},
		live:   client,
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// atlasData is one copy of every filming location: the saved form, plus the
// place index built from it on load.
type atlasData struct {
	// Built is when the copy was pulled.
	Built time.Time `json:"built"`
	// Films lists every title, most famous first.
	Films []atlasFilm `json:"films"`
	// Spots lists every filming spot, indexed by atlasFilm.Spots.
	Spots []atlasSpot `json:"spots"`

	// places maps a Wikidata item id to the titles filmed within it, most
	// famous first, each with the first of its spots inside.
	places map[string][]atlasHit
	// spotFilms counts the titles filmed at each spot, by spot index.
	spotFilms []int
}

// atlasFilm is one title in the copy.
type atlasFilm struct {
	// Title is the film's label, or its series' for an episode.
	Title string `json:"t"`
	// Year is the earliest release year, zero when unknown.
	Year int `json:"y,omitempty"`
	// IMDBID is the IMDB title id, the series' for an episode.
	IMDBID string `json:"i"`
	// Spots indexes the title's filming spots in atlasData.Spots.
	Spots []int32 `json:"s"`
}

// atlasSpot is one filming spot in the copy.
type atlasSpot struct {
	// Label is the spot's readable name, empty when it has none.
	Label string `json:"l,omitempty"`
	// Within lists the item ids of every place the spot lies within,
	// itself included.
	Within []string `json:"w"`
}

// atlasHit is one title filmed within a place: the title and the first of
// its spots inside that place, as indexes into atlasData.
type atlasHit struct {
	// film indexes atlasData.Films.
	film int32
	// spot indexes atlasData.Spots.
	spot int32
}

// index builds the place index and the per-spot title counts from the films
// and spots.
func (d *atlasData) index() {
	d.places = map[string][]atlasHit{}
	d.spotFilms = make([]int, len(d.Spots))
	for fi, film := range d.Films {
		for _, si := range film.Spots {
			if int(si) >= len(d.Spots) {
				continue
			}
			d.spotFilms[si]++
			for _, place := range d.Spots[si].Within {
				hits := d.places[place]
				if n := len(hits); n > 0 && hits[n-1].film == int32(fi) {
					continue
				}
				d.places[place] = append(hits, atlasHit{film: int32(fi), spot: si})
			}
		}
	}
}

// filmsAt answers the titles filmed within any of the given places, most
// famous first, at most atlasMaxFilms.
func (d *atlasData) filmsAt(ids []string) []Film {
	seen := map[int32]bool{}
	var hits []atlasHit
	for _, id := range ids {
		for _, hit := range d.places[id] {
			if !seen[hit.film] {
				seen[hit.film] = true
				hits = append(hits, hit)
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].film < hits[j].film })
	hits = hits[:min(len(hits), atlasMaxFilms)]
	films := make([]Film, 0, len(hits))
	for _, hit := range hits {
		f := d.Films[hit.film]
		films = append(films, Film{
			Title: f.Title, Year: f.Year, IMDBID: f.IMDBID, Place: d.Spots[hit.spot].Label,
		})
	}
	return films
}

// FilmsAt returns the films shot at the named place, most famous first. The
// name resolves to Wikidata items as the live lookup does, and the copy
// answers which titles were filmed within any of them.
func (a *Atlas) FilmsAt(ctx context.Context, place string) ([]Film, error) {
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	if data == nil {
		return a.live.FilmsAt(ctx, place)
	}
	place = strings.TrimSpace(place)
	if place == "" {
		return nil, nil
	}
	ids, err := a.client.searchEntities(ctx, place)
	if err != nil {
		return nil, err
	}
	return data.filmsAt(ids), nil
}

// Built returns when the loaded copy was pulled, or the zero time when none
// is loaded.
func (a *Atlas) Built() time.Time {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.data == nil {
		return time.Time{}
	}
	return a.data.Built
}

// Load reads the saved copy, if there is one. A missing file is not an error.
func (a *Atlas) Load() error {
	if a.path == "" {
		return nil
	}
	f, err := os.Open(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open atlas: %w", err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("read atlas: %w", err)
	}
	var data atlasData
	if err := json.NewDecoder(zr).Decode(&data); err != nil {
		return fmt.Errorf("decode atlas: %w", err)
	}
	data.index()
	a.swap(&data)
	return nil
}

// swap installs a copy.
func (a *Atlas) swap(data *atlasData) {
	a.mu.Lock()
	a.data = data
	a.mu.Unlock()
}

// Refresh pulls a fresh copy, installs it, and saves it. On any failure the
// copy already loaded stays in use.
func (a *Atlas) Refresh(ctx context.Context) error {
	var (
		wg                                    sync.WaitGroup
		films, dates, series, ancestry        sparqlResponse
		filmsErr, datesErr, seriesErr, ancErr error
	)
	run := func(query string, out *sparqlResponse, errOut *error) {
		defer wg.Done()
		*errOut = a.query(ctx, query, out)
	}
	wg.Add(4)
	go run(atlasFilmsQuery, &films, &filmsErr)
	go run(atlasDatesQuery, &dates, &datesErr)
	go run(atlasSeriesQuery, &series, &seriesErr)
	go run(atlasAncestryQuery, &ancestry, &ancErr)
	wg.Wait()
	if err := errors.Join(filmsErr, datesErr, seriesErr, ancErr); err != nil {
		return err
	}
	data := assembleAtlas(time.Now().UTC(), films, dates, series, ancestry)
	if len(data.Films) == 0 {
		return fmt.Errorf("%w: atlas pull found no films", ErrRequest)
	}
	data.index()
	a.swap(data)
	return a.save(data)
}

// Run pulls a fresh copy when none is loaded or the loaded one is older than
// every, then pulls again every interval until ctx ends. Call Load first to
// start from the saved copy. Failures are logged, and the copy already loaded
// stays in use.
func (a *Atlas) Run(ctx context.Context, every time.Duration) {
	log := logutil.FromContext(ctx)
	refresh := func() {
		start := time.Now()
		if err := a.Refresh(ctx); err != nil {
			log.Error("atlas refresh failed", "err", err)
			return
		}
		a.mu.RLock()
		films, spots := len(a.data.Films), len(a.data.Spots)
		a.mu.RUnlock()
		log.Info("atlas refreshed", "films", films, "spots", spots,
			"took", time.Since(start).Round(time.Millisecond))
	}
	if built := a.Built(); built.IsZero() || time.Since(built) >= every {
		refresh()
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}

// save writes the copy beside its final path and renames it into place, so
// a crash mid-write never leaves a broken file.
func (a *Atlas) save(data *atlasData) error {
	if a.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o755); err != nil {
		return fmt.Errorf("save atlas: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(a.path), ".atlas-*")
	if err != nil {
		return fmt.Errorf("save atlas: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	zw := gzip.NewWriter(tmp)
	if err := json.NewEncoder(zw).Encode(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save atlas: %w", err)
	}
	if err := zw.Close(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save atlas: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save atlas: %w", err)
	}
	if err := os.Rename(tmp.Name(), a.path); err != nil {
		return fmt.Errorf("save atlas: %w", err)
	}
	return nil
}

// query runs one bulk SPARQL query into out.
func (a *Atlas) query(ctx context.Context, query string, out *sparqlResponse) error {
	form := url.Values{"query": {query}, "format": {"json"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.client.endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/sparql-results+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := a.pull.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return nil
}

// itemID returns the item id at the end of a Wikidata entity URI, such as
// Q90, or the value unchanged when it is not one.
func itemID(uri string) string {
	return strings.TrimPrefix(uri, entityPrefix)
}

// atlasEntry gathers one title while a copy is assembled.
type atlasEntry struct {
	// film is the title as it will be saved, spots aside.
	film atlasFilm
	// links is the title's sitelink count, which stands in for fame.
	links int
	// spots holds the title's spot item ids in first-seen order.
	spots []string
	// has marks the spot ids already in spots.
	has map[string]bool
}

// assembleAtlas joins the four pulls into one copy. An episode counts as its
// series, under the series' name, fame, and first year. Titles are ordered
// by fame, then newest first, then by name.
func assembleAtlas(built time.Time, films, dates, series, ancestry sparqlResponse) *atlasData {
	released := map[string]int{}
	for _, row := range dates.Results.Bindings {
		if year := yearOf(row["date"].Value); year != 0 {
			released[itemID(row["film"].Value)] = year
		}
	}
	seriesOf := map[string]map[string]sparqlValue{}
	for _, row := range series.Results.Bindings {
		if row["seriesImdb"].Value != "" && row["seriesLabel"].Value != "" {
			seriesOf[itemID(row["film"].Value)] = row
		}
	}
	within := map[string][]string{}
	for _, row := range ancestry.Results.Bindings {
		spot := itemID(row["spot"].Value)
		within[spot] = append(within[spot], itemID(row["anc"].Value))
	}

	byIMDB := map[string]*atlasEntry{}
	var entries []*atlasEntry
	spotLabels := map[string]string{}
	for _, row := range films.Results.Bindings {
		film := itemID(row["film"].Value)
		imdbID, title := row["imdb"].Value, row["filmLabel"].Value
		links, _ := strconv.Atoi(row["links"].Value)
		year := released[film]
		if s, ok := seriesOf[film]; ok {
			imdbID, title = s["seriesImdb"].Value, s["seriesLabel"].Value
			links, _ = strconv.Atoi(s["seriesLinks"].Value)
			year = yearOf(s["seriesStart"].Value)
		}
		if imdbID == "" || title == "" || bareID(title) {
			continue
		}
		spot := itemID(row["spot"].Value)
		if _, ok := spotLabels[spot]; !ok {
			spotLabels[spot] = readableLabel(row["spotLabel"].Value)
		}
		e, ok := byIMDB[imdbID]
		if !ok {
			e = &atlasEntry{film: atlasFilm{Title: title, Year: year, IMDBID: imdbID},
				links: links, has: map[string]bool{}}
			byIMDB[imdbID] = e
			entries = append(entries, e)
		}
		if year != 0 && (e.film.Year == 0 || year < e.film.Year) {
			e.film.Year = year
		}
		if !e.has[spot] {
			e.has[spot] = true
			e.spots = append(e.spots, spot)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.links != b.links {
			return a.links > b.links
		}
		if a.film.Year != b.film.Year {
			return a.film.Year > b.film.Year
		}
		return a.film.Title < b.film.Title
	})

	data := &atlasData{Built: built, Films: make([]atlasFilm, 0, len(entries))}
	spotAt := map[string]int32{}
	for _, e := range entries {
		film := e.film
		for _, spot := range e.spots {
			si, ok := spotAt[spot]
			if !ok {
				si = int32(len(data.Spots))
				spotAt[spot] = si
				data.Spots = append(data.Spots, atlasSpot{
					Label: spotLabels[spot], Within: spotWithin(spot, within[spot]),
				})
			}
			film.Spots = append(film.Spots, si)
		}
		data.Films = append(data.Films, film)
	}
	return data
}

// spotWithin returns the places a spot lies within, itself always first and
// none twice.
func spotWithin(spot string, places []string) []string {
	out := []string{spot}
	for _, p := range places {
		if p != spot && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// yearOf reads the year from the front of a date such as 1995-12-15, or
// returns zero.
func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return year
}
