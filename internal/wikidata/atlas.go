package wikidata

import (
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/sameplace"
)

// AtlasRefreshEvery is how often the atlas pulls a fresh copy of every
// filming location. Wikidata changes slowly, and a pull costs about twenty
// seconds of query time.
const AtlasRefreshEvery = 24 * time.Hour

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
  SERVICE wikibase:label { bd:serviceParam wikibase:language "` + placeLanguages + `" . }
}`

// atlasSpotPointsQuery pulls where each filming spot is.
const atlasSpotPointsQuery = `SELECT DISTINCT ?spot ?coord WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb . ?spot wdt:P625 ?coord .
}`

// atlasSeatPointsQuery pulls where the filming spots with no point of their own
// have their seat. Wikidata records a studio as a company, so its point is
// often kept on its headquarters. A seat it has left does not count.
const atlasSeatPointsQuery = `SELECT DISTINCT ?spot ?coord WHERE {
  { SELECT DISTINCT ?spot WHERE { ?film wdt:P915 ?spot ; wdt:P345 ?imdb . } }
  ?spot p:P159 ?seat . ?seat pq:P625 ?coord .
  MINUS { ?seat pq:P582 ?left . }
  FILTER NOT EXISTS { ?spot wdt:P625 [] . }
}`

// atlasSpotKindsQuery pulls what kind of place each filming spot is.
const atlasSpotKindsQuery = `SELECT DISTINCT ?spot ?kind WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb . ?spot wdt:P31 ?kind .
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

// AnimatedKinds are the Wikidata classes and genres of animated titles.
const AnimatedKinds = "wd:Q202866 wd:Q29168811 wd:Q581714 wd:Q117467246"

// MixedKind is the Wikidata class and genre of a live-action/animated title.
const MixedKind = "wd:Q25110269"

// Rotoscoping is the Wikidata item of the technique that traces animation
// over live footage.
const Rotoscoping = "wd:Q1046057"

// atlasAnimatedQuery pulls every animated title with a recorded filming
// location. Nothing in an animated title is shot on location.
const atlasAnimatedQuery = `SELECT DISTINCT ?film WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  VALUES ?kind { ` + AnimatedKinds + ` }
  { ?film wdt:P31 ?kind . } UNION { ?film wdt:P136 ?kind . }
}`

