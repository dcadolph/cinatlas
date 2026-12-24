// Package httpcache is a caching http.RoundTripper. It stores successful GET
// responses on disk so repeat questions answer instantly and stay under API
// rate limits. Cache keys hash the request URL with the api_key parameter
// stripped, so entries survive key rotation and the key never shapes identity.
package httpcache

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// defaultMaxBytes caps the cache at 512 MB, comfortably under the small
// ephemeral disks hosting platforms give containers.
const defaultMaxBytes = 512 << 20

// defaultSweepEvery spaces sweeps a minute apart. A sweep lists every file
// in the cache, so sweeping after each store would slow every store as the
// cache grows.
const defaultSweepEvery = time.Minute

// tmpMaxAge is how long an orphaned temp file may linger before a sweep
// removes it. A healthy store renames its temp file within milliseconds.
const tmpMaxAge = time.Hour

const (
	// tmpPrefix starts the name of a file still being written.
	tmpPrefix = ".tmp-"
	// entryExt ends the name of every entry's file.
	entryExt = ".json"
	// sweepBatch is how many names a sweep reads at a time.
	sweepBatch = 512
)

// Option configures a Transport at construction time.
type Option func(*Transport)

// WithBase sets the transport that performs real requests.
func WithBase(base http.RoundTripper) Option {
	return func(t *Transport) { t.base = base }
}

// WithRefresh makes the transport bypass cache reads while still storing
// fresh responses, forcing a refetch.
func WithRefresh(refresh bool) Option {
	return func(t *Transport) { t.refresh = refresh }
}

// WithMaxBytes caps the space the cache's entries take on disk at n bytes,
// counting whole blocks, evicting oldest entries first. Zero or negative
// disables the cap.
func WithMaxBytes(n int64) Option {
	return func(t *Transport) { t.maxBytes = n }
}

// WithMinFree makes each sweep keep fraction of the cache volume's space and
// file slots free, evicting the oldest entries until it does. Counting the
// cache's own bytes cannot see a disk filled by block rounding, by running
// out of file slots, or by other files, so the volume itself is the measure.
// Zero or negative turns the check off, and so does a platform that cannot
// measure its volumes.
func WithMinFree(fraction float64) Option {
	return func(t *Transport) { t.minFree = fraction }
}

// WithLogger sets the logger sweeps report to. Sweeps run in the background
// for whichever request happened to trigger them, so they log here and not
// to that request's logger. The default discards output.
func WithLogger(log *slog.Logger) Option {
	return func(t *Transport) {
		if log != nil {
			t.log = log
		}
	}
}

// WithSweepEvery spaces sweeps at least d apart and runs them in the
// background. Zero or negative sweeps after every store before RoundTrip
// returns.
func WithSweepEvery(d time.Duration) Option {
	return func(t *Transport) { t.sweepEvery = d }
}

// WithPathTTL gives requests whose URL path ends in suffix their own freshness
// window, for data that goes stale faster than the rest. A path rule only
// shortens: a window longer than the one the URL's host has is clamped to it.
// Later rules for the same suffix replace earlier ones.
func WithPathTTL(suffix string, ttl time.Duration) Option {
	return func(t *Transport) {
		if suffix == "" || ttl <= 0 {
			return
		}
		if t.pathTTL == nil {
			t.pathTTL = make(map[string]time.Duration)
		}
		t.pathTTL[suffix] = ttl
	}
}

// WithHostTTL gives requests to host their own freshness window in place of
// the default, longer or shorter, for sources whose data changes at its own
// pace. Later rules for the same host replace earlier ones.
func WithHostTTL(host string, ttl time.Duration) Option {
	return func(t *Transport) {
		if host == "" || ttl <= 0 {
			return
		}
		if t.hostTTL == nil {
			t.hostTTL = make(map[string]time.Duration)
		}
		t.hostTTL[host] = ttl
	}
}

