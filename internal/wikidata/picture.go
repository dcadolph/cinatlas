package wikidata

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/throttle"
)

// pictureWidth is the width, in pixels, of a place photo sized for a
// page-wide hero.
const pictureWidth = 1600

// pictureSpots caps how many of a place's most filmed spots are tried when
// the place's own image is not a photo.
const pictureSpots = 6

// maxCreditLen caps an author credit, since some Commons authors are long
// lists.
const maxCreditLen = 80

// notPhoto holds words that mark an image as a map, a flag, or a diagram
// rather than a photo of the place. A country's main image on Wikidata is
// usually one of these.
var notPhoto = []string{
	"map", "satellite", "topograph", "location", "locator", "flag", "relief",
	"cloud-free", "orthographic", "globe", "coat of arms", "seal of", "emblem",
	"montage", "collage", "logo", "diagram", "census",
}

// tagPattern matches an HTML tag in a Commons credit.
var tagPattern = regexp.MustCompile(`<[^>]*>`)

// Picture is a photo that shows a place, with the credit Wikimedia Commons
// asks a reuser to give.
type Picture struct {
	// URL is the image, sized for a page-wide hero.
	URL string
	// Page is the file's Commons page, which carries its author and license.
	Page string
	// Artist names the author in plain text, empty when Commons has none.
	Artist string
	// License is the short license name, such as CC BY-SA 4.0.
	License string
	// Subject names the spot shown when it is not the place asked about,
	// such as Tokyo for Japan.
	Subject string
}

// thumbSize matches the width in the address of a scaled Commons image.
var thumbSize = regexp.MustCompile(`/\d+px-`)

// Thumb returns the photo's address at card size, one of the widths Commons
// keeps ready. A photo served at its own size stays as it is.
func (p Picture) Thumb() string {
	return thumbSize.ReplaceAllString(p.URL, "/500px-")
}

// PlacePicturer finds a photo that shows a named place.
type PlacePicturer interface {
	Picture(ctx context.Context, place string) (*Picture, error)
}

// PlacePicturerFunc adapts a function to the PlacePicturer interface.
type PlacePicturerFunc func(ctx context.Context, place string) (*Picture, error)

// Picture calls the underlying function.
func (f PlacePicturerFunc) Picture(ctx context.Context, place string) (*Picture, error) {
	return f(ctx, place)
}

// Picture returns a photo for the named place: the place's own image when it
// is a photo, else the image of the spot inside it where the most titles were
// filmed, such as Tokyo for Japan, whose own image is a satellite view. It
// answers nil when nothing fits.
func (a *Atlas) Picture(ctx context.Context, place string) (*Picture, error) {
	place = strings.TrimSpace(place)
	if place == "" {
		return nil, nil
	}
	a.mu.RLock()
	data := a.data
	a.mu.RUnlock()
	var ids []string
	if data == nil {
		found, err := a.client.searchEntities(ctx, place)
		if err != nil {
			return nil, err
		}
		ids = found
	} else {
		choice, err := a.choosePlace(ctx, data, place)
		if err != nil {
			return nil, err
		}
		ids = choice.main
	}
	candidates := pictureCandidates(data, ids)
	if len(candidates) == 0 {
		return nil, nil
	}
	images, err := a.client.images(ctx, candidates)
	if err != nil {
		return nil, err
	}
	for i, id := range candidates {
		img, ok := images[id]
		if !ok || !isPhoto(img.file) {
			continue
		}
		pic, err := a.client.commonsPicture(ctx, img.file)
		if err != nil || pic == nil {
			return nil, err
		}
		if i > 0 {
			pic.Subject = img.label
		}
		return pic, nil
	}
	return nil, nil
}

// pictureCandidates returns the items worth trying for a place's photo, in
// order: the first search match where anything was filmed, then the spots
// inside it with the most titles. Without a copy, it is the first match.
func pictureCandidates(data *atlasData, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	if data == nil {
		return ids[:1]
	}
	for _, id := range ids {
		if len(data.places[id]) > 0 {
			return append([]string{id}, data.topSpots(id, pictureSpots)...)
		}
	}
	return nil
}

// topSpots returns the item ids of up to n spots inside a place, other than
// the place itself, with the most titles filmed at them first.
func (d *atlasData) topSpots(place string, n int) []string {
	type spotCount struct {
		id    string
		films int
	}
	var found []spotCount
	for i, spot := range d.Spots {
		if len(spot.Within) == 0 || spot.Within[0] == place || !slices.Contains(spot.Within, place) {
			continue
		}
		found = append(found, spotCount{id: spot.Within[0], films: d.spotFilms[i]})
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].films > found[j].films })
	out := make([]string, 0, min(n, len(found)))
	for _, s := range found[:min(n, len(found))] {
		out = append(out, s.id)
	}
	return out
}

