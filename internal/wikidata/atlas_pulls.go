package wikidata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// sparqlRow is one result row, mapping each bound variable to its value.
type sparqlRow map[string]sparqlValue

// pulledFilm is one row of the films pull: a title and one of its filming
// spots.
type pulledFilm struct {
	// film is the title's item id.
	film string
	// spot is the spot's item id.
	spot string
	// imdbID is the title's IMDB id.
	imdbID string
	// links is the title's sitelink count.
	links int
	// doubt is why the row alone does not settle the place, empty when it does.
	doubt string
}

// pulledSeries is the series an episode belongs to.
type pulledSeries struct {
	// imdbID is the series' IMDB id.
	imdbID string
	// label is the series' name.
	label string
	// links is the series' sitelink count.
	links int
	// start is the year the series began, zero when unknown.
	start int
}

// ownArticle is one Wikipedia article of a title in its original language.
type ownArticle struct {
	// film is the title's item id.
	film string
	// wiki is the article's language code.
	wiki string
	// title is the article's title.
	title string
}

// atlasPulls holds what the atlas pulls answered, folded row by row into
// lookups as the answers stream in, so no answer is ever held whole. Item
// ids are kept once each, however many rows name them.
type atlasPulls struct {
	// films lists every pair of title and filming spot, in answer order.
	films []pulledFilm
	// filmLabels maps a title item to its label.
	filmLabels map[string]string
	// spotLabels maps a spot item to its label.
	spotLabels map[string]string
	// spotPoints maps a spot item to where it is.
	spotPoints map[string]atlasPoint
	// musicVideos marks the items that are music videos and nothing else.
	musicVideos map[string]bool
	// kept maps an item with several IMDB ids to the one it goes by.
	kept map[string]string
	// same maps each IMDB id left out to the one its title goes by.
	same map[string]string
	// seatPoints maps a spot item with no point of its own to its seat.
	seatPoints map[string]atlasPoint
	// spotKinds maps a spot item to the plain word for what it is.
	spotKinds map[string]string
	// released maps a title item to its earliest release year.
	released map[string]int
	// series maps an episode item to its series.
	series map[string]pulledSeries
	// ancestry maps a spot item to every place it lies within.
	ancestry map[string][]string
	// settings maps a title item to its story settings.
	settings map[string][]string
	// settingAncestry maps a setting item to every place it lies within,
	// itself included.
	settingAncestry map[string][]string
	// articles maps a title item to its English Wikipedia article.
	articles map[string]string
	// spotArticles maps a spot item to its English Wikipedia article.
	spotArticles map[string]string
	// animated marks the animated title items.
	animated map[string]bool
	// mixed marks the live-action/animated and rotoscoped title items.
	mixed map[string]bool
	// nonfiction marks the documentary title items.
	nonfiction map[string]bool
	// ownArticles lists the titles' Wikipedia articles in their original
	// languages, in answer order.
	ownArticles []ownArticle
	// ownArticlesFailed reports that ownArticles could not be pulled, so a
	// title may have an own-language article the check never saw.
	ownArticlesFailed bool
	// countryOnly marks, by pairKey, the pairs of title and country of origin
	// that nothing backs.
	countryOnly map[string]bool
	// ids keeps one copy of each item id.
	ids map[string]string
}

// newAtlasPulls returns empty pulls ready to fold rows into.
func newAtlasPulls() *atlasPulls {
	return &atlasPulls{
		filmLabels: map[string]string{}, spotLabels: map[string]string{},
		spotPoints: map[string]atlasPoint{}, seatPoints: map[string]atlasPoint{}, spotKinds: map[string]string{},
		released: map[string]int{}, series: map[string]pulledSeries{}, ancestry: map[string][]string{}, settings: map[string][]string{},
		settingAncestry: map[string][]string{}, articles: map[string]string{}, spotArticles: map[string]string{},
		animated: map[string]bool{}, mixed: map[string]bool{}, nonfiction: map[string]bool{}, countryOnly: map[string]bool{},
		musicVideos: map[string]bool{}, ids: map[string]string{},
	}
}

// item returns the item id a row's variable holds, as the one copy kept.
func (p *atlasPulls) item(row sparqlRow, variable string) string {
	id := itemID(row[variable].Value)
	if kept, ok := p.ids[id]; ok {
		return kept
	}
	id = strings.Clone(id)
	p.ids[id] = id
	return id
}

// atlasPull is one bulk query and how its rows fold into atlasPulls.
type atlasPull struct {
	// name names the pull in logs and errors.
	name string
	// query is the SPARQL query.
	query string
	// add folds one row into the pulls.
	add func(p *atlasPulls, row sparqlRow)
	// reset takes back the rows a cut-off answer added, so the next try
	// starts clean. Nil when adding a row twice changes nothing.
	reset func(p *atlasPulls)
	// failed, set only for a pull the atlas can do without, notes that every
	// try failed. Nil for a pull the refresh cannot go on without.
	failed func(p *atlasPulls)
}

