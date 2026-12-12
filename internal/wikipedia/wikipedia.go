// Package wikipedia mines filming locations from a film's English Wikipedia
// article: it finds the filming or production section, collects the place
// articles a sentence there names as where shooting happened, and resolves
// their coordinates in one batch call. Links without coordinates are dropped.
package wikipedia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/model"
)

// ErrRequest reports a failed or non-success API request.
var ErrRequest = errors.New("wikipedia: request failed")

// defaultEndpoint is the English Wikipedia action API.
const defaultEndpoint = "https://en.wikipedia.org/w/api.php"

// userAgent identifies cinatlas to the API, which Wikimedia asks of clients.
const userAgent = "cinatlas/0.1 (https://github.com/dcadolph/cinatlas)"

// maxPlaceTitles caps one coordinate batch, the API limit for normal clients.
const maxPlaceTitles = 50

// Wikipedia asks API clients to keep requests few and in series, and answers a
// burst with too many requests. These bound the client's share and its retries.
const (
	// maxInFlight caps concurrent requests across the client.
	maxInFlight = 2
	// maxRetries is how many times a turned-away request is tried again.
	maxRetries = 2
	// defaultRetryWait is the wait before a retry when Wikipedia names none.
	defaultRetryWait = time.Second
	// maxRetryWait caps the wait Wikipedia may ask for before a retry.
	maxRetryWait = 5 * time.Second
)

// sectionPattern matches section headings that describe where a film shot.
var sectionPattern = regexp.MustCompile(`(?i)^(filming|production|locations|filming locations|principal photography)`)

// SectionLocator mines filming locations from a Wikipedia article.
type SectionLocator interface {
	FilmingLocations(ctx context.Context, articleTitle string) ([]model.Location, error)
}

// SectionLocatorFunc adapts a function to the SectionLocator interface.
type SectionLocatorFunc func(ctx context.Context, articleTitle string) ([]model.Location, error)

// FilmingLocations calls the underlying function.
func (f SectionLocatorFunc) FilmingLocations(ctx context.Context, articleTitle string) ([]model.Location, error) {
	return f(ctx, articleTitle)
}

// Option configures an HTTPClient at construction time.
type Option func(*HTTPClient)

// WithHTTPClient sets the underlying HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *HTTPClient) { c.httpClient = h }
}

// WithEndpoint overrides the API endpoint, mainly for tests.
func WithEndpoint(endpoint string) Option {
	return func(c *HTTPClient) { c.endpoint = endpoint }
}

// HTTPClient talks to the Wikipedia action API.
type HTTPClient struct {
	// endpoint is the action API URL.
	endpoint string
	// httpClient performs the requests.
	httpClient *http.Client
	// slots bounds the requests in flight across every caller.
	slots chan struct{}
}

