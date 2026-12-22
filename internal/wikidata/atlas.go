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
//
// It is three days, not one, while a refresh needs more memory than the
// host has: each one stalls the site until it ends.
const AtlasRefreshEvery = 72 * time.Hour

// Retry waits after a failed pull. With no copy loaded, place pages fall back
// to slow live answers, so the atlas retries soon and backs off to a cap.
// With a copy loaded, a failed pull only means a staler copy, so it waits
// longer.
const (
	// atlasRetryFirst is the first wait after a failure with no copy.
	atlasRetryFirst = 2 * time.Minute
	// atlasRetryMax caps the doubling wait with no copy.
	atlasRetryMax = 30 * time.Minute
	// atlasRetryLoaded is the wait after a failure with a copy loaded.
	atlasRetryLoaded = time.Hour
)

// atlasPullTimeout bounds one bulk pull. The largest takes about eight
// seconds. Wikidata itself stops any query at sixty.
const atlasPullTimeout = 2 * time.Minute

// entityPrefix starts every Wikidata item URI in query results.
const entityPrefix = "http://www.wikidata.org/entity/"

// atlasFilmsQuery pulls every film with a recorded filming location and an
// IMDB id: one row per film and spot, with fame. Labels come from their own
// pulls: asking for them here ran the label service once per row, which took
// over half a minute and passed Wikidata's sixty second limit on slower
// hosts.
const atlasFilmsQuery = `SELECT ?film ?imdb ?links ?spot WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wikibase:sitelinks ?links .
}`

// atlasFilmLabelsQuery pulls the label of each film in atlasFilmsQuery, once
// per film.
const atlasFilmLabelsQuery = `SELECT ?film ?filmLabel WHERE {
  { SELECT DISTINCT ?film WHERE { ?film wdt:P915 ?spot ; wdt:P345 ?imdb . } }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "` + labelLanguages + `" . }
}`

