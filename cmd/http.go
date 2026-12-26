package cmd

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/shotin"
	"github.com/dcadolph/cinatlas/internal/throttle"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/web"
	"github.com/dcadolph/cinatlas/internal/wikidata"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

// httpTimeout bounds every API request, cached or not.
const httpTimeout = 30 * time.Second

// defaultCacheTTL is how long cached API responses stay fresh.
const defaultCacheTTL = 24 * time.Hour

// wikimediaCacheTTL is how long Wikipedia and Wikidata answers stay fresh.
// Their articles and statements change slowly, and refetching them all every
// day runs into Wikimedia's rate limits.
const wikimediaCacheTTL = 7 * 24 * time.Hour

// wikidataHost is the Wikidata entity API host, which turns bursts away like
// Wikipedia does.
const wikidataHost = "www.wikidata.org"

// commonsHost is the Wikimedia Commons host, which place photos come from.
const commonsHost = "commons.wikimedia.org"

const (
	// commonsQueueWait is how long a photo lookup queues. A page is better
	// drawn without its photo than held up by one.
	commonsQueueWait = 3 * time.Second
	// commonsMaxPause caps the pause Commons may ask for.
	commonsMaxPause = 24 * time.Hour
)

// wikimediaHosts are the Wikimedia API hosts the app reads.
var wikimediaHosts = []string{
	wikipedia.Host, "query.wikidata.org", wikidataHost, commonsHost,
}

// watchCacheTTL is how long cached streaming availability stays fresh. It is
// the most perishable data the app reads, so it expires well before the rest.
const watchCacheTTL = 6 * time.Hour

// triggerCacheTTL is how long cached content trigger answers stay fresh. Crowd votes
// settle slowly, and the API allows only 5,000 lookups a month, so these keep far
// longer than other responses.
const triggerCacheTTL = 30 * 24 * time.Hour

// triggerCacheMaxBytes caps the content trigger cache, whose answers are small.
const triggerCacheMaxBytes = 64 << 20

// defaultCacheMaxMB caps the response cache size in megabytes, keeping it
// well under the small ephemeral disks hosting platforms give containers.
const defaultCacheMaxMB = 512

// cacheMinFree is the share of the cache volume's space and file slots the
// shared cache keeps free. A cap on the cache's own bytes did not stop the
// 3 GB volume from filling.
const cacheMinFree = 0.10

// newHTTPClient returns the shared HTTP client with the disk cache installed.
func newHTTPClient(opt options) *http.Client {
	cached, _ := newHTTPClients(opt)
	return cached
}

// directTimeout bounds one uncached request, which may read many long
// articles at once.
const directTimeout = 2 * time.Minute

// newHTTPClients returns the shared HTTP client with the disk cache
// installed, and a client over the same throttles without the cache, for
// bulk reads that would only crowd it. Wikipedia and Wikidata each get their
// own throttle under the cache, so only requests the cache cannot answer wait
// for a slot, and a pause one asks for leaves the other alone. Commons is asked
// one question at a time and given the whole wait it asks for. Every refusal
// from any source is logged beneath them.
func newHTTPClients(opt options) (*http.Client, *http.Client) {
	log := logutil.New(opt.LogLevel)
	refusals := refusalLog{base: http.DefaultTransport, log: log}
	commons := throttle.New(refusals, commonsHost).
		WithSlots(1).WithQueueWait(commonsQueueWait).WithMaxPause(commonsMaxPause)
	throttled := throttle.New(throttle.New(commons, wikipedia.Hosts), wikidataHost)
	opts := []httpcache.Option{
		httpcache.WithRefresh(opt.Refresh), httpcache.WithMaxBytes(cacheMaxBytes()),
		httpcache.WithMinFree(cacheMinFree), httpcache.WithLogger(log),
		httpcache.WithPathTTL("/watch/providers", watchCacheTTL),
		httpcache.WithBase(throttled),
	}
	for _, host := range wikimediaHosts {
		opts = append(opts, httpcache.WithHostTTL(host, wikimediaCacheTTL))
	}
	transport := httpcache.New(cacheDir(), cacheTTL(), opts...)
	return &http.Client{Timeout: httpTimeout, Transport: transport},
		&http.Client{Timeout: directTimeout, Transport: throttled}
}