// atlasMixedQuery pulls every title with a recorded filming location that
// is live-action/animated or rotoscoped, traced over live footage. Such a
// title is shot in part on location, so it is checked as a live-action
// title, never as an animated one.
const atlasMixedQuery = `SELECT DISTINCT ?film WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb .
  { ?film wdt:P31 ` + MixedKind + ` . } UNION { ?film wdt:P136 ` + MixedKind + ` . }
  UNION { ?film wdt:P2079 ` + Rotoscoping + ` . }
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

// atlasMusicVideosQuery pulls every record with a filming location that is a
// music video and nothing else. A concert film, or a film with a second type,
// is not one.
const atlasMusicVideosQuery = `SELECT DISTINCT ?film WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wdt:P31 wd:Q193977 .
  FILTER NOT EXISTS { ?film wdt:P31 ?kind . FILTER(?kind != wd:Q193977) }
}`

// atlasOwnArticlesQuery pulls every title's articles in its original
// language, on any Wikimedia site, so a title can be checked against its own
// as well as any English one. Only Wikipedia articles are kept.
const atlasOwnArticlesQuery = `SELECT ?film ?article WHERE {
  ?film wdt:P915 ?spot ; wdt:P345 ?imdb ; wdt:P364 ?lang .
  ?lang wdt:P424 ?code .
  ?article schema:about ?film ; schema:inLanguage ?code .
}`

// atlasOriginSpotsQuery pulls every pair of title and country of origin that is
// also recorded as its filming place.
const atlasOriginSpotsQuery = `SELECT DISTINCT ?film ?spot WHERE {
  ?film wdt:P915 ?spot ; wdt:P495 ?spot ; wdt:P345 ?imdb .
}`

// atlasCitedOriginsQuery pulls those of them with something to rest on: a
// statement that cites more than the Wikipedia it was imported from. Asked as
// one query with atlasOriginSpotsQuery, it runs past Wikidata's time limit, and
// so it does when the planner picks the order.
const atlasCitedOriginsQuery = `SELECT DISTINCT ?film ?spot WHERE {
  hint:Query hint:optimizer "None" .
  ?film p:P915 ?claim . ?claim ps:P915 ?spot . ?film wdt:P495 ?spot .
  ?claim prov:wasDerivedFrom ?ref . ?ref ?by ?source .
  FILTER(STRSTARTS(STR(?by), STR(pr:)) && ?by NOT IN (pr:P143, pr:P4656, pr:P813, pr:P887))
}`

// atlasRules is the version of the rules a copy was built under. A saved copy
// built under older rules is pulled again at once.
const atlasRules = 12

// Reasons a filming place is left out of the atlas.
const (
	// DropSet marks a place that is only where the story is set: it is the
	// setting or contains it, and no source says the title was shot there.
	// The atlas keeps such a place, unconfirmed, and never drops it for this.
	DropSet = "set"
	// DropAnimated marks a place of an animated title that no source confirms.
	DropAnimated = "animated"
	// DropWrong marks a place on the hand-checked list of wrong pairs.
	DropWrong = "wrong"
	// DropCategory marks a place only a Wikipedia category records, which the
	// title's article does not mention. The atlas keeps it, unconfirmed.
	DropCategory = "category"
	// DropElsewhere marks a place only a Wikipedia category records, while the
	// title's article names other places instead. The atlas keeps it,
	// unconfirmed, and leaves it out of the place's number.
	DropElsewhere = "elsewhere"
	// DropCountry marks a country recorded as the filming place of a title it
	// also made, with no reference: often only a copy of the title's origin.
	// The atlas keeps it, unconfirmed, and leaves it out of the place's number
	// unless the title has a better record there.
	DropCountry = "country"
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
	// Contrast reports an English sentence that says another place stood in
	// for the place, or that the title was not filmed there.
	Contrast bool
	// Instead lists the names an English sentence says the title was filmed
	// at, beside one that sets the story at the place. Each states a contrast
	// when it is a place apart from the claimed one.
	Instead []string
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
	// pullWaits are the waits before each new try of one failed pull, a field
	// so tests can shorten them.
	pullWaits []time.Duration
	// spareMemory returns the machine's spare memory in bytes, and false when
	// unknown, a field so tests can replace it.
	spareMemory func() (int64, bool)
	// memoryEvery is how often a refresh reads spareMemory, a field so tests
	// can shorten it.
	memoryEvery time.Duration
	// backer checks doubtful places against articles. Without one, a doubtful
	// place with an article stays in.
	backer Backer
	// wrong maps an IMDB id to the place items its wrong pairs name.
	wrong map[string][]string
	// confirmed maps an IMDB id to the place items its confirmed pairs name.
	confirmed map[string][]string
	// held maps an IMDB id to the place items its held pairs name.
	held map[string][]string
	// includes maps a lowercase place name to the items its page takes in
	// besides its own place.
	includes map[string][]string
	// shotIn opens the filming places Wikipedia's categories record, nil for
	// none.
	shotIn func() io.Reader

	// choiceMu guards choicesFor and choices.
	choiceMu sync.Mutex
	// choicesFor is the copy the remembered choices were made against.
	choicesFor *atlasData
	// choices maps a lowercase place name to what it resolved to.
	choices map[string]placeChoice

	// titles tells whether TMDB has a title, nil when it cannot be asked.
	titles TitleFinder

	// adult tells whether a title new to the atlas is adult, nil to let every
	// one in.
	adult AdultFinder
	// adultPath is the file of the verdicts adult gave, empty to keep none.
	adultPath string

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

// ConfirmedPair is a title and a place a source shows the title was shot
// at. The atlas keeps every filming place of the title at or within the
// place, and may show it unasked, whatever the drop check says.
type ConfirmedPair struct {
	// IMDBID is the title's IMDB id.
	IMDBID string
	// Place is the place's Wikidata item id.
	Place string
}

// WithConfirmedPairs keeps the filming places of each pair.
func WithConfirmedPairs(pairs []ConfirmedPair) AtlasOption {
	return func(a *Atlas) {
		a.confirmed = map[string][]string{}
		for _, p := range pairs {
			a.confirmed[p.IMDBID] = append(a.confirmed[p.IMDBID], p.Place)
		}
	}
}

// HeldPair is a title and a place nobody has settled yet. The atlas keeps the
// place and never names the title for it unasked.
type HeldPair struct {
	// IMDBID is the title's IMDB id.
	IMDBID string
	// Place is the place's Wikidata item id.
	Place string
}

// WithHeldPairs keeps the title of each pair off the card of its place.
func WithHeldPairs(pairs []HeldPair) AtlasOption {
	return func(a *Atlas) {
		a.held = map[string][]string{}
		for _, p := range pairs {
			a.held[p.IMDBID] = append(a.held[p.IMDBID], p.Place)
		}
	}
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
		pullWaits:   []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute},

		spareMemory: machineSpare,
		memoryEvery: memoryEvery,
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
	// Unconfirmed lists the filming places kept though a source leaves them in
	// doubt, each with one of doubts as its reason.
	Unconfirmed []atlasDrop `json:"unconfirmed,omitempty"`
	// Owners maps each name that places share, as an address, to the item whose
	// page the name leads to.
	Owners map[string]string `json:"owners,omitempty"`
	// Same maps each IMDB id left out, because its title has several, to the
	// one the title goes by.
	Same map[string]string `json:"same,omitempty"`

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
	// unconfirmedFor maps an IMDB id to its unconfirmed spots.
	unconfirmedFor map[string][]doubtfulSpot
	// uncounted maps a Wikidata item id to how many of its titles its number
	// leaves out, since every spot they have there is DropCountry or
	// DropElsewhere.
	uncounted map[string]int
	// filmAt maps an IMDB id to its place in Films.
	filmAt map[string]int32
	// addresses finds places by the address of their page.
	addresses addressBook
}

// doubtfulSpot is one unconfirmed spot of a title.
type doubtfulSpot struct {
	// spot indexes atlasData.Spots.
	spot int32
	// why is the reason.
	why string
}

// doubts lists the reasons a kept place is unconfirmed, the mildest first.
var doubts = []string{DropSet, DropCategory, DropCountry, DropElsewhere}

// Counts reports whether a title with that doubt at a place still counts
// toward the place's number. An empty doubt does.
func Counts(why string) bool {
	return why != DropCountry && why != DropElsewhere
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
	// At is the spot's latitude and longitude, nil when unknown.
	At *atlasPoint `json:"p,omitempty"`
	// Kind is the plain word for what the spot is, such as "city" or "ship",
	// empty when unknown.
	Kind string `json:"k,omitempty"`
	// Bare marks a spot inside another of its name that Wikidata does not
	// describe in English.
	Bare bool `json:"b,omitempty"`
}

// atlasPoint is a latitude and a longitude in decimal degrees.
type atlasPoint [2]float64

// atlasHit is one title filmed within a place: the title and the first of
// its spots inside that place, as indexes into atlasData.
type atlasHit struct {
	// film indexes atlasData.Films.
	film int32
	// spot indexes atlasData.Spots.
	spot int32
}

// index leaves out the adult titles, joins the places recorded twice,
// moves private homes to their towns, and leaves out the titles with no named place, then
// builds the place index and the per-spot title counts from the films and
// spots.
func (d *atlasData) index() {
	d.dropAdult()
	d.mergeSame(sameplace.All())
	d.hideHomes(sameplace.Homes())
	d.dropNameless()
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
	d.filmAt = make(map[string]int32, len(d.Films))
	for i, f := range d.Films {
		d.filmAt[f.IMDBID] = int32(i) //nolint:gosec // Far below the limit.
	}
	d.unconfirmedFor = map[string][]doubtfulSpot{}
	for _, u := range d.Unconfirmed {
		// The reason comes from doubts, so the copy read from disk holds each once.
		if at := slices.Index(doubts, u.Why); at >= 0 && int(u.Spot) < len(d.Spots) {
			d.unconfirmedFor[u.IMDBID] = append(d.unconfirmedFor[u.IMDBID], doubtfulSpot{spot: u.Spot, why: doubts[at]})
		}
	}
	d.uncounted = map[string]int{}
	for id, unsure := range d.unconfirmedFor {
		at, ok := d.filmAt[id]
		if !ok {
			continue
		}
		seen := map[string]bool{}
		for _, u := range unsure {
			if Counts(u.why) {
				continue
			}
			for _, place := range d.Spots[u.spot].Within {
				if seen[place] {
					continue
				}
				seen[place] = true
				if why, _ := d.doubtAt(d.Films[at], []string{place}); !Counts(why) {
					d.uncounted[place]++
				}
			}
		}
	}
	d.addresses = newAddressBook(d)
	d.addresses.addSame(sameplace.All())
	d.addresses.addSame(sameplace.Homes())
	d.Owners = d.addresses.owners(true)
}

// dropNameless leaves out every title shot only at places without a name, which
// no page could tell a visitor about. Its own page still answers.
func (d *atlasData) dropNameless() {
	d.Films = slices.DeleteFunc(d.Films, func(f atlasFilm) bool {
		return len(f.Spots) > 0 && !slices.ContainsFunc(f.Spots, func(at int32) bool {
			return int(at) < len(d.Spots) && d.Spots[at].Label != ""
		})
	})
}

// filmsAt answers the titles filmed within any of the given places, most
// famous first, each marked unconfirmed when every spot it has there is.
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
		film := Film{Title: f.Title, Year: f.Year, IMDBID: f.IMDBID, Place: d.Spots[hit.spot].Label}
		if why, si := d.doubtAt(f, ids); why != "" {
			film.Unconfirmed, film.Why, film.Place = true, why, d.Spots[si].Label
			film.Item = d.Spots[si].Within[0]
		}
		films = append(films, film)
	}
	return films
}

// whyUnsure returns the reason a spot is among unsure, or "".
func whyUnsure(unsure []doubtfulSpot, spot int32) string {
	for _, u := range unsure {
		if u.spot == spot {
			return u.why
		}
	}
	return ""
}

// doubtAt returns the mildest doubt about f within any of ids and the spot it
// is about, or "" when a spot there is confirmed.
func (d *atlasData) doubtAt(f atlasFilm, ids []string) (string, int32) {
	unsure := d.unconfirmedFor[f.IMDBID]
	if len(unsure) == 0 {
		return "", 0
	}
	mildest, at := len(doubts), int32(0)
	for _, si := range f.Spots {
		if int(si) >= len(d.Spots) ||
			!slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(d.Spots[si].Within, id) }) {
			continue
		}
		why := whyUnsure(unsure, si)
		if why == "" {
			return "", 0
		}
		if i := slices.Index(doubts, why); i < mildest {
			mildest, at = i, si
		}
	}
	if mildest == len(doubts) {
		return "", 0
	}
	return doubts[mildest], at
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
		films, err := a.live.FilmsAt(ctx, place)
		return slices.DeleteFunc(films, func(f Film) bool { return adultTitles()[f.IMDBID] }), err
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

// UnconfirmedFor returns the names of a title's filming places that may be
// only where the story is set, by IMDB id, or nothing while no copy is loaded.
func (a *Atlas) UnconfirmedFor(imdbID string) []string {
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	if data == nil {
		return nil
	}
	var out []string
	for _, u := range data.unconfirmedFor[imdbID] {
		if label := data.Spots[u.spot].Label; label != "" && u.why == DropSet {
			out = append(out, label)
		}
	}
	return out
}

// CountryOnlyFor returns the item ids of the countries a title has nothing
// better recorded at, by IMDB id, or nothing while no copy is loaded.
func (a *Atlas) CountryOnlyFor(imdbID string) []string {
	data := a.loaded()
	if data == nil {
		return nil
	}
	at, ok := data.filmAt[imdbID]
	if !ok {
		return nil
	}
	var out []string
	for _, u := range data.unconfirmedFor[imdbID] {
		within := data.Spots[u.spot].Within
		if u.why != DropCountry || len(within) == 0 {
			continue
		}
		// A place recorded inside the country is a better record of it.
		if why, _ := data.doubtAt(data.Films[at], within[:1]); why == DropCountry {
			out = append(out, within[0])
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
	data.cleanIDs()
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
// copy already loaded stays in use, and with one loaded a machine short of
// memory is a failure.
func (a *Atlas) Refresh(ctx context.Context) error {
	if a.loaded() == nil {
		return a.refresh(ctx)
	}
	ctx, stop := a.watchMemory(ctx)
	defer stop()
	err := a.refresh(ctx)
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, ErrLowMemory) {
		return cause
	}
	return err
}

// refresh does the work of Refresh. The pulls run one after another: run
// together they slowed each other toward Wikidata's time limit.
func (a *Atlas) refresh(ctx context.Context) error {
	p := newAtlasPulls()
	log := logutil.FromContext(ctx)
	for _, pull := range atlasPullList() {
		err := pull.run(ctx, a, p, a.pullWaits)
		switch {
		case err != nil && pull.failed != nil:
			log.Warn("atlas optional pull failed: going on without it", "pull", pull.name, "err", err)
			pull.failed(p)
		case err != nil:
			return fmt.Errorf("atlas %s pull: %w", pull.name, err)
		}
	}
	p.ids = nil
	if n := p.leaveOutMusicVideos(); n > 0 {
		log.Info("atlas music videos left out", "titles", n)
	}
	a.keepIDs(ctx, p)
	if len(p.spotPoints) == 0 {
		p.spotPoints = a.lastPoints()
	}
	p.placeSeats(a.lastPoints)
	if len(p.spotKinds) == 0 {
		p.spotKinds = a.lastKinds()
	}
	drops := a.decideDrops(ctx, p)
	// Articles left unread at the end of ctx would let doubtful places in.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("atlas article check: %w", err)
	}
	shot, err := a.addShotIn(p, drops)
	if err != nil {
		return fmt.Errorf("atlas: %w", err)
	}
	log.Info("atlas categories added", "pairs", shot.pairs, "known", shot.known,
		"confirmed", shot.confirmed, "animated", shot.animated)
	data := assembleAtlas(time.Now().UTC(), p, drops, a.wrong, a.confirmed)
	if len(data.Films) == 0 {
		return fmt.Errorf("%w: atlas pull found no films", ErrRequest)
	}
	dropped := map[string]int{}
	for _, d := range data.Dropped {
		dropped[d.Why]++
	}
	log.Info("atlas pairs decided", "unconfirmed", len(data.Unconfirmed),
		"dropped_wrong", dropped[DropWrong],
		"dropped_animated", dropped[DropAnimated])
	a.checkNew(ctx, data)
	if err := a.markBare(ctx, data); err != nil {
		log.Warn("atlas place descriptions failed: going on with the last ones", "err", err)
	}
	if last := a.loaded(); last != nil {
		data.Owners = last.addresses.owners(false)
	}
	data.Same = p.same
	data.index()
	logNewTies(ctx, a.loaded(), data)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("atlas: %w", err)
	}
	a.swap(data)
	if err := a.save(data); err != nil {
		return fmt.Errorf("%w: %w", ErrNotSaved, err)
	}
	return nil
}

// Run pulls a fresh copy when none is loaded or the loaded one is older than
// every, then pulls again every interval until ctx ends. Call Load first to
// start from the saved copy. Failures are logged and retried sooner than
// every, and the copy already loaded stays in use. A fresh copy that could not
// be saved is in use all the same, so it is not pulled again early.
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
		if errors.Is(err, ErrNotSaved) {
			log.Error("atlas not saved: a restart will pull it again", "err", err)
			err = nil
		}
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
// by fame, then newest first, then by name. A spot at or within a place
// wrong pairs give for the title's IMDB id, or a pair of title item and spot
// item in drops, is left out and recorded with its reason, except that a pair
// in doubt for one of doubts stays and is recorded as unconfirmed. A spot at or within a
// place confirmed pairs give for the title is kept whatever drops says,
// unless a wrong pair names it too. A spot any row keeps confirmed is not
// unconfirmed. A title left with no spots is left out.
func assembleAtlas(built time.Time, p *atlasPulls, drops map[string]string, wrong, confirmed map[string][]string) *atlasData {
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
	var unsure []dropped
	unsureSeen, sure := map[string]bool{}, map[string]bool{}
	byIMDB := map[string]*atlasEntry{}
	var entries []*atlasEntry
	ids := p.filmIDs()
	for _, row := range p.films {
		film, spot := row.film, row.spot
		// A spot recorded as somewhere unknown has no item, and is no place.
		if !itemIDPattern.MatchString(spot) {
			continue
		}
		imdbID, title, links, year := ids[film], p.filmLabels[film], row.links, p.released[film]
		if s, ok := p.series[film]; ok {
			imdbID, title, links, year = s.imdbID, s.label, s.links, s.start
		}
		if imdbID == "" || noName(title) {
			continue
		}
		why := cmp.Or(drops[pairKey(film, spot)], row.doubt)
		if p.countryOnly[pairKey(film, spot)] && (why == "" || why == DropSet) {
			why = DropCountry
		}
		if to := movedSpots[spot]; p.spotLabels[to] != "" {
			spot = to
		}
		switch {
		case placeIn(spot, p.ancestry[spot], wrong[imdbID]):
			why = DropWrong
		case placeIn(spot, p.ancestry[spot], confirmed[imdbID]):
			why = ""
		}
		switch key := imdbID + "|" + spot; why {
		case DropSet, DropCategory, DropCountry, DropElsewhere:
			if !unsureSeen[key] {
				unsureSeen[key] = true
				unsure = append(unsure, dropped{imdbID: imdbID, spot: spot, why: why})
			}
			why = ""
		case "":
			sure[key] = true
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
			kept := atlasSpot{Label: readableLabel(p.spotLabels[spot]), Within: spotWithin(spot, p.ancestry[spot]),
				Kind: p.spotKinds[spot]}
			if at, ok := p.spotPoints[spot]; ok {
				kept.At = &at
			}
			data.Spots = append(data.Spots, kept)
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
	for _, d := range unsure {
		if !sure[d.imdbID+"|"+d.spot] {
			data.Unconfirmed = append(data.Unconfirmed, atlasDrop{IMDBID: d.imdbID, Spot: spotIndex(d.spot), Why: d.why})
		}
	}
	return data
}

// filmIDs returns the one IMDB id each film item goes by. An item with two
// would be listed as two titles, so it goes by the one keepIDs chose, or by the
// lower, which came first.
func (p *atlasPulls) filmIDs() map[string]string {
	ids := make(map[string]string, len(p.filmLabels))
	for _, row := range p.films {
		if row.imdbID != "" && lowerID(row.imdbID, ids[row.film]) {
			ids[row.film] = row.imdbID
		}
	}
	maps.Copy(ids, p.kept)
	return ids
}

// placeSeats gives each spot with no point of its own the point of its seat.
// With no seats pulled, such a spot keeps the point last had.
func (p *atlasPulls) placeSeats(last func() map[string]atlasPoint) {
	seats := p.seatPoints
	if len(seats) == 0 {
		seats = last()
	}
	for spot, at := range seats {
		if _, ok := p.spotPoints[spot]; !ok {
			p.spotPoints[spot] = at
		}
	}
}

// lowerID reports whether IMDB id a comes before b. Any id comes before none.
func lowerID(a, b string) bool {
	return b == "" || cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) < 0
}

// placeIn reports whether a spot, or a place it lies within, is one of
// places.
func placeIn(spot string, within, places []string) bool {
	for _, place := range places {
		if place == spot || slices.Contains(within, place) {
			return true
		}
	}
	return false
}

// The items of the island of Ireland and the countries on it.
const (
	irelandIsland   = "Q22890"
	irelandItem     = "Q27"
	northernIreland = "Q26"
	ukItem          = "Q145"
)

// spotWithin returns the places a spot lies within, itself always first and
// none twice. The island of Ireland is recorded as lying in both its
// countries, which would put the whole Republic in the United Kingdom, so only
// a spot in Northern Ireland keeps that one through it. A country notIn gives
// for the spot is left out.
func spotWithin(spot string, places []string) []string {
	throughIsland := (spot == irelandIsland || slices.Contains(places, irelandIsland)) &&
		slices.Contains(places, irelandItem) && spot != northernIreland && !slices.Contains(places, northernIreland)
	out := []string{spot}
	for _, p := range places {
		if (throughIsland && p == ukItem) || (p != "" && p == notIn[spot]) {
			continue
		}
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
