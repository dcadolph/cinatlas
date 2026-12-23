package wikidata

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestAtlasRefreshLowMemory checks that a refresh short of memory stops and
// keeps the old copy, that garbage alone does not stop one, and that a first
// copy is pulled whatever the memory.
func TestAtlasRefreshLowMemory(t *testing.T) {
	t.Parallel()
	const low, plenty = memoryFloor - 1, memoryFloor
	tests := []struct {
		// Spare lists what each reading finds, the last one over and over.
		Spare []int64
		// Unread says the spare memory cannot be read.
		Unread bool
		// Loaded starts with a copy in use.
		Loaded bool
		Want   error
	}{{ // Test 0: Enough memory.
		Spare: []int64{plenty}, Loaded: true,
	}, { // Test 1: Low throughout.
		Spare: []int64{low}, Loaded: true, Want: ErrLowMemory,
	}, { // Test 2: Low until garbage is given back.
		Spare: []int64{low, low, plenty}, Loaded: true,
	}, { // Test 3: Low with no copy to fall back on.
		Spare: []int64{low},
	}, { // Test 4: Unknown.
		Spare: []int64{low}, Unread: true, Loaded: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := newAtlasWorld(t, "")
			if test.Loaded {
				if err := atlas.Refresh(context.Background()); err != nil {
					t.Fatalf("first Refresh: %v", err)
				}
			}
			before := atlas.loaded()
			atlas.memoryEvery = time.Millisecond
			var reads atomic.Int64
			looked := make(chan struct{})
			atlas.spareMemory = func() (int64, bool) {
				n := reads.Add(1)
				// The first reading asks whether there is anything to watch,
				// and a low one is read again once garbage is given back.
				if n == 3 {
					close(looked)
				}
				return test.Spare[min(int(n), len(test.Spare))-1], !test.Unread
			}
			if test.Loaded && !test.Unread {
				// The pulls wait for the watch, so it always has its say.
				pull := *atlas.pull
				atlas.pull = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					<-looked
					if test.Want != nil {
						<-r.Context().Done()
					}
					return pull.Transport.RoundTrip(r)
				})}
			}
			err := atlas.Refresh(context.Background())
			if !errors.Is(err, test.Want) {
				t.Fatalf("Refresh = %v, want %v", err, test.Want)
			}
			if kept := atlas.loaded() == before; kept != (test.Want != nil) {
				t.Errorf("kept the old copy = %v, want %v", kept, test.Want != nil)
			}
		})
	}
}

// TestParseSpare checks the reading of the system's memory table.
func TestParseSpare(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult int64
		WantOK     bool
	}{{ // Test 0: The line among others.
		In: "MemTotal: 472474 kB\nMemFree: 15667 kB\nMemAvailable:   246067 kB\nBuffers: 1 kB\n", WantResult: 246067 << 10, WantOK: true,
	}, { // Test 1: No such line.
		In: "MemTotal: 472474 kB\n",
	}, { // Test 2: Not a number.
		In: "MemAvailable: lots kB\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := parseSpare(strings.NewReader(test.In))
			if got != test.WantResult || ok != test.WantOK {
				t.Errorf("parseSpare = %d, %v, want %d, %v", got, ok, test.WantResult, test.WantOK)
			}
		})
	}
}
