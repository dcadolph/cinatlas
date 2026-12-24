package httpcache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// newBackend returns a test server that counts hits and serves the given response.
func newBackend(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// get performs one GET through the transport and returns the body.
func get(t *testing.T, rt http.RoundTripper, rawURL string) string {
	t.Helper()
	client := &http.Client{Transport: rt}
	resp, err := client.Get(rawURL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(b)
}

// entryCap returns a byte cap that fits two and a half cache entries of
// roughly entryBytes each, as the sweep counts them: in whole disk blocks.
func entryCap(t *testing.T, entryBytes int) int64 {
	t.Helper()
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(probe, []byte(strings.Repeat("a", entryBytes)), 0o644); err != nil {
		t.Fatalf("write probe: %v", err)
	}
	info, err := os.Stat(probe)
	if err != nil {
		t.Fatalf("stat probe: %v", err)
	}
	return diskSize(info) * 5 / 2
}

// TestHitServesFromCache checks the second identical GET never reaches the backend.
func TestHitServesFromCache(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, `{"ok":true}`)
	tr := New(t.TempDir(), time.Hour)
	u := srv.URL + "/search/movie?query=heat"
	for range 2 {
		if got := get(t, tr, u); got != `{"ok":true}` {
			t.Fatalf("body = %q, want ok json", got)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("backend hits = %d, want 1", n)
	}
}

// TestExpiredEntryRefetches checks entries past the TTL fall back to the backend.
func TestExpiredEntryRefetches(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	tr := New(t.TempDir(), time.Hour)
	get(t, tr, srv.URL)
	tr.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	get(t, tr, srv.URL)
	if n := hits.Load(); n != 2 {
		t.Errorf("backend hits = %d, want 2", n)
	}
}

// TestKeyIgnoresAPIKey checks requests differing only by api_key share one entry.
func TestKeyIgnoresAPIKey(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	tr := New(t.TempDir(), time.Hour)
	get(t, tr, srv.URL+"/movie?api_key=aaa&query=heat")
	get(t, tr, srv.URL+"/movie?api_key=bbb&query=heat")
	if n := hits.Load(); n != 1 {
		t.Errorf("backend hits = %d, want 1", n)
	}
}

// TestRefreshBypassesRead checks refresh refetches but still updates the cache.
func TestRefreshBypassesRead(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	dir := t.TempDir()
	plain := New(dir, time.Hour)
	forced := New(dir, time.Hour, WithRefresh(true))
	get(t, plain, srv.URL)
	get(t, forced, srv.URL)
	if n := hits.Load(); n != 2 {
		t.Fatalf("backend hits after refresh = %d, want 2", n)
	}
	get(t, plain, srv.URL)
	if n := hits.Load(); n != 2 {
		t.Errorf("backend hits after re-read = %d, want 2", n)
	}
}

// TestNonGetNotCached checks POST requests always pass through.
func TestNonGetNotCached(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	client := &http.Client{Transport: New(t.TempDir(), time.Hour)}
	for range 2 {
		resp, err := client.Post(srv.URL, "text/plain", strings.NewReader("x"))
		if err != nil {
			t.Fatalf("post: %v", err)
		}
		_ = resp.Body.Close()
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("backend hits = %d, want 2", n)
	}
}

// TestNon200NotCached checks failed responses are never stored.
func TestNon200NotCached(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusInternalServerError, "boom")
	tr := New(t.TempDir(), time.Hour)
	get(t, tr, srv.URL)
	get(t, tr, srv.URL)
	if n := hits.Load(); n != 2 {
		t.Errorf("backend hits = %d, want 2", n)
	}
}

// TestCorruptEntryIsMiss checks unreadable cache files fall back to the backend.
func TestCorruptEntryIsMiss(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	dir := t.TempDir()
	tr := New(dir, time.Hour)
	get(t, tr, srv.URL)
	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	path := filepath.Join(dir, cacheKey(parsed)+".json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatalf("corrupt entry: %v", err)
	}
	get(t, tr, srv.URL)
	if n := hits.Load(); n != 2 {
		t.Errorf("backend hits = %d, want 2", n)
	}
}

// TestEmptyDirPassthrough checks an empty cache dir disables caching cleanly.
func TestEmptyDirPassthrough(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	tr := New("", time.Hour)
	get(t, tr, srv.URL)
	get(t, tr, srv.URL)
	if n := hits.Load(); n != 2 {
		t.Errorf("backend hits = %d, want 2", n)
	}
}

// TestSweepEvictsOldestOverCap checks the byte cap holds by dropping the
// oldest entries first, so the cache can never fill a small disk.
func TestSweepEvictsOldestOverCap(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("a", 1000)
	srv, hits := newBackend(t, http.StatusOK, body)
	dir := t.TempDir()
	// Roughly 1.4 KB per stored entry; the cap fits two entries, not three.
	tr := New(dir, time.Hour, WithMaxBytes(entryCap(t, 1400)), WithSweepEvery(0))

	backdate := func(rawURL string, age time.Duration) {
		parsed, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(dir, cacheKey(parsed)+".json"), when, when); err != nil {
			t.Fatalf("backdate: %v", err)
		}
	}
	get(t, tr, srv.URL+"/a")
	backdate(srv.URL+"/a", 30*time.Minute)
	get(t, tr, srv.URL+"/b")
	backdate(srv.URL+"/b", 20*time.Minute)
	get(t, tr, srv.URL+"/c")

	// The oldest entry is gone, so /a refetches. Storing it sweeps again,
	// which evicts /b as the new oldest, while the newest entry stays cached.
	get(t, tr, srv.URL+"/a")
	if n := hits.Load(); n != 4 {
		t.Errorf("backend hits after eviction = %d, want 4", n)
	}
	get(t, tr, srv.URL+"/c")
	if n := hits.Load(); n != 4 {
		t.Errorf("backend hits after cached read = %d, want 4", n)
	}
}

