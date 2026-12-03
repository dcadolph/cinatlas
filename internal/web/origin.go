package web

import (
	"crypto/subtle"
	"net/http"
)

// OriginHeader names the request header the edge proxy sets to the shared origin secret.
const OriginHeader = "X-Cinatlas-Origin"

// healthPath answers the host's health checks, which never pass through the edge proxy.
const healthPath = "/healthz"

// RequireOrigin refuses any request that does not carry the origin secret in OriginHeader, so
// only traffic forwarded by the edge proxy reaches the site and direct hits on the host cannot
// spend its bandwidth. The health path is always served. An empty secret turns the check off,
// which is how the site runs locally.
func RequireOrigin(secret string, next http.Handler) http.Handler {
	if next == nil {
		panic("RequireOrigin: handler required")
	}
	want := []byte(secret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == healthPath {
			handleHealth(w, r)
			return
		}
		if len(want) > 0 && subtle.ConstantTimeCompare([]byte(r.Header.Get(OriginHeader)), want) != 1 {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Forbidden.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleHealth reports that the process is up without touching any upstream service.
func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}
