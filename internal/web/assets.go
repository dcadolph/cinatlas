package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// immutableMaxAge lets clients keep a versioned asset for a year. Its URL
// carries a hash of its content, so a changed file always has a new URL.
const immutableMaxAge = "public, max-age=31536000, immutable"

// assetVersions maps every embedded static file name to a short hash of its
// content.
func assetVersions(fsys fs.FS) (map[string]string, error) {
	versions := make(map[string]string)
	err := fs.WalkDir(fsys, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		versions[strings.TrimPrefix(p, "static/")] = hex.EncodeToString(sum[:])[:12]
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("hash static assets: %w", err)
	}
	return versions, nil
}

// assetURL returns the versioned URL for a static file. It fails for a name
// that is not embedded, so a typo in a template breaks the page in tests
// rather than shipping a dead link.
func assetURL(versions map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		v, ok := versions[name]
		if !ok {
			return "", fmt.Errorf("unknown static asset %q", name)
		}
		return "/static/" + name + "?v=" + v, nil
	}
}

// cacheStatic sets client caching on the static file server: a year for a
// request naming the file's current version, a day for anything else, so an
// old page asking for an old version never pins new content under the old URL.
func cacheStatic(versions map[string]string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/static/")
		if v := r.URL.Query().Get("v"); v != "" && v == versions[name] {
			w.Header().Set("Cache-Control", immutableMaxAge)
		} else {
			w.Header().Set("Cache-Control", staticMaxAge)
		}
		next.ServeHTTP(w, r)
	})
}
