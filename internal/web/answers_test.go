package web

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/httpcache"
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

// TestLocateTitleRemembers checks a title's answer is remembered, and that a
// short one is refreshed in the background once partialRefresh passes while
// a complete one is not.
func TestLocateTitleRemembers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Partial     bool
		After       time.Duration
		WantCalls   int32
		WantPartial bool
	}{{ // Test 0: A complete answer is remembered.
		Partial: false, After: time.Minute, WantCalls: 1, WantPartial: false,
	}, { // Test 1: A complete answer is not refreshed once old.
		Partial: false, After: partialRefresh, WantCalls: 1, WantPartial: false,
	}, { // Test 2: A short answer is remembered and still marked short.
		Partial: true, After: time.Minute, WantCalls: 1, WantPartial: true,
	}, { // Test 3: An old short answer is still returned while a refresh runs.
		Partial: true, After: partialRefresh, WantCalls: 2, WantPartial: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := testAtlas{calls: new(atomic.Int32), partial: test.Partial}
			server := newTestServer(t)
			server.locator = atlas
			start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
			server.answers.now = func() time.Time { return start }
			if _, err := server.locateTitle(t.Context(), "tt0113277", nil); err != nil {
				t.Fatalf("first lookup: %v", err)
			}
			server.answers.now = func() time.Time { return start.Add(test.After) }
			located, err := server.locateTitle(t.Context(), "tt0113277", nil)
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
	server.answers.now = func() time.Time { return start }
	if _, err := server.locateTitle(t.Context(), "tt0113277", nil); err != nil {
		t.Fatalf("first lookup: %v", err)
	}
	release := make(chan struct{})
	server.locator = testAtlas{calls: calls, release: release}
	server.answers.now = func() time.Time { return start.Add(partialRefresh) }
	for range 3 {
		located, err := server.locateTitle(t.Context(), "tt0113277", nil)
		if err != nil {
			t.Fatalf("stale lookup: %v", err)
		}
		if !located.Partial {
			t.Error("stale lookup Partial = false, want the remembered short answer")
		}
	}
	close(release)
	waitRefreshes(t, server)
	located, err := server.locateTitle(t.Context(), "tt0113277", nil)
	if err != nil {
		t.Fatalf("lookup after refresh: %v", err)
	}
	if located.Partial {
		t.Error("lookup after refresh Partial = true, want the complete answer")
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("lookups = %d, want 2: the first and one refresh", got)
	}
}

// TestLocateTitleStoredOnly checks a crawler's lookup is never remembered and
// never sets off a refresh.
func TestLocateTitleStoredOnly(t *testing.T) {
	t.Parallel()
	calls := new(atomic.Int32)
	server := newTestServer(t)
	server.locator = testAtlas{calls: calls, partial: true}
	start := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	server.answers.now = func() time.Time { return start }
	stored, _ := httpcache.StoredOnly(t.Context())
	if _, err := server.locateTitle(stored, heatIMDB, nil); err != nil {
		t.Fatalf("stored lookup: %v", err)
	}
	if _, ok := server.answers.Get(heatIMDB); ok {
		t.Error("a lookup from stored data alone was remembered")
	}
	if _, err := server.locateTitle(t.Context(), heatIMDB, nil); err != nil {
		t.Fatalf("live lookup: %v", err)
	}
	server.answers.now = func() time.Time { return start.Add(partialRefresh) }
	if _, err := server.locateTitle(stored, heatIMDB, nil); err != nil {
		t.Fatalf("stored lookup of an old answer: %v", err)
	}
	waitRefreshes(t, server)
	if got := calls.Load(); got != 2 {
		t.Errorf("lookups = %d, want 2: a stored one and a live one", got)
	}
}