// New returns an HTTPClient with sensible defaults.
func New(opts ...Option) *HTTPClient {
	c := &HTTPClient{
		endpoint:   defaultEndpoint,
		httpClient: &http.Client{Timeout: 20 * time.Second},
		slots:      make(chan struct{}, maxInFlight),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// FilmingLocations returns coordinate-bearing places linked from the article's
// filming or production section. It returns nothing, without error, when the
// article has no such section.
func (c *HTTPClient) FilmingLocations(ctx context.Context, articleTitle string) ([]model.Location, error) {
	articleTitle = strings.TrimSpace(articleTitle)
	if articleTitle == "" {
		return nil, nil
	}
	section, heading, ok, err := c.filmingSection(ctx, articleTitle)
	if err != nil || !ok {
		return nil, err
	}
	titles, err := c.sectionLinks(ctx, articleTitle, section)
	if err != nil || len(titles) == 0 {
		return nil, err
	}
	if len(titles) > maxPlaceTitles {
		titles = titles[:maxPlaceTitles]
	}
	locations, err := c.coordinates(ctx, titles, false)
	if err != nil {
		return nil, err
	}
	link := ArticleURL(articleTitle, heading)
	for i := range locations {
		locations[i].SourceURL = link
	}
	return locations, nil
}

// ArticleURL links an English Wikipedia article, at the named section when
// one is given.
func ArticleURL(articleTitle, section string) string {
	link := "https://en.wikipedia.org/wiki/" + anchorText(articleTitle)
	if section = strings.TrimSpace(section); section != "" {
		link += "#" + anchorText(section)
	}
	return link
}

// anchorEscaper writes a title or heading the way Wikipedia links it:
// spaces become underscores, and only the characters that would break a
// link are escaped.
var anchorEscaper = strings.NewReplacer(" ", "_", "%", "%25", "?", "%3F", "#", "%23", `"`, "%22")

// anchorText writes a title or heading as it appears in a Wikipedia link.
func anchorText(s string) string {
	return anchorEscaper.Replace(strings.TrimSpace(s))
}

// filmingSection returns the index and heading of the first section whose
// heading looks like a filming or production section.
func (c *HTTPClient) filmingSection(ctx context.Context, articleTitle string) (string, string, bool, error) {
	var out struct {
		Parse struct {
			Sections []struct {
				Index string `json:"index"`
				Line  string `json:"line"`
			} `json:"sections"`
		} `json:"parse"`
	}
	q := url.Values{
		"action": {"parse"}, "page": {articleTitle}, "prop": {"sections"},
		"format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return "", "", false, err
	}
	for _, s := range out.Parse.Sections {
		if line := strings.TrimSpace(s.Line); sectionPattern.MatchString(line) {
			return s.Index, line, true, nil
		}
	}
	return "", "", false, nil
}

// sectionLinks returns the main-namespace article titles linked from a
// section whose sentence there names them as a place shooting happened.
func (c *HTTPClient) sectionLinks(ctx context.Context, articleTitle, section string) ([]string, error) {
	var out struct {
		Parse struct {
			Links []struct {
				NS     int    `json:"ns"`
				Title  string `json:"title"`
				Exists bool   `json:"exists"`
			} `json:"links"`
			Wikitext string `json:"wikitext"`
		} `json:"parse"`
	}
	q := url.Values{
		"action": {"parse"}, "page": {articleTitle}, "section": {section},
		"prop": {"links|wikitext"}, "format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return nil, err
	}
	filmed := filmedTitles(out.Parse.Wikitext)
	titles := make([]string, 0, len(out.Parse.Links))
	for _, l := range out.Parse.Links {
		if l.NS == 0 && l.Exists && filmed[l.Title] {
			titles = append(titles, l.Title)
		}
	}
	return titles, nil
}

// coordinates batch-resolves article titles to locations, keeping only titles
// that carry coordinates, in the order the titles were given. With follow set,
// a title that redirects resolves through to its target and keeps its
// target's name. Without it, such a title is dropped, which keeps out the
// links citations make through redirects, such as "OCLC (identifier)". A place
// too large to be a spot, by wideCoord, comes back marked wide.
func (c *HTTPClient) coordinates(ctx context.Context, titles []string, follow bool) ([]model.Location, error) {
	var out struct {
		Query struct {
			Normalized []redirect `json:"normalized"`
			Redirects  []redirect `json:"redirects"`
			Pages      []struct {
				Title     string `json:"title"`
				PageProps struct {
					Item string `json:"wikibase_item"`
				} `json:"pageprops"`
				Coordinates []struct {
					Lat  float64 `json:"lat"`
					Lon  float64 `json:"lon"`
					Type string  `json:"type"`
					Dim  meters  `json:"dim"`
				} `json:"coordinates"`
			} `json:"pages"`
		} `json:"query"`
	}
	q := url.Values{
		"action": {"query"}, "titles": {strings.Join(titles, "|")},
		"prop": {"coordinates|pageprops"}, "ppprop": {"wikibase_item"},
		"colimit": {"max"}, "coprop": {"type|dim"},
		"format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return nil, err
	}
	byTitle := make(map[string]model.Location, len(out.Query.Pages))
	for _, p := range out.Query.Pages {
		if len(p.Coordinates) == 0 {
			continue
		}
		co := p.Coordinates[0]
		loc := model.ResolvedLocation(p.Title, "wikipedia", co.Lat, co.Lon)
		loc.Wide = wideCoord(co.Type, int(co.Dim))
		loc.Item = p.PageProps.Item
		byTitle[p.Title] = loc
	}
	// The API returns pages in its own order and under their final titles;
	// follow each given title through its renames and restore the given order.
	renamed := make(map[string]string, len(out.Query.Normalized)+len(out.Query.Redirects))
	for _, r := range out.Query.Normalized {
		renamed[r.From] = r.To
	}
	if follow {
		for _, r := range out.Query.Redirects {
			renamed[r.From] = r.To
		}
	}
	locations := make([]model.Location, 0, len(byTitle))
	seen := make(map[string]bool, len(byTitle))
	for _, title := range titles {
		final := title
		for range 2 {
			if to, ok := renamed[final]; ok {
				final = to
			}
		}
		if loc, ok := byTitle[final]; ok && !seen[final] {
			seen[final] = true
			locations = append(locations, loc)
		}
	}
	return locations, nil
}

// redirect is one title the API renamed, by normalizing it or following a
// redirect page.
type redirect struct {
	// From is the title as asked.
	From string `json:"from"`
	// To is the title it became.
	To string `json:"to"`
}

// meters is a place's size from its coordinates. The API sends it as a
// string of digits, such as "10000".
type meters int

// UnmarshalJSON reads a size sent as a string or a number. A size it cannot
// read counts as unknown, zero, rather than failing the whole batch.
func (m *meters) UnmarshalJSON(b []byte) error {
	*m = 0
	text := strings.Trim(string(b), `"`)
	if n, err := strconv.Atoi(text); err == nil {
		*m = meters(n)
	}
	return nil
}

// wideDimMeters is the size, from a place's coordinates, above which a place
// is too large to show as one spot. Wikipedia gives a state or region with no
// size of its own exactly this much, so those stay spots, as counties are.
const wideDimMeters = 100_000

// wideCoord reports whether a place with Wikipedia coordinate type kind and
// size dim, in meters, is wide rather than a spot. A country always is, as on
// Wikidata. A city never is, since an editor's size for a city often spans
// its whole metro area. Anything else is wide past wideDimMeters, which takes
// in large states, seas, and islands.
func wideCoord(kind string, dim int) bool {
	switch kind {
	case "country":
		return true
	case "city":
		return false
	}
	return dim > wideDimMeters
}

// get performs one API GET and decodes the JSON body into out. At most
// maxInFlight requests run at once across the client, and a request Wikipedia
// turns away as too many or unavailable is retried up to maxRetries times
// after the wait it asks for. The slot stays held through the wait, so the
// whole client backs off rather than one caller.
func (c *HTTPClient) get(ctx context.Context, q url.Values, out any) error {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrRequest, ctx.Err())
	}
	defer func() { <-c.slots }()
	for attempt := 0; ; attempt++ {
		wait, err := c.getOnce(ctx, q, out)
		if wait < 0 || attempt == maxRetries {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%w: %w", ErrRequest, ctx.Err())
		}
	}
}

// getOnce performs one API GET. When Wikipedia answers too many requests or
// unavailable, it returns the wait before a retry along with the error;
// otherwise the wait is negative.
func (c *HTTPClient) getOnce(ctx context.Context, q url.Values, out any) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return -1, fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return -1, fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		return retryWait(resp.Header.Get("Retry-After")), fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return -1, fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return -1, fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return -1, nil
}

// retryWait reads a Retry-After header given in seconds, capped at
// maxRetryWait, and falls back to defaultRetryWait when it is missing or not a
// number of seconds.
func retryWait(header string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || secs < 0 {
		return defaultRetryWait
	}
	return min(time.Duration(secs)*time.Second, maxRetryWait)
}