// newTriggerHTTPClient returns the HTTP client for content trigger lookups: its own
// long-lived cache in a subdirectory, over a budget that keeps uncached requests
// under the API's per-minute limit. The separate directory keeps the main cache's
// shorter sweep from evicting these entries.
func newTriggerHTTPClient(opt options) *http.Client {
	dir := cacheDir()
	if dir != "" {
		dir = filepath.Join(dir, "doesthedogdie")
	}
	transport := httpcache.New(dir, triggerCacheTTL,
		httpcache.WithRefresh(opt.Refresh), httpcache.WithMaxBytes(triggerCacheMaxBytes),
		httpcache.WithBase(ddd.NewBudget(nil, ddd.DefaultPerMinute)))
	return &http.Client{Timeout: httpTimeout, Transport: transport}
}

// atlasFile names the saved copy of every filming location in the cache
// directory.
const atlasFile = "atlas.json.gz"

// backingFile names the saved article verdicts in the cache directory.
const backingFile = "backing.json.gz"

// adultFile names the saved adult verdicts in the cache directory.
const adultFile = "adult.json"

// newLocator returns the merged place-facts service over the shared HTTP
// client and TMDB client, and the atlas that answers which films were shot at
// a place. The atlas starts from its saved copy when there is one and asks
// Wikidata live until a copy loads.
func newLocator(h, direct *http.Client, finder locate.IMDBFinder) (*locate.Service, *wikidata.Atlas) {
	wd := wikidata.New(wikidata.WithHTTPClient(h))
	// Wikipedia gets a client over the same cache with no overall timeout: a
	// request may queue for a throttle slot, and the throttle bounds each
	// attempt once it has one.
	wp := wikipedia.New(wikipedia.WithHTTPClient(&http.Client{Transport: h.Transport}))
	var backingPath, adultPath string
	opts := []wikidata.AtlasOption{
		wikidata.WithWrongPairs(web.WrongPairs()), wikidata.WithConfirmedPairs(web.ConfirmedPairs()),
		wikidata.WithHeldPairs(web.HeldPairs()),
		wikidata.WithIncludes(web.PlaceIncludes()), wikidata.WithShotIn(shotin.Embedded),
	}
	if dir := cacheDir(); dir != "" {
		opts = append(opts, wikidata.WithAtlasFile(filepath.Join(dir, atlasFile)))
		backingPath = filepath.Join(dir, backingFile)
		adultPath = filepath.Join(dir, adultFile)
	}
	backing := wikipedia.NewBacking(wikipedia.New(wikipedia.WithHTTPClient(direct)), backingPath)
	if err := backing.Load(); err != nil {
		logutil.New("info").Warn("article verdicts load failed", "err", err)
	}
	opts = append(opts, wikidata.WithBacker(atlasBacker(backing)))
	if titles, ok := finder.(adultFlagger); ok {
		opts = append(opts, wikidata.WithAdultFinder(atlasAdult(titles), adultPath))
	}
	opts = append(opts, wikidata.WithTitleFinder(atlasTitles(finder)))
	atlas := wikidata.NewAtlas(wd, opts...)
	return locate.New(wd, atlas, wd, wp, wp, wd, finder, locate.WithStoredPlaces(storedPlaces(shotin.Default(), web.ConfirmedPairs()))), atlas
}

// storedPlaces answers a title's filming places from the category data built
// into the program. One its article does not back is marked, unless it is at
// or within the place of a confirmed pair.
func storedPlaces(index *shotin.Index, pairs []wikidata.ConfirmedPair) locate.StoredPlaces {
	confirmed := map[string][]string{}
	for _, p := range pairs {
		confirmed[p.IMDBID] = append(confirmed[p.IMDBID], p.Place)
	}
	return func(imdbID string) []model.Location {
		hits := index.For(imdbID)
		out := make([]model.Location, len(hits))
		for i, hit := range hits {
			loc := model.ResolvedLocation(hit.Place.Name, locate.CategorySource, hit.Place.Lat, hit.Place.Lon)
			loc.Item, loc.Wide, loc.SourceURL = hit.Place.Item, hit.Place.Wide, hit.Source.Link()
			loc.Also = hit.Also
			loc.CategoryOnly = hit.Backing != shotin.Backed &&
				!slices.ContainsFunc(confirmed[imdbID], func(place string) bool {
					return place == hit.Place.Item || slices.Contains(hit.Place.Within, place)
				})
			out[i] = loc
		}
		return out
	}
}