// run asks for the pull until a whole answer comes, waiting each of waits
// between tries, and returns the last try's error when none does. An answer
// that ends early or cannot be read counts as a failed try, and leaves none of
// its rows behind.
func (pull atlasPull) run(ctx context.Context, a *Atlas, p *atlasPulls, waits []time.Duration) error {
	log := logutil.FromContext(ctx)
	for try := 1; ; try++ {
		err := a.stream(ctx, pull.query, func(row sparqlRow) { pull.add(p, row) })
		if err == nil {
			if try > 1 {
				log.Info("atlas pull answered after a retry", "pull", pull.name, "tries", try)
			}
			return nil
		}
		if pull.reset != nil {
			pull.reset(p)
		}
		if ctx.Err() != nil {
			return err
		}
		if try > len(waits) {
			return fmt.Errorf("gave up after %d tries: %w", try, err)
		}
		wait := waits[try-1]
		log.Warn("atlas pull failed: asking again", "pull", pull.name, "tries", try, "retry_in", wait, "err", err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", ErrRequest, ctx.Err())
		case <-time.After(wait):
		}
	}
}

// addPoint puts the point coord names into points under spot, unless spot has
// one already.
func addPoint(points map[string]atlasPoint, spot, coord string) {
	if _, ok := points[spot]; ok {
		return
	}
	if lat, lon, ok := ParsePoint(coord); ok {
		points[spot] = atlasPoint{lat, lon}
	}
}

// atlasPullList returns every atlas pull in the order they run.
func atlasPullList() []atlasPull {
	return []atlasPull{
		{name: "films", query: atlasFilmsQuery, add: func(p *atlasPulls, row sparqlRow) {
			links, _ := strconv.Atoi(row["links"].Value)
			p.films = append(p.films, pulledFilm{film: p.item(row, "film"), spot: p.item(row, "spot"),
				imdbID: titleID(row["imdb"].Value), links: links})
		}, reset: func(p *atlasPulls) { p.films = nil }},
		{name: "film labels", query: atlasFilmLabelsQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.filmLabels[p.item(row, "film")] = row["filmLabel"].Value
		}, reset: func(p *atlasPulls) { p.filmLabels = map[string]string{} }},
		{name: "spot labels", query: atlasSpotLabelsQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.spotLabels[p.item(row, "spot")] = row["spotLabel"].Value
		}, reset: func(p *atlasPulls) { p.spotLabels = map[string]string{} }},
		{name: "spot points", query: atlasSpotPointsQuery, add: func(p *atlasPulls, row sparqlRow) {
			addPoint(p.spotPoints, p.item(row, "spot"), row["coord"].Value)
		}, reset: func(p *atlasPulls) { p.spotPoints = map[string]atlasPoint{} }, failed: func(*atlasPulls) {}},
		{name: "seat points", query: atlasSeatPointsQuery, add: func(p *atlasPulls, row sparqlRow) {
			addPoint(p.seatPoints, p.item(row, "spot"), row["coord"].Value)
		}, reset: func(p *atlasPulls) { p.seatPoints = map[string]atlasPoint{} }, failed: func(p *atlasPulls) {
			p.seatPoints = nil
		}},
		{name: "spot kinds", query: atlasSpotKindsQuery, add: func(p *atlasPulls, row sparqlRow) {
			if word := kinds()[itemID(row["kind"].Value)]; word != "" {
				spot := p.item(row, "spot")
				p.spotKinds[spot] = betterKind(p.spotKinds[spot], word)
			}
		}, reset: func(p *atlasPulls) { p.spotKinds = map[string]string{} }, failed: func(*atlasPulls) {}},
		{name: "dates", query: atlasDatesQuery, add: func(p *atlasPulls, row sparqlRow) {
			if year := yearOf(row["date"].Value); year != 0 {
				p.released[p.item(row, "film")] = year
			}
		}, reset: func(p *atlasPulls) { p.released = map[string]int{} }},
		{name: "series", query: atlasSeriesQuery, add: func(p *atlasPulls, row sparqlRow) {
			imdbID := titleID(row["seriesImdb"].Value)
			if imdbID == "" || row["seriesLabel"].Value == "" {
				return
			}
			links, _ := strconv.Atoi(row["seriesLinks"].Value)
			if last, ok := p.series[p.item(row, "film")]; ok && !lowerID(imdbID, last.imdbID) {
				return
			}
			p.series[p.item(row, "film")] = pulledSeries{imdbID: imdbID,
				label: row["seriesLabel"].Value, links: links, start: yearOf(row["seriesStart"].Value)}
		}, reset: func(p *atlasPulls) { p.series = map[string]pulledSeries{} }},
		{name: "ancestry", query: atlasAncestryQuery, add: func(p *atlasPulls, row sparqlRow) {
			spot := p.item(row, "spot")
			p.ancestry[spot] = append(p.ancestry[spot], p.item(row, "anc"))
		}, reset: func(p *atlasPulls) { p.ancestry = map[string][]string{} }},
		{name: "settings", query: atlasSettingsQuery, add: func(p *atlasPulls, row sparqlRow) {
			film := p.item(row, "film")
			p.settings[film] = append(p.settings[film], p.item(row, "set"))
		}, reset: func(p *atlasPulls) { p.settings = map[string][]string{} }},
		{name: "setting ancestry", query: atlasSettingAncestryQuery, add: func(p *atlasPulls, row sparqlRow) {
			set := p.item(row, "set")
			p.settingAncestry[set] = append(p.settingAncestry[set], p.item(row, "anc"))
		}, reset: func(p *atlasPulls) { p.settingAncestry = map[string][]string{} }},
		{name: "articles", query: atlasArticlesQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.articles[p.item(row, "film")] = pageTitle(row["article"].Value)
		}, reset: func(p *atlasPulls) { p.articles = map[string]string{} }},
		{name: "spot articles", query: atlasSpotArticlesQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.spotArticles[p.item(row, "spot")] = pageTitle(row["article"].Value)
		}, reset: func(p *atlasPulls) { p.spotArticles = map[string]string{} }, failed: func(*atlasPulls) {}},
		{name: "animated", query: atlasAnimatedQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.animated[p.item(row, "film")] = true
		}, reset: func(p *atlasPulls) { p.animated = map[string]bool{} }},
		{name: "mixed", query: atlasMixedQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.mixed[p.item(row, "film")] = true
		}, reset: func(p *atlasPulls) { p.mixed = map[string]bool{} }},
		{name: "nonfiction", query: atlasNonfictionQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.nonfiction[p.item(row, "film")] = true
		}, reset: func(p *atlasPulls) { p.nonfiction = map[string]bool{} }},
		{name: "music videos", query: atlasMusicVideosQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.musicVideos[p.item(row, "film")] = true
		}, reset: func(p *atlasPulls) { p.musicVideos = map[string]bool{} }},
		{name: "own articles", query: atlasOwnArticlesQuery, add: func(p *atlasPulls, row sparqlRow) {
			if wiki, title, ok := wikipediaArticle(row["article"].Value); ok {
				p.ownArticles = append(p.ownArticles, ownArticle{film: p.item(row, "film"), wiki: wiki, title: title})
			}
		}, reset: func(p *atlasPulls) { p.ownArticles = nil }, failed: func(p *atlasPulls) { p.ownArticlesFailed = true }},
		{name: "origin spots", query: atlasOriginSpotsQuery, add: func(p *atlasPulls, row sparqlRow) {
			p.countryOnly[pairKey(p.item(row, "film"), p.item(row, "spot"))] = true
		}, reset: func(p *atlasPulls) { p.countryOnly = map[string]bool{} }, failed: func(*atlasPulls) {}},
		// Without the cited ones, no pair can be told to rest on nothing.
		{name: "cited origins", query: atlasCitedOriginsQuery, add: func(p *atlasPulls, row sparqlRow) {
			delete(p.countryOnly, pairKey(p.item(row, "film"), p.item(row, "spot")))
		}, failed: func(p *atlasPulls) { p.countryOnly = map[string]bool{} }},
	}
}

