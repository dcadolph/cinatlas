package web

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// waitRefreshes waits until server has no background refresh running.
func waitRefreshes(t *testing.T, server *Server) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for server.refreshes() > 0 {
		if time.Now().After(deadline) {
			t.Fatal("background refresh still running after 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestLocateTitleRemembersPartial checks a short answer stands in for its
// title, and is refreshed in the background once partialRefresh passes, while
// a complete one is asked for again at every visit.
func TestLocateTitleRemembersPartial(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Partial     bool
		After       time.Duration
		WantCalls   int32
		WantPartial bool
	}{{ // Test 0: A complete answer is looked up at every ask.
		Partial: false, After: time.Minute, WantCalls: 2, WantPartial: false,
	}, { // Test 1: A short answer is remembered and still marked short.
		Partial: true, After: time.Minute, WantCalls: 1, WantPartial: true,
	}, { // Test 2: An old short answer is still returned while a refresh runs.
		Partial: true, After: partialRefresh, WantCalls: 2, WantPartial: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := testAtlas{calls: new(atomic.Int32), partial: test.Partial}
			server := newTestServer(t)
			server.locator = atlas
			start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
			server.partials.now = func() time.Time { return start }
			if _, err := server.locateTitle(t.Context(), "tt0113277"); err != nil {
				t.Fatalf("first lookup: %v", err)
			}
			server.partials.now = func() time.Time { return start.Add(test.After) }
			located, err := server.locateTitle(t.Context(), "tt0113277")
			if err != nil {
				t.Fatalf("second lookup: %v", err)
			}
			waitRefreshes(t, server)
			if got := atlas.calls.Load(); got != test.WantCalls {
				t.Errorf("lookups = %d, want %d", got, test.WantCalls)
			}
			if located.Partial != test.WantPartial {
				t.Errorf("Partial = %v, want %v", located.Partial, test.WantPartial)
			}
		})
	}
}

// TestLocateTitleRefreshCompletes checks a background refresh that finds the
// full answer replaces the short one, and that readers asking at once start
// a single refresh.
func TestLocateTitleRefreshCompletes(t *testing.T) {
	t.Parallel()
	calls := new(atomic.Int32)
	server := newTestServer(t)
	server.locator = testAtlas{calls: calls, partial: true}
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	server.partials.now = func() time.Time { return start }
	if _, err := server.locateTitle(t.Context(), "tt0113277"); err != nil {
		t.Fatalf("first lookup: %v", err)
	}
	release := make(chan struct{})
	server.locator = testAtlas{calls: calls, release: release}
	server.partials.now = func() time.Time { return start.Add(partialRefresh) }
	for range 3 {
		located, err := server.locateTitle(t.Context(), "tt0113277")
		if err != nil {
			t.Fatalf("stale lookup: %v", err)
		}
		if !located.Partial {
			t.Error("stale lookup Partial = false, want the remembered short answer")
		}
	}
	close(release)
	waitRefreshes(t, server)
	located, err := server.locateTitle(t.Context(), "tt0113277")
	if err != nil {
		t.Fatalf("lookup after refresh: %v", err)
	}
	if located.Partial {
		t.Error("lookup after refresh Partial = true, want the complete answer")
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("lookups = %d, want 3: the first, one refresh, and the last", got)
	}
}