// TestSweepRemovesExpiredAndTemps checks expired entries and stale temp files
// are deleted from disk instead of lingering forever.
func TestSweepRemovesExpiredAndTemps(t *testing.T) {
	t.Parallel()
	srv, _ := newBackend(t, http.StatusOK, "x")
	dir := t.TempDir()
	tr := New(dir, time.Hour, WithSweepEvery(0))

	get(t, tr, srv.URL+"/old")
	parsed, err := url.Parse(srv.URL + "/old")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	oldPath := filepath.Join(dir, cacheKey(parsed)+".json")
	stale := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(oldPath, stale, stale); err != nil {
		t.Fatalf("backdate entry: %v", err)
	}
	tmpPath := filepath.Join(dir, ".tmp-orphan")
	if err := os.WriteFile(tmpPath, []byte("x"), 0o644); err != nil {
		t.Fatalf("write temp: %v", err)
	}
	if err := os.Chtimes(tmpPath, stale, stale); err != nil {
		t.Fatalf("backdate temp: %v", err)
	}

	get(t, tr, srv.URL+"/fresh")
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Errorf("expired entry still on disk: %v", err)
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Errorf("orphaned temp still on disk: %v", err)
	}
}

// TestSweepThrottled checks stores inside the sweep interval skip the sweep,
// so the cache may run over its cap briefly, and the first store after the
// interval brings it back under.
func TestSweepThrottled(t *testing.T) {
	t.Parallel()
	srv, _ := newBackend(t, http.StatusOK, strings.Repeat("a", 1000))
	dir := t.TempDir()
	// Roughly 1.4 KB per stored entry; the cap fits two entries, not three.
	tr := New(dir, 24*time.Hour, WithMaxBytes(entryCap(t, 1400)), WithSweepEvery(time.Minute))
	var offset atomic.Int64
	start := time.Now()
	tr.now = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	count := func() int {
		t.Helper()
		tr.sweeping.Wait()
		entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
		if err != nil {
			t.Fatalf("glob: %v", err)
		}
		return len(entries)
	}

	// The first store sweeps in the background. Let it end before the cap is
	// passed, or a late sweep evicts an entry.
	for _, p := range []string{"/a", "/b", "/c"} {
		get(t, tr, srv.URL+p)
		tr.sweeping.Wait()
	}
	if n := count(); n != 3 {
		t.Errorf("entries inside the interval = %d, want 3", n)
	}
	offset.Store(int64(2 * time.Minute))
	get(t, tr, srv.URL+"/d")
	if n := count(); n != 2 {
		t.Errorf("entries after the interval = %d, want 2", n)
	}
}