// atlasSpotLabelsQuery pulls the label of each spot in atlasFilmsQuery, once
// per spot.
const atlasSpotLabelsQuery = `SELECT ?spot ?spotLabel WHERE {
  { SELECT DISTINCT ?spot WHERE { ?film wdt:P915 ?spot ; wdt:P345 ?imdb . } }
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

// atlasSettingsQuery pulls the story settings of every title with a recorded
// filming location, so a filming place that is only where the story is set
// can be caught.
const atlasSettingsQuery = `SELECT ?film ?set WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wdt:P840 ?set .
}`

// atlasSettingAncestryQuery pulls every place each story setting lies within,
// the setting itself included, so a filming place that contains the setting
// is caught too.
const atlasSettingAncestryQuery = `SELECT DISTINCT ?set ?anc WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wdt:P840 ?set .
  { ?set wdt:P131* ?anc . } UNION { ?set wdt:P17 ?anc . }
}`

// atlasArticlesQuery pulls the English Wikipedia article of every title with a
// recorded filming location, the second source a doubtful place is checked
// against.
const atlasArticlesQuery = `SELECT ?film ?article WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  ?article schema:about ?film ; schema:isPartOf <https://en.wikipedia.org/> .
}`

// atlasSpotArticlesQuery pulls the English Wikipedia article of every filming
// spot, so a check can match the article's links to the spot exactly.
const atlasSpotArticlesQuery = `SELECT DISTINCT ?spot ?article WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  ?article schema:about ?spot ; schema:isPartOf <https://en.wikipedia.org/> .
}`

// atlasAnimatedQuery pulls every animated title with a recorded filming
// location. Nothing in an animated title is shot on location.
const atlasAnimatedQuery = `SELECT DISTINCT ?film WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  VALUES ?kind { wd:Q202866 wd:Q29168811 wd:Q581714 wd:Q117467246 }
  { ?film wdt:P31 ?kind . } UNION { ?film wdt:P136 ?kind . }
}`

// atlasNonfictionQuery pulls every documentary title with a recorded filming
// location. A documentary is shot where its subject is, so its places skip
// the set-only check. Mockumentaries and docufiction are fiction and are not
// asked for.
const atlasNonfictionQuery = `SELECT DISTINCT ?film WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  VALUES ?kind { wd:Q93204 wd:Q1760864 wd:Q110593123 wd:Q2670855 wd:Q133731263 wd:Q1800833
    wd:Q116512806 wd:Q1092621 wd:Q1371394 wd:Q31836066 wd:Q133731271 wd:Q116515088 wd:Q133731350
    wd:Q137613441 }
  { ?film wdt:P31 ?kind . } UNION { ?film wdt:P136 ?kind . }
}`

// atlasOwnArticlesQuery pulls every title's articles in its original
// language, on any Wikimedia site, so a title can be checked against its own
// as well as any English one. Only Wikipedia articles are kept.
const atlasOwnArticlesQuery = `SELECT ?film ?article WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wdt:P364 ?lang .
  ?lang wdt:P424 ?code .
  ?article schema:about ?film ; schema:inLanguage ?code .
}`

// setDropsLive reports whether the set-only and animated drops reach the
// atlas. They wait on a sample check of the pairs they drop. Until it passes
// they are decided and logged, and every such place stays.
const setDropsLive = false

// atlasRules is the version of the rules a copy was built under. A saved copy
// built under older rules is pulled again at once. It is held at the hosted
// copy's version, zero, while a refresh needs more memory than the host has.
const atlasRules = 0

// Reasons a filming place is left out of the atlas.
const (
	// DropSet marks a place that is only where the story is set: it is the
	// setting or contains it, and no source says the title was shot there.
	DropSet = "set"
	// DropAnimated marks a place of an animated title that no source confirms.
	DropAnimated = "animated"
	// DropWrong marks a place on the hand-checked list of wrong pairs.
	DropWrong = "wrong"
)

// SetClaim is one filming place that is also the story's setting, or
// contains it, or a place of an animated title, to be checked against the
// title's own article.
type SetClaim struct {
	// Article is the title's Wikipedia article.
	Article string
	// Wiki is the language code of Article's Wikipedia, empty for English.
	Wiki string
	// Place is the place's own English Wikipedia article, empty when none.
	Place string
	// Label is the place's name.
	Label string
}

// SetVerdict is what a title's article says about one SetClaim.
type SetVerdict struct {
	// Known reports whether the article was read.
	Known bool
	// Backed reports whether the article says the title was shot there.
	Backed bool
	// Named lists the English article titles of the places the article puts
	// the shoot at, so a place inside the claimed one can confirm it.
	Named []string
	// Mentioned lists names and English article titles that can confirm a
	// place but never rule one out.
	Mentioned []string
}

// Backer checks set claims against the titles' articles, returning one
// verdict per claim in order.
type Backer interface {
	Backed(ctx context.Context, claims []SetClaim) ([]SetVerdict, error)
}

// BackerFunc adapts a function to the Backer interface.
type BackerFunc func(ctx context.Context, claims []SetClaim) ([]SetVerdict, error)

// Backed calls the underlying function.
func (f BackerFunc) Backed(ctx context.Context, claims []SetClaim) ([]SetVerdict, error) {
	return f(ctx, claims)
}

// WrongPair is a title and a place known not to go together. The atlas
// leaves out every filming place of the title at or within the place.
type WrongPair struct {
	// IMDBID is the title's IMDB id.
	IMDBID string
	// Place is the place's Wikidata item id.
	Place string
}

// Dropped is one filming place the atlas left out for a title.
type Dropped struct {
	// Label is the place's name.
	Label string
	// Why is the reason, one of DropSet, DropAnimated, or DropWrong.
	Why string
}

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
	// retryFirst, retryMax, and retryLoaded are the waits after a failed
	// pull, fields so tests can shorten them.
	retryFirst, retryMax, retryLoaded time.Duration
	// backer checks doubtful places against articles. Without one, a doubtful
	// place with an article stays in.
	backer Backer
	// wrong maps an IMDB id to the place items its wrong pairs name.
	wrong map[string][]string
	// includes maps a lowercase place name to the items its page takes in
	// besides its own place.
	includes map[string][]string

	// choiceMu guards choicesFor and choices.
	choiceMu sync.Mutex
	// choicesFor is the copy the remembered choices were made against.
	choicesFor *atlasData
	// choices maps a lowercase place name to what it resolved to.
	choices map[string]placeChoice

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

// WithBacker checks each filming place that is also the story's setting
// against the title's article, and leaves out those the article does not back.
func WithBacker(b Backer) AtlasOption {
	return func(a *Atlas) { a.backer = b }
}

// WithWrongPairs leaves out the filming places of each pair.
func WithWrongPairs(pairs []WrongPair) AtlasOption {
	return func(a *Atlas) {
		a.wrong = map[string][]string{}
		for _, p := range pairs {
			a.wrong[p.IMDBID] = append(a.wrong[p.IMDBID], p.Place)
		}
	}
}

// NewAtlas returns an Atlas that resolves names and asks live through client
// until it holds a copy.
func NewAtlas(client *HTTPClient, opts ...AtlasOption) *Atlas {
	a := &Atlas{
		client: client,
		pull:   &http.Client{Timeout: atlasPullTimeout},
		live:   client,

		retryFirst:  atlasRetryFirst,
		retryMax:    atlasRetryMax,
		retryLoaded: atlasRetryLoaded,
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
	// Rules is the atlasRules version the copy was built under.
	Rules int `json:"rules"`
	// Dropped lists the filming places left out, and why.
	Dropped []atlasDrop `json:"dropped"`

	// places maps a Wikidata item id to the titles filmed within it, most
	// famous first, each with the first of its spots inside.
	places map[string][]atlasHit
	// spotFilms counts the titles filmed at each spot, by spot index.
	spotFilms []int
	// droppedAt maps a Wikidata item id to the drops within it, as indexes
	// into Dropped.
	droppedAt map[string][]int
	// droppedFor maps an IMDB id to its drops, as indexes into Dropped.
	droppedFor map[string][]int
}

// atlasDrop is one filming place left out of the copy.
type atlasDrop struct {
	// IMDBID is the title's IMDB id.
	IMDBID string `json:"i"`
	// Spot indexes the place in atlasData.Spots.
	Spot int32 `json:"s"`
	// Why is the reason.
	Why string `json:"w"`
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
	d.droppedAt = map[string][]int{}
	d.droppedFor = map[string][]int{}
	for i, drop := range d.Dropped {
		if int(drop.Spot) >= len(d.Spots) {
			continue
		}
		d.droppedFor[drop.IMDBID] = append(d.droppedFor[drop.IMDBID], i)
		for _, place := range d.Spots[drop.Spot].Within {
			d.droppedAt[place] = append(d.droppedAt[place], i)
		}
	}
}

// filmsAt answers the titles filmed within any of the given places, most
// famous first.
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
// name resolves to one place, as choosePlace picks it, plus the places the
// includes list adds, and the copy answers which titles were filmed within
// any of them.
func (a *Atlas) FilmsAt(ctx context.Context, place string) ([]Film, error) {
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	if data == nil {
		return a.live.FilmsAt(ctx, place)
	}
	if strings.TrimSpace(place) == "" {
		return nil, nil
	}
	choice, err := a.choosePlace(ctx, data, place)
	if err != nil {
		return nil, err
	}
	return data.filmsAt(choice.items), nil
}

// DroppedFor returns the filming places left out for a title, by IMDB id, or
// nothing while no copy is loaded.
func (a *Atlas) DroppedFor(imdbID string) []Dropped {
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	if data == nil {
		return nil
	}
	var out []Dropped
	for _, i := range data.droppedFor[imdbID] {
		drop := data.Dropped[i]
		if label := data.Spots[drop.Spot].Label; label != "" {
			out = append(out, Dropped{Label: label, Why: drop.Why})
		}
	}
	return out
}

// DroppedAt counts, by reason, the titles whose filming places at the named
// place were left out. It counts nothing while no copy is loaded.
func (a *Atlas) DroppedAt(ctx context.Context, place string) (map[string]int, error) {
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	if data == nil {
		return nil, nil
	}
	choice, err := a.choosePlace(ctx, data, place)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	counts := map[string]int{}
	for _, id := range choice.items {
		for _, i := range data.droppedAt[id] {
			drop := data.Dropped[i]
			if key := drop.IMDBID + "|" + drop.Why; !seen[key] {
				seen[key] = true
				counts[drop.Why]++
			}
		}
	}
	return counts, nil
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

// atlasPulls holds the answers to every atlas pull.
type atlasPulls struct {
	films, filmLabels, spotLabels, dates, series, ancestry      sparqlResponse
	settings, settingAncestry, articles, spotArticles, animated sparqlResponse
	nonfiction, ownArticles                                     sparqlResponse
	// ownArticlesFailed reports that ownArticles could not be pulled, so a
	// title may have an own-language article the check never saw.
	ownArticlesFailed bool
}

// Refresh pulls a fresh copy, installs it, and saves it. On any failure the
// copy already loaded stays in use. The pulls run one after another: run
// together they slowed each other toward Wikidata's time limit.
func (a *Atlas) Refresh(ctx context.Context) error {
	var p atlasPulls
	pulls := []struct {
		name     string
		query    string
		out      *sparqlResponse
		optional bool
	}{
		{"films", atlasFilmsQuery, &p.films, false},
		{"film labels", atlasFilmLabelsQuery, &p.filmLabels, false},
		{"spot labels", atlasSpotLabelsQuery, &p.spotLabels, false},
		{"dates", atlasDatesQuery, &p.dates, false},
		{"series", atlasSeriesQuery, &p.series, false},
		{"ancestry", atlasAncestryQuery, &p.ancestry, false},
		{"settings", atlasSettingsQuery, &p.settings, false},
		{"setting ancestry", atlasSettingAncestryQuery, &p.settingAncestry, false},
		{"articles", atlasArticlesQuery, &p.articles, false},
		{"spot articles", atlasSpotArticlesQuery, &p.spotArticles, true},
		{"animated", atlasAnimatedQuery, &p.animated, false},
		{"nonfiction", atlasNonfictionQuery, &p.nonfiction, false},
		{"own articles", atlasOwnArticlesQuery, &p.ownArticles, true},
	}
	log := logutil.FromContext(ctx)
	for _, pull := range pulls {
		err := a.query(ctx, pull.query, pull.out)
		switch {
		case err != nil && pull.optional:
			log.Warn("atlas optional pull failed: checking places by name only", "pull", pull.name, "err", err)
		case err != nil:
			return fmt.Errorf("atlas %s pull: %w", pull.name, err)
		}
		if err != nil && pull.out == &p.ownArticles {
			p.ownArticlesFailed = true
		}
	}
	drops := a.decideDrops(ctx, &p)
	if !setDropsLive {
		log.Info("atlas set and animated drops held", "pairs", len(drops))
		drops = nil
	}
	data := assembleAtlas(time.Now().UTC(), &p, drops, a.wrong)
	if len(data.Films) == 0 {
		return fmt.Errorf("%w: atlas pull found no films", ErrRequest)
	}
	data.index()
	a.swap(data)
	return a.save(data)
}

// Run pulls a fresh copy when none is loaded or the loaded one is older than
// every, then pulls again every interval until ctx ends. Call Load first to
// start from the saved copy. Failures are logged and retried sooner than
// every, and the copy already loaded stays in use.
func (a *Atlas) Run(ctx context.Context, every time.Duration) {
	log := logutil.FromContext(ctx)
	var wait time.Duration
	a.mu.RLock()
	current := a.data != nil && a.data.Rules == atlasRules
	a.mu.RUnlock()
	if built := a.Built(); !built.IsZero() && current {
		wait = max(every-time.Since(built), 0)
	}
	backoff := a.retryFirst
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		start := time.Now()
		err := a.Refresh(ctx)
		switch {
		case err == nil:
			a.mu.RLock()
			films, spots := len(a.data.Films), len(a.data.Spots)
			a.mu.RUnlock()
			log.Info("atlas refreshed", "films", films, "spots", spots,
				"took", time.Since(start).Round(time.Millisecond))
			wait, backoff = every, a.retryFirst
		case ctx.Err() != nil:
			return
		case a.Built().IsZero():
			wait, backoff = backoff, min(backoff*2, a.retryMax)
			log.Error("atlas refresh failed", "err", err, "retry_in", wait)
		default:
			wait = min(a.retryLoaded, every)
			log.Error("atlas refresh failed", "err", err, "retry_in", wait)
		}
		timer.Reset(wait)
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

// assembleAtlas joins the pulls into one copy. An episode counts as its
// series, under the series' name, fame, and first year. Titles are ordered
// by fame, then newest first, then by name. A pair of title item and spot
// item in drops, or a spot at or within a place wrong pairs give for the
// title's IMDB id, is left out and recorded with its reason. A title left
// with no spots is left out.
func assembleAtlas(built time.Time, p *atlasPulls, drops map[string]string, wrong map[string][]string) *atlasData {
	filmLabels := labelsOf(p.filmLabels, "film", "filmLabel")
	spotLabels := labelsOf(p.spotLabels, "spot", "spotLabel")
	released := map[string]int{}
	for _, row := range p.dates.Results.Bindings {
		if year := yearOf(row["date"].Value); year != 0 {
			released[itemID(row["film"].Value)] = year
		}
	}
	seriesOf := map[string]map[string]sparqlValue{}
	for _, row := range p.series.Results.Bindings {
		if row["seriesImdb"].Value != "" && row["seriesLabel"].Value != "" {
			seriesOf[itemID(row["film"].Value)] = row
		}
	}
	within := map[string][]string{}
	for _, row := range p.ancestry.Results.Bindings {
		spot := itemID(row["spot"].Value)
		within[spot] = append(within[spot], itemID(row["anc"].Value))
	}

	type dropped struct {
		// imdbID is the title's IMDB id.
		imdbID string
		// spot is the spot item.
		spot string
		// why is the reason.
		why string
	}
	var left []dropped
	leftSeen := map[string]bool{}
	byIMDB := map[string]*atlasEntry{}
	var entries []*atlasEntry
	for _, row := range p.films.Results.Bindings {
		film := itemID(row["film"].Value)
		imdbID, title := row["imdb"].Value, filmLabels[film]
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
		why := drops[pairKey(film, spot)]
		if why == "" && wrongPlace(spot, within[spot], wrong[imdbID]) {
			why = DropWrong
		}
		if why != "" {
			if key := imdbID + "|" + spot; !leftSeen[key] {
				leftSeen[key] = true
				left = append(left, dropped{imdbID: imdbID, spot: spot, why: why})
			}
			continue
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

	data := &atlasData{Built: built, Rules: atlasRules, Films: make([]atlasFilm, 0, len(entries))}
	spotAt := map[string]int32{}
	spotIndex := func(spot string) int32 {
		si, ok := spotAt[spot]
		if !ok {
			si = int32(len(data.Spots))
			spotAt[spot] = si
			data.Spots = append(data.Spots, atlasSpot{
				Label: readableLabel(spotLabels[spot]), Within: spotWithin(spot, within[spot]),
			})
		}
		return si
	}
	for _, e := range entries {
		film := e.film
		for _, spot := range e.spots {
			film.Spots = append(film.Spots, spotIndex(spot))
		}
		data.Films = append(data.Films, film)
	}
	for _, d := range left {
		data.Dropped = append(data.Dropped, atlasDrop{IMDBID: d.imdbID, Spot: spotIndex(d.spot), Why: d.why})
	}
	return data
}

// wrongPlace reports whether a spot, or a place it lies within, is one of
// the places a title's wrong pairs name.
func wrongPlace(spot string, within, wrong []string) bool {
	for _, place := range wrong {
		if place == spot || slices.Contains(within, place) {
			return true
		}
	}
	return false
}

// labelsOf maps each item id in a label pull to its label.
func labelsOf(r sparqlResponse, item, label string) map[string]string {
	out := make(map[string]string, len(r.Results.Bindings))
	for _, row := range r.Results.Bindings {
		out[itemID(row[item].Value)] = row[label].Value
	}
	return out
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
