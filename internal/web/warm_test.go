package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWarmOnceBuildsEveryPage checks that a warm pass requests every warm page
// plus a person page and a globe for each suggested name, and counts the pages
// that answered OK.
func TestWarmOnceBuildsEveryPage(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	var (
		mu   sync.Mutex
		seen []string
	)
	routes := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.RequestURI())
		mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/doubles") {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	built := server.warmOnce(context.Background(), routes, 0)
	wantPaths := len(warmPages(time.Now())) + 2*len(warmPeople())
	if len(seen) != wantPaths {
		t.Fatalf("warmOnce requested %d pages, want %d: %v", len(seen), wantPaths, seen)
	}
	doubles := 0
	for _, path := range warmPages(time.Now()) {
		if strings.HasPrefix(path, "/doubles") {
			doubles++
		}
	}
	if want := wantPaths - doubles; built != want {
		t.Errorf("warmOnce built %d pages, want %d with the %d doubles pages failing", built, want, doubles)
	}
	globes := 0
	for _, path := range seen {
		if strings.HasPrefix(path, "/globe/pins?person=") {
			globes++
		}
	}
	if globes != len(warmPeople()) {
		t.Errorf("warmOnce requested %d globes, want %d", globes, len(warmPeople()))
	}
}

// TestWarmOnceStopsWhenCanceled checks that a canceled context builds nothing.
func TestWarmOnceStopsWhenCanceled(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	routes := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("request made after cancel: %s", r.URL)
	})
	if built := server.warmOnce(ctx, routes, time.Hour); built != 0 {
		t.Errorf("warmOnce built %d pages after cancel, want 0", built)
	}
}

// TestWarmPagesAnswer checks that every warm page answers OK on the real
// routes, so a renamed route cannot silently stop warming.
func TestWarmPagesAnswer(t *testing.T) {
	t.Parallel()
	routes := newTestServer(t).Routes()
	for _, path := range warmPages(time.Now()) {
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}
}