// TestPathTTL checks a path rule shortens freshness only for matching paths,
// and a rule longer than the default is clamped to it.
func TestPathTTL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path     string
		RuleTTL  time.Duration
		Age      time.Duration
		WantHits int64
	}{{ // Test 0: Matching path past its rule refetches.
		Path: "/movie/1/watch/providers", RuleTTL: time.Hour, Age: 2 * time.Hour, WantHits: 2,
	}, { // Test 1: Matching path inside its rule is a hit.
		Path: "/movie/1/watch/providers", RuleTTL: 3 * time.Hour, Age: 2 * time.Hour, WantHits: 1,
	}, { // Test 2: Other paths keep the default window.
		Path: "/movie/1", RuleTTL: time.Hour, Age: 2 * time.Hour, WantHits: 1,
	}, { // Test 3: A rule longer than the default is clamped to it.
		Path: "/movie/1/watch/providers", RuleTTL: 48 * time.Hour, Age: 25 * time.Hour, WantHits: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv, hits := newBackend(t, http.StatusOK, "x")
			tr := New(t.TempDir(), 24*time.Hour, WithPathTTL("/watch/providers", test.RuleTTL))
			get(t, tr, srv.URL+test.Path)
			tr.now = func() time.Time { return time.Now().Add(test.Age) }
			get(t, tr, srv.URL+test.Path)
			if n := hits.Load(); n != test.WantHits {
				t.Errorf("backend hits = %d, want %d", n, test.WantHits)
			}
		})
	}
}

// TestHostTTL checks a host rule replaces the default window in either
// direction, only for its host, and that a path rule still shortens it.
func TestHostTTL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path     string
		HostRule bool
		HostTTL  time.Duration
		Age      time.Duration
		WantHits int64
	}{{ // Test 0: A longer host window keeps an entry past the default.
		Path: "/w/api.php", HostRule: true, HostTTL: 7 * 24 * time.Hour, Age: 48 * time.Hour, WantHits: 1,
	}, { // Test 1: The longer host window still ends.
		Path: "/w/api.php", HostRule: true, HostTTL: 7 * 24 * time.Hour, Age: 8 * 24 * time.Hour, WantHits: 2,
	}, { // Test 2: A shorter host window expires before the default.
		Path: "/w/api.php", HostRule: true, HostTTL: time.Hour, Age: 2 * time.Hour, WantHits: 2,
	}, { // Test 3: Another host keeps the default window.
		Path: "/w/api.php", HostRule: false, HostTTL: 7 * 24 * time.Hour, Age: 48 * time.Hour, WantHits: 2,
	}, { // Test 4: A path rule shortens the host window.
		Path: "/movie/1/watch/providers", HostRule: true, HostTTL: 7 * 24 * time.Hour, Age: 2 * time.Hour,
		WantHits: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv, hits := newBackend(t, http.StatusOK, "x")
			host := "other.example"
			if test.HostRule {
				host = srv.Listener.Addr().String()
			}
			tr := New(t.TempDir(), 24*time.Hour, WithHostTTL(host, test.HostTTL),
				WithPathTTL("/watch/providers", time.Hour))
			get(t, tr, srv.URL+test.Path)
			tr.now = func() time.Time { return time.Now().Add(test.Age) }
			get(t, tr, srv.URL+test.Path)
			if n := hits.Load(); n != test.WantHits {
				t.Errorf("backend hits = %d, want %d", n, test.WantHits)
			}
		})
	}
}