// Transport is a caching HTTP round tripper backed by a directory of files.
type Transport struct {
	// dir is the cache directory. Empty disables caching entirely.
	dir string
	// ttl is how long entries stay fresh unless a host or path rule says
	// otherwise.
	ttl time.Duration
	// hostTTL maps a URL host to its own freshness window.
	hostTTL map[string]time.Duration
	// pathTTL maps a URL path suffix to its own, shorter freshness window.
	pathTTL map[string]time.Duration
	// maxBytes bounds the space the directory's entries take on disk; zero or
	// negative means no cap.
	maxBytes int64
	// minFree is the fraction of the volume's space and file slots a sweep
	// keeps free; zero or negative means no floor.
	minFree float64
	// statVolume measures the volume holding the directory, overridable in
	// tests.
	statVolume func(dir string) (volume, error)
	// log receives what sweeps report.
	log *slog.Logger
	// refresh bypasses cache reads while still storing fresh responses.
	refresh bool
	// base performs the real requests.
	base http.RoundTripper
	// now returns the current time, overridable in tests.
	now func() time.Time
	// sweepEvery is the least time between sweeps; zero or negative sweeps
	// after every store, inline.
	sweepEvery time.Duration
	// nextSweep is the Unix nanosecond time before which stores skip sweeping.
	nextSweep atomic.Int64
	// answers is how many entries the last sweep left, or unswept.
	answers atomic.Int64
	// sweeping tracks background sweeps so tests can wait for them.
	sweeping sync.WaitGroup
	// sweepMu lets one goroutine sweep while concurrent stores skip it.
	sweepMu sync.Mutex
}

// New returns a Transport caching into dir with the given freshness window
// and the default size cap. An empty dir yields a passthrough transport that
// never caches.
func New(dir string, ttl time.Duration, opts ...Option) *Transport {
	t := &Transport{
		dir:        dir,
		ttl:        ttl,
		maxBytes:   defaultMaxBytes,
		sweepEvery: defaultSweepEvery,
		base:       http.DefaultTransport,
		now:        time.Now,
		statVolume: statVolume,
		log:        slog.New(slog.DiscardHandler),
	}
	t.answers.Store(unswept)
	for _, opt := range opts {
		opt(t)
	}
	return t
}

// RoundTrip serves fresh cached responses for GET requests and stores new
// successful ones. Anything else passes straight through to the base transport.
// Under StoredOnly nothing reaches the base transport.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if stored := storedFrom(req.Context()); stored != nil {
		return t.storedTrip(req, stored)
	}
	if t.dir == "" || req.Method != http.MethodGet {
		return t.base.RoundTrip(req)
	}
	log := logutil.FromContext(req.Context())
	path := t.entryPath(req.URL)
	if !t.refresh {
		if resp, ok := t.load(path, req); ok {
			log.Debug("cache hit", "host", req.URL.Host, "path", req.URL.Path)
			return resp, nil
		}
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("httpcache: read body: %w", err)
	}
	if !readable(req, body) {
		log.Warn("unreadable answer not cached", "host", req.URL.Host, "path", req.URL.Path)
	} else if err := t.store(path, resp, body); err != nil {
		log.Debug("cache store failed", "err", err)
	} else {
		log.Debug("cache store", "host", req.URL.Host, "path", req.URL.Path)
	}
	// A failed store sweeps too: a full disk fails every store, and only a
	// sweep can make room again.
	t.maybeSweep()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// readable reports whether body is what req asked for. An answer that is not
// JSON when only JSON was asked for is an upstream fault, and keeping it would
// repeat the fault and lose the older answer it replaced.
func readable(req *http.Request, body []byte) bool {
	return req.Header.Get("Accept") != "application/json" || json.Valid(body)
}

// storedTrip answers req from its cache entry whatever its age, and counts
// it as missing when there is none.
func (t *Transport) storedTrip(req *http.Request, stored *Stored) (*http.Response, error) {
	if t.dir != "" && req.Method == http.MethodGet {
		if resp, _, ok := t.read(t.entryPath(req.URL), req); ok {
			return resp, nil
		}
	}
	stored.missing.Add(1)
	return nil, ErrNotStored
}

