package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestAssetURL checks templates get versioned URLs for embedded files and an
// error for anything else.
func TestAssetURL(t *testing.T) {
	t.Parallel()
	versions, err := assetVersions(siteFS)
	if err != nil {
		t.Fatalf("assetVersions: %v", err)
	}
	url := assetURL(versions)
	tests := []struct {
		Name      string
		WantMatch string
		WantErr   bool
	}{{ // Test 0: A script gets its content version.
		Name: "watch.js", WantMatch: `^/static/watch\.js\?v=[0-9a-f]{12}$`,
	}, { // Test 1: An image does too.
		Name: "logo.png", WantMatch: `^/static/logo\.png\?v=[0-9a-f]{12}$`,
	}, { // Test 2: An unknown name is an error.
		Name: "nope.js", WantErr: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := url(test.Name)
			if (err != nil) != test.WantErr {
				t.Fatalf("err = %v, want error %v", err, test.WantErr)
			}
			if !test.WantErr && !regexp.MustCompile(test.WantMatch).MatchString(got) {
				t.Errorf("url = %q, want match %s", got, test.WantMatch)
			}
		})
	}
}

// TestStaticCaching checks the current version is cached for a year and any
// other request for a day, so an old version never pins new content.
func TestStaticCaching(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	versions, err := assetVersions(siteFS)
	if err != nil {
		t.Fatalf("assetVersions: %v", err)
	}
	tests := []struct {
		Path       string
		WantHeader string
	}{{ // Test 0: The current version is immutable.
		Path: "/static/watch.js?v=" + versions["watch.js"], WantHeader: immutableMaxAge,
	}, { // Test 1: A stale version gets the short window.
		Path: "/static/watch.js?v=000000000000", WantHeader: staticMaxAge,
	}, { // Test 2: No version gets the short window.
		Path: "/static/watch.js", WantHeader: staticMaxAge,
	}, { // Test 3: Another file's version does not carry over.
		Path: "/static/style.css?v=" + versions["watch.js"], WantHeader: staticMaxAge,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			resp, err := http.Get(site.URL + test.Path)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if got := resp.Header.Get("Cache-Control"); got != test.WantHeader {
				t.Errorf("Cache-Control = %q, want %q", got, test.WantHeader)
			}
		})
	}
}

// TestPagesUseVersionedAssets checks no page links a static file without its
// version, which would let a deploy serve stale scripts for a day.
func TestPagesUseVersionedAssets(t *testing.T) {
	t.Parallel()
	// The back room searches on landing, so it needs the backend that answers
	// keyword lookups.
	site, sinSite := newSite(t), newSinSite(t)
	bare := regexp.MustCompile(`(?:src|href)="/static/[^"?]+"`)
	pages := []struct {
		Site *httptest.Server
		Path string
	}{
		{Site: site, Path: "/"}, {Site: site, Path: "/movie/1-heat"}, {Site: site, Path: "/find"},
		{Site: site, Path: "/fit"}, {Site: site, Path: "/globe?id=1"}, {Site: site, Path: "/doubles"}, {Site: site, Path: "/play"},
		{Site: site, Path: "/near"},
		{Site: sinSite, Path: "/sin"},
	}
	for _, page := range pages {
		t.Run(page.Path, func(t *testing.T) {
			t.Parallel()
			status, body := fetch(t, page.Site, page.Path)
			if status >= http.StatusInternalServerError {
				t.Fatalf("status = %d", status)
			}
			if m := bare.FindString(body); m != "" {
				t.Errorf("unversioned asset link %s", m)
			}
			if !regexp.MustCompile(`/static/style\.css\?v=|/static/maplibre-gl-5\.24\.1\.css\?v=`).MatchString(body) {
				t.Error("no versioned stylesheet link found")
			}
		})
	}
}

// TestFlatMapComesFirst checks that every page with a globe loads the flat
// map, with its land outline, ahead of the map library, so its pins show
// before the globe loads and when it cannot.
func TestFlatMapComesFirst(t *testing.T) {
	t.Parallel()
	site := newSite(t)
	tests := []struct {
		Path string
	}{{ // Test 0: The home globe.
		Path: "/",
	}, { // Test 1: A title's globe.
		Path: "/globe?id=1",
	}, { // Test 2: The landing globe.
		Path: "/globe",
	}, { // Test 3: The daily game.
		Path: "/play",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, body := fetch(t, site, test.Path)
			flat := strings.Index(body, `src="/static/flatmap.js?v=`)
			library := strings.Index(body, `src="/static/maplibre-gl`)
			globe := strings.Index(body, `src="/static/globe.js?v=`)
			if flat < 0 || flat > library || library > globe {
				t.Errorf("scripts at flat map %d, library %d, globe %d, want that order", flat, library, globe)
			}
			if !strings.Contains(body, `data-land="/static/land.svg?v=`) {
				t.Error("page lacks the land outline")
			}
		})
	}
}