// TestSweepKeepsLongestWindow checks the sweep keeps an entry past the
// default window while a host rule allows longer, and removes it after.
func TestSweepKeepsLongestWindow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Age      time.Duration
		WantKept bool
	}{{ // Test 0: Older than the default, inside the host window.
		Age: 3 * time.Hour, WantKept: true,
	}, { // Test 1: Older than every window.
		Age: 6 * time.Hour, WantKept: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv, _ := newBackend(t, http.StatusOK, "x")
			dir := t.TempDir()
			tr := New(dir, time.Hour, WithSweepEvery(0), WithHostTTL("other.example", 5*time.Hour))
			get(t, tr, srv.URL+"/old")
			parsed, err := url.Parse(srv.URL + "/old")
			if err != nil {
				t.Fatalf("parse url: %v", err)
			}
			oldPath := filepath.Join(dir, cacheKey(parsed)+".json")
			stale := time.Now().Add(-test.Age)
			if err := os.Chtimes(oldPath, stale, stale); err != nil {
				t.Fatalf("backdate entry: %v", err)
			}
			get(t, tr, srv.URL+"/fresh")
			_, err = os.Stat(oldPath)
			if kept := err == nil; kept != test.WantKept {
				t.Errorf("entry kept = %v, want %v (stat err %v)", kept, test.WantKept, err)
			}
		})
	}
}

// TestSweepCountsDiskBlocks checks the cap counts the blocks entries take on
// disk, not their bytes: three tiny entries hold three blocks, so a cap of two
// and a half blocks keeps only two of them.
func TestSweepCountsDiskBlocks(t *testing.T) {
	t.Parallel()
	srv, hits := newBackend(t, http.StatusOK, "x")
	dir := t.TempDir()
	tr := New(dir, time.Hour, WithMaxBytes(entryCap(t, 1)), WithSweepEvery(0))
	for _, p := range []string{"/a", "/b", "/c"} {
		get(t, tr, srv.URL+p)
	}
	entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if diff := cmp.Diff(2, len(entries)); diff != "" {
		t.Errorf("entries kept mismatch (-want +got):\n%s", diff)
	}
	if n := hits.Load(); n != 3 {
		t.Errorf("backend hits = %d, want 3", n)
	}
}

