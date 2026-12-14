package web

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestFlightsShareOneLookup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Callers   int
		Keys      int
		WantCalls int32
	}{{ // Test 0: Callers asking for one key at once share one lookup.
		Callers: 5, Keys: 1, WantCalls: 1,
	}, { // Test 1: Different keys each get their own lookup.
		Callers: 4, Keys: 4, WantCalls: 4,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			f := newFlights[string](time.Minute)
			release := make(chan struct{})
			var calls atomic.Int32
			var wg sync.WaitGroup
			got := make([]string, test.Callers)
			for i := range test.Callers {
				key := fmt.Sprintf("k%d", i%test.Keys)
				wg.Add(1)
				go func() {
					defer wg.Done()
					got[i], _ = f.Do(t.Context(), key, func(context.Context) string {
						calls.Add(1)
						<-release
						return "answer " + key
					})
				}()
			}
			for f.inFlight() < test.Keys {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(20 * time.Millisecond)
			close(release)
			wg.Wait()
			if diff := cmp.Diff(test.WantCalls, calls.Load()); diff != "" {
				t.Errorf("lookups mismatch (-want +got):\n%s", diff)
			}
			for i, answer := range got {
				if want := fmt.Sprintf("answer k%d", i%test.Keys); answer != want {
					t.Errorf("caller %d got %q, want %q", i, answer, want)
				}
			}
		})
	}
}

func TestFlightsOutliveCaller(t *testing.T) {
	t.Parallel()
	f := newFlights[int](time.Minute)
	release := make(chan struct{})
	var calls atomic.Int32
	lookup := func(ctx context.Context) int {
		calls.Add(1)
		select {
		case <-release:
			return 7
		case <-ctx.Done():
			return -1
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, ok := f.Do(ctx, "title", lookup); ok {
		t.Fatal("first caller got an answer before the lookup finished")
	}
	close(release)
	got, ok := f.Do(t.Context(), "title", lookup)
	if !ok {
		t.Fatal("second caller got no answer")
	}
	if got != 7 {
		t.Errorf("answer = %d, want 7 from the lookup the first caller started", got)
	}
	if n := calls.Load(); n > 2 {
		t.Errorf("lookups = %d, want at most 2", n)
	}
}

func TestFlightsTimeout(t *testing.T) {
	t.Parallel()
	f := newFlights[bool](10 * time.Millisecond)
	got, ok := f.Do(t.Context(), "slow", func(ctx context.Context) bool {
		<-ctx.Done()
		return true
	})
	if !ok || !got {
		t.Errorf("Do = %v, %v, want the lookup cut off by its own timeout", got, ok)
	}
}
