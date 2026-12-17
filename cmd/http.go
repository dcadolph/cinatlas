package cmd

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/throttle"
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

// wikimediaHosts are the Wikimedia API hosts the app reads.
var wikimediaHosts = []string{
	wikipedia.Host, "query.wikidata.org", wikidataHost, "commons.wikimedia.org",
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
// Wikipedia and Wikidata each get their own throttle under the cache, so only
// requests the cache cannot answer wait for a slot, and a pause one asks for
// leaves the other alone. Every refusal from any source is logged beneath
// them.
func newHTTPClient(opt options) *http.Client {
	log := logutil.New(opt.LogLevel)
	refusals := refusalLog{base: http.DefaultTransport, log: log}
	throttled := throttle.New(throttle.New(refusals, wikipedia.Host), wikidataHost)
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
	return &http.Client{Timeout: httpTimeout, Transport: transport}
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

// newLocator returns the merged place-facts service over the shared HTTP
// client and TMDB client, and the atlas that answers which films were shot at
// a place. The atlas starts from its saved copy when there is one and asks
// Wikidata live until a copy loads.
func newLocator(h *http.Client, finder locate.IMDBFinder) (*locate.Service, *wikidata.Atlas) {
	wd := wikidata.New(wikidata.WithHTTPClient(h))
	// Wikipedia gets a client over the same cache with no overall timeout: a
	// request may queue for a throttle slot, and the throttle bounds each
	// attempt once it has one.
	wp := wikipedia.New(wikipedia.WithHTTPClient(&http.Client{Transport: h.Transport}))
	var opts []wikidata.AtlasOption
	if dir := cacheDir(); dir != "" {
		opts = append(opts, wikidata.WithAtlasFile(filepath.Join(dir, atlasFile)))
	}
	atlas := wikidata.NewAtlas(wd, opts...)
	return locate.New(wd, atlas, wd, wp, wp, wd, finder), atlas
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