// TestSweepKeepsVolumeFree checks the sweep evicts the oldest entries until
// the volume holds its free floor of space and file slots, and leaves the
// cache alone when there is no floor or the volume cannot be measured.
func TestSweepKeepsVolumeFree(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantKept []string
		StatErr  error
		Volume   volume
		MinFree  float64
	}{{ // Test 0: Room to spare keeps every entry.
		Volume:   volume{freeBytes: 500, totalBytes: 1000, freeFiles: 50, totalFiles: 100},
		MinFree:  0.1,
		WantKept: []string{"/a", "/b", "/c"},
	}, { // Test 1: Two slots short evicts the two oldest entries.
		Volume:   volume{freeBytes: 500, totalBytes: 1000, freeFiles: 8, totalFiles: 100},
		MinFree:  0.1,
		WantKept: []string{"/c"},
	}, { // Test 2: One byte short evicts only the oldest entry.
		Volume:   volume{freeBytes: 99, totalBytes: 1000, freeFiles: 50, totalFiles: 100},
		MinFree:  0.1,
		WantKept: []string{"/b", "/c"},
	}, { // Test 3: A full volume evicts every entry it can.
		Volume:   volume{freeBytes: 0, totalBytes: 1 << 40, freeFiles: 0, totalFiles: 100},
		MinFree:  0.1,
		WantKept: nil,
	}, { // Test 4: No floor ignores a full volume.
		Volume:   volume{freeBytes: 0, totalBytes: 1000, freeFiles: 0, totalFiles: 100},
		MinFree:  0,
		WantKept: []string{"/a", "/b", "/c"},
	}, { // Test 5: A volume that cannot be measured keeps every entry.
		StatErr:  errors.ErrUnsupported,
		MinFree:  0.1,
		WantKept: []string{"/a", "/b", "/c"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv, _ := newBackend(t, http.StatusOK, "x")
			dir := t.TempDir()
			tr := New(dir, time.Hour, WithMaxBytes(0), WithSweepEvery(0))
			paths := []string{"/a", "/b", "/c"}
			for i, p := range paths {
				get(t, tr, srv.URL+p)
				when := time.Now().Add(time.Duration(i-len(paths)) * time.Minute)
				if err := os.Chtimes(entryPath(t, dir, srv.URL+p), when, when); err != nil {
					t.Fatalf("backdate: %v", err)
				}
			}
			tr.minFree = test.MinFree
			tr.statVolume = func(string) (volume, error) { return test.Volume, test.StatErr }
			tr.sweep(time.Now())
			var kept []string
			for _, p := range paths {
				if _, err := os.Stat(entryPath(t, dir, srv.URL+p)); err == nil {
					kept = append(kept, p)
				}
			}
			if diff := cmp.Diff(test.WantKept, kept, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("kept mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFailedStoreStillSweeps checks a store that cannot write still runs the
// sweep, since on a full disk every store fails and only a sweep makes room.
func TestFailedStoreStillSweeps(t *testing.T) {
	t.Parallel()
	srv, _ := newBackend(t, http.StatusOK, "x")
	dir := t.TempDir()
	tr := New(dir, time.Hour, WithMinFree(0.1), WithSweepEvery(0))
	var sweeps atomic.Int64
	tr.statVolume = func(string) (volume, error) {
		sweeps.Add(1)
		return volume{freeBytes: 1, totalBytes: 1, freeFiles: 1, totalFiles: 1}, nil
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if got := get(t, tr, srv.URL+"/a"); got != "x" {
		t.Errorf("body = %q, want %q", got, "x")
	}
	if diff := cmp.Diff(int64(1), sweeps.Load()); diff != "" {
		t.Errorf("sweeps mismatch (-want +got):\n%s", diff)
	}
}

// TestVolumeShortfall checks the bytes and file slots a volume must free to
// keep a fraction of each free.
func TestVolumeShortfall(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Volume    volume
		Fraction  float64
		WantBytes int64
		WantFiles int64
	}{{ // Test 0: Enough room needs nothing.
		Volume: volume{freeBytes: 300, totalBytes: 1000, freeFiles: 30, totalFiles: 100}, Fraction: 0.1,
	}, { // Test 1: Exactly at the floor needs nothing.
		Volume: volume{freeBytes: 100, totalBytes: 1000, freeFiles: 10, totalFiles: 100}, Fraction: 0.1,
	}, { // Test 2: Below the floor needs the difference.
		Volume: volume{freeBytes: 40, totalBytes: 1000, freeFiles: 3, totalFiles: 100}, Fraction: 0.1,
		WantBytes: 60, WantFiles: 7,
	}, { // Test 3: An empty volume report needs nothing.
		Fraction: 0.1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			bytes, files := test.Volume.shortfall(test.Fraction)
			if diff := cmp.Diff([2]int64{test.WantBytes, test.WantFiles}, [2]int64{bytes, files}); diff != "" {
				t.Errorf("shortfall mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestStatVolume checks the live measure of a real directory reports a
// filesystem with room in it.
func TestStatVolume(t *testing.T) {
	t.Parallel()
	v, err := statVolume(t.TempDir())
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("platform cannot measure volumes")
	}
	if err != nil {
		t.Fatalf("statVolume: %v", err)
	}
	if v.totalBytes == 0 || v.freeBytes > v.totalBytes || v.freeFiles > v.totalFiles {
		t.Errorf("implausible volume: %+v", v)
	}
}

// entryPath returns the cache file path for a URL in dir.
func entryPath(t *testing.T, dir, rawURL string) string {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	return filepath.Join(dir, cacheKey(parsed)+".json")
}

// TestSweepWarnsOnTransportLogger checks an eviction for the free floor is
// reported to the transport's own logger, since the request that triggered
// the sweep often carries none.
func TestSweepWarnsOnTransportLogger(t *testing.T) {
	t.Parallel()
	srv, _ := newBackend(t, http.StatusOK, "x")
	var out bytes.Buffer
	tr := New(t.TempDir(), time.Hour, WithMinFree(0.1), WithSweepEvery(0),
		WithLogger(slog.New(slog.NewTextHandler(&out, nil))))
	tr.statVolume = func(string) (volume, error) {
		return volume{freeBytes: 500, totalBytes: 1000, freeFiles: 0, totalFiles: 100}, nil
	}
	get(t, tr, srv.URL+"/a")
	got := out.String()
	for _, want := range []string{"level=WARN", "cache volume low on room", "evicted=1",
		"slots=100 slots_free=0 bytes=1000 bytes_free=500"} {
		if !strings.Contains(got, want) {
			t.Errorf("log missing %q:\n%s", want, got)
		}
	}
}

// TestSweepManyBatches checks that a sweep of more files than one batch evicts
// the oldest entries, only as many as it must, and leaves other files alone.
func TestSweepManyBatches(t *testing.T) {
	t.Parallel()
	const entries, extra = 2*sweepBatch + 100, 300
	tests := []struct {
		// Same gives every entry one time instead of a second apart.
		Same bool
	}{{ // Test 0: Each entry a second newer than the last.
		Same: false,
	}, { // Test 1: All stored at one moment.
		Same: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			now := time.Now()
			start := now.Add(-30 * time.Minute)
			name := func(i int) string { return filepath.Join(dir, fmt.Sprintf("%064x.json", i*7919%entries)) }
			var size int64
			for i := range entries {
				if err := os.WriteFile(name(i), []byte("x"), 0o644); err != nil {
					t.Fatalf("write entry: %v", err)
				}
				when := start
				if !test.Same {
					when = start.Add(time.Duration(i) * time.Second)
				}
				if err := os.Chtimes(name(i), when, when); err != nil {
					t.Fatalf("backdate entry: %v", err)
				}
				info, err := os.Stat(name(i))
				if err != nil {
					t.Fatalf("stat entry: %v", err)
				}
				size = diskSize(info)
			}
			other := filepath.Join(dir, "prompts.history")
			if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
				t.Fatalf("write other file: %v", err)
			}
			New(dir, time.Hour, WithMaxBytes((entries-extra)*size)).sweep(now)
			left := 0
			for i := range entries {
				_, err := os.Stat(name(i))
				if err == nil {
					left++
				}
				if kept := err == nil; !test.Same && kept != (i >= extra) {
					t.Fatalf("entry %d kept = %v, want %v", i, kept, i >= extra)
				}
			}
			if left != entries-extra {
				t.Errorf("entries left = %d, want %d", left, entries-extra)
			}
			if _, err := os.Stat(other); err != nil {
				t.Errorf("other file: %v", err)
			}
		})
	}
}

// TestUnreadableNotCached checks an answer that is not the JSON asked for
// never replaces the stored one.
func TestUnreadableNotCached(t *testing.T) {
	t.Parallel()
	body := `{"ok":true}`
	base := testRoundTripper(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	tr := New(t.TempDir(), time.Hour, WithBase(base), WithRefresh(true))
	ask := func(ctx context.Context) string {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.example/a", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json")
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return string(raw)
	}
	ask(t.Context())
	body = "<html>oops</html>"
	if got := ask(t.Context()); got != body {
		t.Errorf("answer = %q, want it passed on", got)
	}
	stored, _ := StoredOnly(t.Context())
	if got := ask(stored); got != `{"ok":true}` {
		t.Errorf("stored answer = %q, want the older one kept", got)
	}
}

// testRoundTripper is an http.RoundTripper made of a function.
type testRoundTripper func(r *http.Request) (*http.Response, error)

// RoundTrip calls f.
func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestSweepLeavesOtherFiles checks a full volume never costs a file that is
// not an entry, however old it is.
func TestSweepLeavesOtherFiles(t *testing.T) {
	t.Parallel()
	srv, _ := newBackend(t, http.StatusOK, "x")
	dir := t.TempDir()
	tr := New(dir, time.Hour, WithMinFree(0.1), WithSweepEvery(0))
	tr.statVolume = func(string) (volume, error) { return volume{totalBytes: 1 << 40, totalFiles: 100}, nil }
	old := time.Now().Add(-365 * 24 * time.Hour)
	names := []string{"adult.json", "atlas.json.gz", "prompts.history"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	get(t, tr, srv.URL+"/a")
	if _, err := os.Stat(entryPath(t, dir, srv.URL+"/a")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the entry on a full volume: %v, want it gone", err)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v, want it kept", name, err)
		}
	}
}