// stream runs one bulk SPARQL query and passes its rows to row one at a
// time. row must not keep the row it is passed: the next row reuses it.
func (a *Atlas) stream(ctx context.Context, query string, row func(sparqlRow)) error {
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
	if err := decodeRows(resp.Body, row); err != nil {
		return fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return nil
}

// lookupRows runs a small query and returns its rows, each mapping a
// variable to its value. A query that fails partway returns no rows.
func (a *Atlas) lookupRows(ctx context.Context, query string) ([]map[string]string, error) {
	var rows []map[string]string
	err := a.stream(ctx, query, func(row sparqlRow) {
		out := make(map[string]string, len(row))
		for k, v := range row {
			out[k] = v.Value
		}
		rows = append(rows, out)
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// decodeRows reads a SPARQL JSON result set and passes its rows to row one
// at a time, holding only the row being read.
func decodeRows(r io.Reader, row func(sparqlRow)) error {
	dec := json.NewDecoder(r)
	if err := enterKey(dec, "results"); err != nil {
		return err
	}
	if err := enterKey(dec, "bindings"); err != nil {
		return err
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("read rows: %w", err)
	}
	if tok == nil {
		return nil
	}
	if got, ok := tok.(json.Delim); !ok || got != '[' {
		return fmt.Errorf("want [, got %v", tok)
	}
	cur := sparqlRow{}
	for dec.More() {
		clear(cur)
		if err := dec.Decode(&cur); err != nil {
			return fmt.Errorf("read row: %w", err)
		}
		row(cur)
	}
	return wantDelim(dec, ']')
}

// enterKey opens the object next in dec and reads past its members up to
// key, so key's value comes next.
func enterKey(dec *json.Decoder, key string) error {
	if err := wantDelim(dec, '{'); err != nil {
		return err
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("read key: %w", err)
		}
		if name, ok := tok.(string); ok && name == key {
			return nil
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return fmt.Errorf("skip %v: %w", tok, err)
		}
	}
	return fmt.Errorf("no %q in answer", key)
}

// wantDelim reads the next token and reports an error unless it is delim.
func wantDelim(dec *json.Decoder, delim json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("read %v: %w", delim, err)
	}
	if got, ok := tok.(json.Delim); !ok || got != delim {
		return fmt.Errorf("want %v, got %v", delim, tok)
	}
	return nil
}