// entryPath returns the file that holds the answer to u.
func (t *Transport) entryPath(u *url.URL) string {
	return filepath.Join(t.dir, cacheKey(u)+entryExt)
}

// maybeSweep sweeps when the interval since the last sweep has passed. The
// first store after start sweeps at once. The sweep runs in the background,
// so a store never waits on a listing of the whole cache.
func (t *Transport) maybeSweep() {
	now := t.now()
	if t.sweepEvery <= 0 {
		t.sweep(now)
		return
	}
	next := t.nextSweep.Load()
	at := now.UnixNano()
	if at < next || !t.nextSweep.CompareAndSwap(next, at+int64(t.sweepEvery)) {
		return
	}
	t.sweeping.Add(1)
	go func() {
		defer t.sweeping.Done()
		t.sweep(now)
	}()
}

// sweep deletes expired entries, stale temp files, and then the oldest
// entries until the directory fits the byte cap and the volume keeps its free
// floor, so the cache can never grow without bound and fill a host's disk. It
// runs after stores; when one sweep is already running, concurrent callers
// skip theirs. now is the time the store happened, which decides what has
// expired.
func (t *Transport) sweep(now time.Time) {
	if !t.sweepMu.TryLock() {
		return
	}
	defer t.sweepMu.Unlock()
	// A file name does not say which host it came from, so the sweep keeps
	// every entry for the longest window any host has. Loads still enforce
	// each entry's own window, and the byte cap evicts oldest first.
	keep := t.longestTTL()
	// cacheFile is what choosing entries to evict needs, and no more: a sweep
	// sees every file, and there can be hundreds of thousands.
	type cacheFile struct {
		// mod is the Unix nanosecond time the entry was stored.
		mod int64
		// size counts its bytes toward the cap.
		size int64
	}
	var files []cacheFile
	var total int64
	t.eachFile(func(path string, info os.FileInfo) {
		age := now.Sub(info.ModTime())
		if strings.HasPrefix(info.Name(), tmpPrefix) {
			if age > tmpMaxAge {
				_ = os.Remove(path)
			}
			return
		}
		if age > keep {
			_ = os.Remove(path)
			return
		}
		size := diskSize(info)
		files = append(files, cacheFile{mod: info.ModTime().UnixNano(), size: size})
		total += size
	})
	t.answers.Store(int64(len(files)))
	room, needBytes, needFiles := t.shortfall()
	short := needBytes > 0 || needFiles > 0
	if t.maxBytes > 0 {
		needBytes = max(needBytes, total-t.maxBytes)
	}
	if needBytes <= 0 && needFiles <= 0 {
		return
	}
	slices.SortFunc(files, func(a, b cacheFile) int { return cmp.Compare(a.mod, b.mod) })
	// Everything older than newest goes, and of those stored at that very
	// moment as many as it takes.
	var newest, bytes, count int64
	for _, f := range files {
		if bytes >= needBytes && count >= needFiles {
			break
		}
		newest = f.mod
		bytes += f.size
		count++
	}
	evicted := 0
	t.eachFile(func(path string, info os.FileInfo) {
		mod := info.ModTime().UnixNano()
		if strings.HasPrefix(info.Name(), tmpPrefix) || mod > newest || mod == newest && needBytes <= 0 && needFiles <= 0 {
			return
		}
		size := diskSize(info)
		if os.Remove(path) == nil {
			needBytes -= size
			needFiles--
			evicted++
		}
	})
	t.answers.Add(-int64(evicted))
	if short {
		t.log.Warn("cache volume low on room: evicted oldest entries", "evicted", evicted,
			"still_short_bytes", max(needBytes, 0), "still_short_files", max(needFiles, 0),
			"slots", room.totalFiles, "slots_free", room.freeFiles, "bytes", room.totalBytes, "bytes_free", room.freeBytes)
	}
}

// isEntry reports whether name is an entry's file, which is named for a hash.
// Other files kept in the directory are never the sweep's to remove.
func isEntry(name string) bool {
	return len(name) == hex.EncodedLen(sha256.Size)+len(entryExt) && strings.HasSuffix(name, entryExt)
}

