// Package wikidata resolves place facts for a film: filming locations (P915),
// narrative settings (P840), production countries (P495), and the English
// Wikipedia article, all through one SPARQL query with coordinates (P625).
package wikidata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/model"
)

// ErrRequest reports a failed or non-success query.
var ErrRequest = errors.New("wikidata: request failed")

// ErrNotSaved reports an atlas that is in use but could not be kept on disk.
var ErrNotSaved = errors.New("wikidata: atlas not saved")

// RefusedError reports a source that asked the client to come back later.
type RefusedError struct {
	// Status is the answer's HTTP status.
	Status int
	// Wait is how long the source asked for.
	Wait time.Duration
}

// Error names the status and the wait.
func (e *RefusedError) Error() string {
	return fmt.Sprintf("status %d: asked to wait %s", e.Status, e.Wait)
}

// ErrLowMemory indicates a refresh stopped because the machine had too little
// memory left.
var ErrLowMemory = errors.New("wikidata: low on memory")

// defaultEndpoint is the Wikidata SPARQL query service.
const defaultEndpoint = "https://query.wikidata.org/sparql"

// defaultEntityEndpoint is the Wikidata entity search API.
const defaultEntityEndpoint = "https://www.wikidata.org/w/api.php"

// defaultCommonsEndpoint is the Wikimedia Commons API, which answers image
// sizes and credits.
const defaultCommonsEndpoint = "https://commons.wikimedia.org/w/api.php"

// maxPlaceCandidates caps how many entity matches a place name fans out to.
const maxPlaceCandidates = 5

// userAgent identifies cinatlas to the query service, which the service asks of clients.
const userAgent = "cinatlas/1.0 (https://cinatlas.com)"

// labelLanguages is the label service language list. Wikidata keeps a name
// that reads the same in every language under mul and drops the English copy,
// so asking for English alone returns a bare item id for many famous films.
const labelLanguages = "en,mul"

// placeLanguages is the list for filming spots. A house or a beach often has a
// name in its own country's language alone, so the languages written in Latin
// letters stand in for a missing English name.
const placeLanguages = labelLanguages + ",fr,de,es,it,ca,nl,pt,cs,pl,sv,da,nb,fi,tr,hu,ro"

// readableLabel returns the label, or "" when it is only a bare item id.
func readableLabel(label string) string {
	if bareID(label) {
		return ""
	}
	return label
}

