package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/locate"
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
	wantPaths := len(warmPages(time.Now(), fixedPrompts(server.prompts.slots))) + 2*len(warmPeople())
	if len(seen) != wantPaths {
		t.Fatalf("warmOnce requested %d pages, want %d: %v", len(seen), wantPaths, seen)
	}
	doubles := 0
	for _, path := range warmPages(time.Now(), fixedPrompts(server.prompts.slots)) {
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
	routes, sinSite := newTestServer(t).Routes(), newSinSite(t)
	for _, path := range warmPages(time.Now(), fixedPrompts(homePromptSlots)) {
		if strings.HasPrefix(path, "/sin/") {
			if status, _ := fetch(t, sinSite, path); status != http.StatusOK {
				t.Errorf("GET %s = %d, want 200", path, status)
			}
			continue
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}
}

// TestWaitIdle checks a warm pass waits for running title lookups to end, and
// gives up at its limit.
func TestWaitIdle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Busy        bool
		ReleaseIn   time.Duration
		Limit       time.Duration
		WantAtLeast time.Duration
		WantBelow   time.Duration
	}{{ // Test 0: Nothing running returns at once.
		Busy: false, Limit: time.Second, WantAtLeast: 0, WantBelow: 100 * time.Millisecond,
	}, { // Test 1: A running lookup is waited out.
		Busy: true, ReleaseIn: 150 * time.Millisecond, Limit: 5 * time.Second,
		WantAtLeast: 150 * time.Millisecond, WantBelow: 2 * time.Second,
	}, { // Test 2: A lookup that outlasts the limit is left running.
		Busy: true, ReleaseIn: time.Hour, Limit: 100 * time.Millisecond,
		WantAtLeast: 100 * time.Millisecond, WantBelow: time.Second,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			// The clock starts before the release timer, so a lookup released
			// after ReleaseIn is never measured as a shorter wait.
			start := time.Now()
			if test.Busy {
				release := make(chan struct{})
				timer := time.AfterFunc(test.ReleaseIn, func() { close(release) })
				t.Cleanup(func() {
					if timer.Stop() {
						close(release)
					}
				})
				go server.titleLookups.Do(context.Background(), "tt1", func(context.Context) *locate.Located {
					<-release
					return nil
				})
				for server.titleLookups.inFlight() == 0 {
					time.Sleep(time.Millisecond)
				}
			}
			server.waitIdle(t.Context(), test.Limit, 10*time.Millisecond)
			got := time.Since(start)
			if got < test.WantAtLeast || got >= test.WantBelow {
				t.Errorf("waited %v, want at least %v and below %v", got, test.WantAtLeast, test.WantBelow)
			}
		})
	}
}