// eachFile calls visit with every entry and temp file in the directory,
// reading sweepBatch names at a time so the whole listing is never held.
func (t *Transport) eachFile(visit func(path string, info os.FileInfo)) {
	dir, err := os.Open(t.dir)
	if err != nil {
		return
	}
	defer func() { _ = dir.Close() }()
	for {
		dirents, err := dir.ReadDir(sweepBatch)
		for _, d := range dirents {
			if !strings.HasPrefix(d.Name(), tmpPrefix) && !isEntry(d.Name()) {
				continue
			}
			if info, err := d.Info(); err == nil {
				visit(filepath.Join(t.dir, d.Name()), info)
			}
		}
		if err != nil || len(dirents) == 0 {
			return
		}
	}
}

// shortfall returns how many bytes and file slots the sweep must free to keep
// the volume's free floor, and the volume as it was measured. All are zero when
// there is no floor or the volume cannot be measured.
func (t *Transport) shortfall() (v volume, bytes, files int64) {
	if t.minFree <= 0 {
		return volume{}, 0, 0
	}
	v, err := t.statVolume(t.dir)
	if err != nil {
		t.log.Debug("cache volume not measured: keeping to the byte cap", "err", err)
		return volume{}, 0, 0
	}
	bytes, files = v.shortfall(t.minFree)
	return v, bytes, files
}

// load reads a cache file and rebuilds the response. It reports false for
// missing, corrupt, or expired entries.
func (t *Transport) load(path string, req *http.Request) (*http.Response, bool) {
	resp, savedAt, ok := t.read(path, req)
	if !ok || t.now().Sub(savedAt) > t.ttlFor(req.URL) {
		return nil, false
	}
	return resp, true
}

// read reads a cache file, however old, and rebuilds the response. It returns
// when the entry was stored, and false for a missing or corrupt one.
func (t *Transport) read(path string, req *http.Request) (*http.Response, time.Time, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	var e entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, time.Time{}, false
	}
	header := http.Header{}
	if e.ContentType != "" {
		header.Set("Content-Type", e.ContentType)
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status)),
		StatusCode:    e.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(e.Body)),
		ContentLength: int64(len(e.Body)),
		Request:       req,
	}, e.SavedAt, true
}

// ttlFor returns the freshness window for the URL: the host's window, or the
// default when the host has none, shortened by the shortest matching path rule.
func (t *Transport) ttlFor(u *url.URL) time.Duration {
	ttl := t.ttl
	if d, ok := t.hostTTL[u.Host]; ok {
		ttl = d
	}
	for suffix, d := range t.pathTTL {
		if d < ttl && strings.HasSuffix(u.Path, suffix) {
			ttl = d
		}
	}
	return ttl
}

// longestTTL returns the longest freshness window any entry can have.
func (t *Transport) longestTTL() time.Duration {
	longest := t.ttl
	for _, d := range t.hostTTL {
		longest = max(longest, d)
	}
	return longest
}

// store writes a cache entry atomically via a temp file rename.
func (t *Transport) store(path string, resp *http.Response, body []byte) error {
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(entry{
		SavedAt:     t.now(),
		Status:      resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        body,
	})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(t.dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// cacheKey hashes the URL with the api_key parameter stripped and the query
// re-encoded in sorted order, so parameter order never splits entries.
func cacheKey(u *url.URL) string {
	q := u.Query()
	q.Del("api_key")
	c := *u
	c.RawQuery = q.Encode()
	sum := sha256.Sum256([]byte(c.String()))
	return hex.EncodeToString(sum[:])
}

// entry is the on-disk form of one cached response.
type entry struct {
	// SavedAt is when the response was stored.
	SavedAt time.Time `json:"savedAt"`
	// Status is the upstream HTTP status code.
	Status int `json:"status"`
	// ContentType is the upstream Content-Type header value.
	ContentType string `json:"contentType"`
	// Body is the raw response body.
	Body []byte `json:"body"`
}