// atlasTitles answers the atlas's question whether TMDB has a title.
func atlasTitles(finder locate.IMDBFinder) wikidata.TitleFinder {
	return wikidata.TitleFinderFunc(func(ctx context.Context, imdbID string) (bool, error) {
		found, err := finder.FindByIMDB(ctx, imdbID)
		if errors.Is(err, tmdb.ErrNotFound) {
			return false, nil
		}
		return found != nil, err
	})
}

// adultFlagger tells whether TMDB flags a title adult.
type adultFlagger interface {
	// Adult reports the flag, or tmdb.ErrNotFound for a title TMDB lacks.
	Adult(ctx context.Context, imdbID string) (bool, error)
}

// The atlas checks new titles only when its finder is an adultFlagger.
var _ adultFlagger = (*tmdb.HTTPClient)(nil)

// atlasAdult answers the atlas's question about a new title from TMDB. A title
// TMDB lacks is not flagged, and is not settled either.
func atlasAdult(titles adultFlagger) wikidata.AdultFinder {
	return wikidata.AdultFinderFunc(func(ctx context.Context, imdbID string) (adult, settled bool, err error) {
		adult, err = titles.Adult(ctx, imdbID)
		if errors.Is(err, tmdb.ErrNotFound) {
			return false, false, nil
		}
		return adult, err == nil, err
	})
}

// atlasBacker checks the atlas's doubtful places against articles through b.
func atlasBacker(b *wikipedia.Backing) wikidata.Backer {
	return wikidata.BackerFunc(func(ctx context.Context, claims []wikidata.SetClaim) ([]wikidata.SetVerdict, error) {
		in := make([]wikipedia.Claim, len(claims))
		for i, c := range claims {
			in[i] = wikipedia.Claim{Article: c.Article, Wiki: c.Wiki, Place: c.Place, Label: c.Label}
		}
		verdicts, err := b.Backed(ctx, in)
		out := make([]wikidata.SetVerdict, len(verdicts))
		for i, v := range verdicts {
			out[i] = wikidata.SetVerdict{Known: v.Known, Backed: v.Backed, Named: v.Named,
				Mentioned: v.Mentioned, Contrast: v.Contrast.Stated, Instead: v.Contrast.Instead}
		}
		return out, err
	})
}

// cacheDir returns the response cache directory, honoring the env override.
// An empty string disables caching.
func cacheDir() string {
	if v := os.Getenv("CINATLAS_CACHE_DIR"); v != "" {
		return v
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "cinatlas")
}

// cacheTTL returns the cache freshness window, honoring the env override.
func cacheTTL() time.Duration {
	if v := os.Getenv("CINATLAS_CACHE_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return defaultCacheTTL
}

// cacheMaxBytes returns the cache size cap, honoring the env override in
// megabytes. Zero disables the cap.
func cacheMaxBytes() int64 {
	if v := os.Getenv("CINATLAS_CACHE_MAX_MB"); v != "" {
		if mb, err := strconv.Atoi(v); err == nil && mb >= 0 {
			return int64(mb) << 20
		}
	}
	return defaultCacheMaxMB << 20
}

// refusalLog is an http.RoundTripper that logs every answer asking the client
// to back off, with the wait the source names, so each upstream's real limit
// shows in the logs.
type refusalLog struct {
	// base performs the requests.
	base http.RoundTripper
	// log receives one line per refusal.
	log *slog.Logger
}

// RoundTrip performs the request and logs it when the source refused it.
func (r refusalLog) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		r.log.Warn("upstream refused request", "host", req.URL.Host, "path", req.URL.Path,
			"status", resp.StatusCode, "retryAfter", resp.Header.Get("Retry-After"))
	}
	return resp, nil
}