// bareID reports whether a label is only a Wikidata item id such as Q2201,
// which the label service returns when an item has no label it can use.
func bareID(label string) bool {
	if len(label) < 2 || label[0] != 'Q' {
		return false
	}
	for _, r := range label[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// noName reports whether a label is nothing a page can show: empty, a bare
// item id, or a web address, which the label service returns for a value
// recorded as unknown.
func noName(label string) bool {
	return label == "" || bareID(label) ||
		strings.HasPrefix(label, "http://") || strings.HasPrefix(label, "https://")
}

// Result holds every place fact one film resolves to.
type Result struct {
	// Item is the title's own item id, empty when Wikidata has no fact on it.
	Item string
	// Filming lists filming locations.
	Filming []model.Location
	// SetIn lists narrative settings.
	SetIn []model.Location
	// Countries lists production countries, a coarse fallback.
	Countries []model.Location
	// Mixed reports that the title joins live action with animation, or
	// traces it, so an animated genre does not mean it was never shot.
	Mixed bool
	// ArticleTitle is the English Wikipedia article title, empty when none.
	ArticleTitle string
}

// Resolver answers place facts for an IMDB title id.
type Resolver interface {
	Resolve(ctx context.Context, imdbID string) (*Result, error)
}

// ResolverFunc adapts a function to the Resolver interface.
type ResolverFunc func(ctx context.Context, imdbID string) (*Result, error)

// Resolve calls the underlying function.
func (f ResolverFunc) Resolve(ctx context.Context, imdbID string) (*Result, error) {
	return f(ctx, imdbID)
}

// Film is one film found by a reverse place lookup.
type Film struct {
	// Title is the film label.
	Title string
	// Year is the earliest known publication year, zero when unknown.
	Year int
	// IMDBID is the IMDB title identifier.
	IMDBID string
	// Place is the matched place label.
	Place string
	// Unconfirmed reports that a source leaves it in doubt whether the title
	// was shot at the place.
	Unconfirmed bool
	// Why is the reason for that: DropSet, DropCategory, DropCountry, or
	// DropElsewhere.
	Why string
	// Item is the item id of the place in doubt, empty for a confirmed title.
	Item string
}

// PlaceSearcher finds films shot at a named place.
type PlaceSearcher interface {
	FilmsAt(ctx context.Context, place string) ([]Film, error)
}

// PlaceSearcherFunc adapts a function to the PlaceSearcher interface.
type PlaceSearcherFunc func(ctx context.Context, place string) ([]Film, error)

// FilmsAt calls the underlying function.
func (f PlaceSearcherFunc) FilmsAt(ctx context.Context, place string) ([]Film, error) {
	return f(ctx, place)
}

// Option configures an HTTPClient at construction time.
type Option func(*HTTPClient)

// WithHTTPClient sets the underlying HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *HTTPClient) { c.httpClient = h }
}

// WithEndpoint overrides the SPARQL endpoint, mainly for tests.
func WithEndpoint(endpoint string) Option {
	return func(c *HTTPClient) { c.endpoint = endpoint }
}

// WithCommonsEndpoint overrides the Wikimedia Commons API, mainly for tests.
func WithCommonsEndpoint(endpoint string) Option {
	return func(c *HTTPClient) { c.commonsEndpoint = endpoint }
}

// WithEntityEndpoint overrides the entity search endpoint, mainly for tests.
func WithEntityEndpoint(endpoint string) Option {
	return func(c *HTTPClient) { c.entityEndpoint = endpoint }
}

// HTTPClient queries the Wikidata SPARQL and entity search endpoints.
type HTTPClient struct {
	// endpoint is the SPARQL query URL.
	endpoint string
	// entityEndpoint is the entity search API URL.
	entityEndpoint string
	// commonsEndpoint is the Wikimedia Commons API URL.
	commonsEndpoint string
	// httpClient performs the requests.
	httpClient *http.Client
}

// New returns an HTTPClient with sensible defaults.
func New(opts ...Option) *HTTPClient {
	c := &HTTPClient{
		endpoint:        defaultEndpoint,
		entityEndpoint:  defaultEntityEndpoint,
		commonsEndpoint: defaultCommonsEndpoint,
		httpClient:      &http.Client{Timeout: 20 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Resolve returns the place facts recorded on Wikidata for the film with the
// given IMDB title id. Places without coordinates still return with a
// text-search map link so a known name is never dropped.
func (c *HTTPClient) Resolve(ctx context.Context, imdbID string) (*Result, error) {
	imdbID = strings.TrimSpace(imdbID)
	if imdbID == "" {
		return &Result{}, nil
	}
	q := url.Values{
		"query":  {placeQuery(imdbID)},
		"format": {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", "application/sparql-results+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	var out sparqlResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return out.result(), nil
}

// FilmsAt returns films whose recorded filming locations match the named
// place. The name fans out to entity candidates first; non-place candidates
// filter themselves out because nothing films at them.
func (c *HTTPClient) FilmsAt(ctx context.Context, place string) ([]Film, error) {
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
	q := url.Values{
		"query":  {filmsAtQuery(ids)},
		"format": {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", "application/sparql-results+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	var out sparqlResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return out.films(), nil
}

// searchEntities returns candidate entity ids for a place name. The search
// matches by prefix, so "Tunis" also finds Tunisia. A candidate the search
// found only through a longer name is left out, so a city's page never takes
// in its whole country.
func (c *HTTPClient) searchEntities(ctx context.Context, name string) ([]string, error) {
	ids, _, err := c.searchPlace(ctx, name)
	return ids, err
}

// searchPlace returns candidate entity ids for a place name, as
// searchEntities does, and whether any matched the name exactly. When none
// did, the search's top result stands in.
func (c *HTTPClient) searchPlace(ctx context.Context, name string) ([]string, bool, error) {
	q := url.Values{
		"action": {"wbsearchentities"}, "search": {name}, "language": {"en"},
		"type": {"item"}, "limit": {strconv.Itoa(maxPlaceCandidates)},
		"format": {"json"}, "formatversion": {"2"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.entityEndpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, false, fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	var out struct {
		Search []struct {
			ID    string `json:"id"`
			Match struct {
				Text string `json:"text"`
			} `json:"match"`
		} `json:"search"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, false, fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	ids := make([]string, 0, len(out.Search))
	for _, s := range out.Search {
		if s.Match.Text != "" && !sameName(s.Match.Text, name) {
			continue
		}
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 && len(out.Search) > 0 {
		return []string{out.Search[0].ID}, false, nil
	}
	return ids, len(ids) > 0, nil
}

// sameName reports whether two names differ only in case, accents,
// punctuation, or an okina, as "Kauai" and "Kauaʻi" do.
func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) ||
		fold.Name(a) != "" && fold.Name(a) == fold.Name(b)
}

// filmsAtQuery builds the SPARQL text finding films shot at any candidate
// place, most famous first. Sitelink count stands in for fame so icons beat
// yesterday's release in film hubs with hundreds of recorded titles.
//
// A television episode is reported as its series, ranked by the series' own
// sitelinks, so a show shot in one city is one entry rather than a dozen
// episode titles.
func filmsAtQuery(ids []string) string {
	values := make([]string, 0, len(ids))
	for _, id := range ids {
		values = append(values, "wd:"+id)
	}
	return `SELECT ?filmLabel ?imdb ?date ?placeLabel ?links ?seriesLabel ?seriesImdb ?seriesStart WHERE {
  VALUES ?place { ` + strings.Join(values, " ") + ` }
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wikibase:sitelinks ?links .
  ?spot wdt:P131* ?place .
  OPTIONAL { ?film wdt:P577 ?date . }
  OPTIONAL {
    ?film wdt:P31 wd:Q21191270 ; wdt:P179 ?series .
    ?series wdt:P345 ?seriesImdb ; wikibase:sitelinks ?seriesLinks .
    OPTIONAL { ?series wdt:P580 ?seriesStart . }
  }
  SERVICE wikibase:label {
    bd:serviceParam wikibase:language "` + labelLanguages + `" .
    ?film rdfs:label ?filmLabel .
    ?spot rdfs:label ?placeLabel .
    ?series rdfs:label ?seriesLabel .
  }
}
ORDER BY DESC(COALESCE(?seriesLinks, ?links)) DESC(?date)
LIMIT 500`
}

// films converts reverse-lookup rows to films in row order, one per IMDB id. A
// television episode becomes its series. A title released more than once keeps
// its first year, not a re-release.
func (r sparqlResponse) films() []Film {
	films := make([]Film, 0, len(r.Results.Bindings))
	at := map[string]int{}
	for _, row := range r.Results.Bindings {
		imdbID := titleID(row["imdb"].Value)
		title := row["filmLabel"].Value
		date := row["date"].Value
		if series := titleID(row["seriesImdb"].Value); series != "" && row["seriesLabel"].Value != "" {
			imdbID, title, date = series, row["seriesLabel"].Value, row["seriesStart"].Value
		}
		if imdbID == "" || noName(title) {
			continue
		}
		year := 0
		if len(date) >= 4 {
			if y, err := strconv.Atoi(date[:4]); err == nil {
				year = y
			}
		}
		if i, ok := at[imdbID]; ok {
			if year != 0 && (films[i].Year == 0 || year < films[i].Year) {
				films[i].Year = year
			}
			continue
		}
		at[imdbID] = len(films)
		films = append(films, Film{
			Title:  title,
			Year:   year,
			IMDBID: imdbID,
			Place:  readableLabel(row["placeLabel"].Value),
		})
	}
	return films
}

// wideTypes are the Wikidata classes of places too large to pin to a spot:
// continent, country, sovereign state, country of the United Kingdom, US
// state, and first-level subdivision.
const wideTypes = "wd:Q5107 wd:Q6256 wd:Q3624078 wd:Q3336843 wd:Q35657 wd:Q10864048"

// placeQuery builds the SPARQL text for one film: filming locations, narrative
// settings, and production countries as a union tagged by kind, plus the
// English Wikipedia sitelink, coordinates where present, and a "wide" scale
// for places as large as a state or country.
func placeQuery(imdbID string) string {
	return `SELECT ?film ?kind ?place ?placeLabel ?coord ?article ?scale ?mixed WHERE {
  ?film wdt:P345 "` + imdbID + `" .
  BIND((EXISTS { ?film wdt:P31|wdt:P136 ` + MixedKind + ` } ||
    EXISTS { ?film wdt:P2079 ` + Rotoscoping + ` }) AS ?mixed)
  OPTIONAL { ?article schema:about ?film ; schema:isPartOf <https://en.wikipedia.org/> . }
  { ?film wdt:P915 ?place . BIND("filming" AS ?kind) }
  UNION { ?film wdt:P840 ?place . BIND("setting" AS ?kind) }
  UNION { ?film wdt:P495 ?place . BIND("country" AS ?kind) }
  OPTIONAL { ?place wdt:P625 ?coord . }
  OPTIONAL { VALUES ?wideType { ` + wideTypes + ` } ?place wdt:P31 ?wideType . BIND("wide" AS ?scale) }
  SERVICE wikibase:label { bd:serviceParam wikibase:language "` + labelLanguages + `" . }
}`
}

// sparqlResponse is the shape of a SPARQL JSON result set.
type sparqlResponse struct {
	Results struct {
		Bindings []map[string]sparqlValue `json:"bindings"`
	} `json:"results"`
}

// sparqlValue is one bound variable in a result row.
type sparqlValue struct {
	Value string `json:"value"`
}

// result converts rows into the grouped place facts.
func (r sparqlResponse) result() *Result {
	out := &Result{}
	seen := map[string]bool{}
	for _, row := range r.Results.Bindings {
		if film := itemID(row["film"].Value); out.Item == "" && bareID(film) {
			out.Item = film
		}
		if out.ArticleTitle == "" {
			out.ArticleTitle = articleTitle(row["article"].Value)
		}
		out.Mixed = out.Mixed || row["mixed"].Value == "true"
		name := row["placeLabel"].Value
		kind := row["kind"].Value
		if noName(name) || seen[kind+"/"+name] {
			continue
		}
		seen[kind+"/"+name] = true
		var loc model.Location
		if lat, lon, ok := ParsePoint(row["coord"].Value); ok {
			loc = model.ResolvedLocation(name, "wikidata", lat, lon)
		} else {
			loc = model.UnresolvedLocation(name, "wikidata")
		}
		loc.Wide = row["scale"].Value == "wide"
		if item := itemID(row["place"].Value); itemPattern.MatchString(item) {
			loc.Item = item
		}
		loc.SourceURL = factURL(row["film"].Value, kind)
		switch kind {
		case "filming":
			out.Filming = append(out.Filming, loc)
		case "setting":
			out.SetIn = append(out.SetIn, loc)
		case "country":
			loc.Source = "country"
			out.Countries = append(out.Countries, loc)
		}
	}
	return out
}

// factProperty maps a fact kind to the Wikidata property that records it.
var factProperty = map[string]string{"filming": "P915", "setting": "P840", "country": "P495"}

// factURL links the film's Wikidata entry at the statement behind a fact,
// or returns "" when the film is unknown.
func factURL(filmURI, kind string) string {
	id := itemID(filmURI)
	if !bareID(id) {
		return ""
	}
	link := "https://www.wikidata.org/wiki/" + id
	if p, ok := factProperty[kind]; ok {
		link += "#" + p
	}
	return link
}

// articleTitle extracts a Wikipedia article title from a sitelink URL.
func articleTitle(link string) string {
	const marker = "/wiki/"
	at := strings.Index(link, marker)
	if at < 0 {
		return ""
	}
	title, err := url.PathUnescape(link[at+len(marker):])
	if err != nil {
		return ""
	}
	return title
}

// ParsePoint reads a WKT point of the form "Point(lon lat)" into coordinates.
func ParsePoint(wkt string) (lat, lon float64, ok bool) {
	wkt = strings.TrimSpace(wkt)
	if !strings.HasPrefix(wkt, "Point(") || !strings.HasSuffix(wkt, ")") {
		return 0, 0, false
	}
	inner := wkt[len("Point(") : len(wkt)-1]
	parts := strings.Fields(inner)
	if len(parts) != 2 {
		return 0, 0, false
	}
	lon, errLon := strconv.ParseFloat(parts[0], 64)
	lat, errLat := strconv.ParseFloat(parts[1], 64)
	if errLon != nil || errLat != nil {
		return 0, 0, false
	}
	return lat, lon, true
}