// isPhoto reports whether a Commons file name looks like a photo: a JPEG or
// WebP whose name does not mark it as a map, a flag, or a diagram.
func isPhoto(file string) bool {
	name := strings.ToLower(file)
	if !strings.HasSuffix(name, ".jpg") && !strings.HasSuffix(name, ".jpeg") &&
		!strings.HasSuffix(name, ".webp") {
		return false
	}
	for _, word := range notPhoto {
		if strings.Contains(name, word) {
			return false
		}
	}
	return true
}

// itemImage is an item's main image on Wikidata.
type itemImage struct {
	// file is the Commons file name, without the "File:" prefix.
	file string
	// label is the item's readable name.
	label string
}

// images returns the main image of each item that has one, keyed by item id.
func (c *HTTPClient) images(ctx context.Context, ids []string) (map[string]itemImage, error) {
	values := make([]string, 0, len(ids))
	for _, id := range ids {
		values = append(values, "wd:"+id)
	}
	query := `SELECT ?item ?itemLabel ?img WHERE {
  VALUES ?item { ` + strings.Join(values, " ") + ` }
  ?item wdt:P18 ?img .
  SERVICE wikibase:label { bd:serviceParam wikibase:language "` + labelLanguages + `" . }
}`
	var out sparqlResponse
	if err := c.getJSON(ctx, c.endpoint, url.Values{"query": {query}, "format": {"json"}},
		"application/sparql-results+json", &out); err != nil {
		return nil, err
	}
	images := map[string]itemImage{}
	for _, row := range out.Results.Bindings {
		id := itemID(row["item"].Value)
		if _, ok := images[id]; ok {
			continue
		}
		file, err := url.PathUnescape(row["img"].Value[strings.LastIndex(row["img"].Value, "/")+1:])
		if err != nil || file == "" {
			continue
		}
		images[id] = itemImage{file: file, label: readableLabel(row["itemLabel"].Value)}
	}
	return images, nil
}

// commonsPicture returns a hero-sized URL and the credit for a Commons file,
// or nil when Commons does not know the file.
func (c *HTTPClient) commonsPicture(ctx context.Context, file string) (*Picture, error) {
	var out struct {
		Query struct {
			Pages []struct {
				ImageInfo []struct {
					ThumbURL       string `json:"thumburl"`
					DescriptionURL string `json:"descriptionurl"`
					ExtMetadata    map[string]struct {
						Value json.RawMessage `json:"value"`
					} `json:"extmetadata"`
				} `json:"imageinfo"`
			} `json:"pages"`
		} `json:"query"`
	}
	params := url.Values{
		"action": {"query"}, "titles": {"File:" + file}, "prop": {"imageinfo"},
		"iiprop": {"url|extmetadata"}, "iiurlwidth": {strconv.Itoa(pictureWidth)},
		"iiextmetadatafilter": {"Artist|LicenseShortName"},
		"format":              {"json"}, "formatversion": {"2"},
	}
	if err := c.getJSON(ctx, c.commonsEndpoint, params, "application/json", &out); err != nil {
		return nil, err
	}
	if len(out.Query.Pages) == 0 || len(out.Query.Pages[0].ImageInfo) == 0 {
		return nil, nil
	}
	info := out.Query.Pages[0].ImageInfo[0]
	if info.ThumbURL == "" {
		return nil, nil
	}
	text := func(key string) string {
		var s string
		if err := json.Unmarshal(info.ExtMetadata[key].Value, &s); err != nil {
			return ""
		}
		return plainCredit(s)
	}
	return &Picture{
		URL:     info.ThumbURL,
		Page:    info.DescriptionURL,
		Artist:  text("Artist"),
		License: text("LicenseShortName"),
	}, nil
}

// plainCredit turns a Commons credit, which may hold HTML links, into short
// plain text.
func plainCredit(s string) string {
	s = html.UnescapeString(tagPattern.ReplaceAllString(s, " "))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxCreditLen {
		s = strings.TrimSpace(string(r[:maxCreditLen-1])) + "…"
	}
	return s
}

// getJSON performs one GET with the given query parameters and decodes the
// JSON answer into out.
func (c *HTTPClient) getJSON(ctx context.Context, endpoint string, params url.Values,
	accept string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRequest, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return fmt.Errorf("%w: %w", ErrRequest,
			&RefusedError{Status: resp.StatusCode, Wait: throttle.PauseFor(resp.Header.Get("Retry-After"))})
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return nil
}
