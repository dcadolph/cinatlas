//go:build livecheck

package wikidata

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

func heapMB() float64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapInuse) / (1 << 20)
}

func retainedMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

func TestLivePullsMem(t *testing.T) {
	a := NewAtlas(New())
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx := logutil.WithLogger(context.Background(), log)
	var peak atomic.Int64
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
				if h := int64(heapMB()); h > peak.Load() {
					peak.Store(h)
				}
			}
		}
	}()
	defer close(done)
	base := retainedMB()
	p := newAtlasPulls()
	for _, pull := range atlasPullList() {
		before := retainedMB()
		peak.Store(0)
		rows := 0
		if err := a.stream(ctx, pull.query, func(row sparqlRow) { rows++; pull.add(p, row) }); err != nil {
			t.Fatalf("%s: %v", pull.name, err)
		}
		after := retainedMB()
		t.Logf("%-17s rows=%7d retained=+%6.1f MB peak_inuse=%4d MB total_retained=%6.1f MB",
			pull.name, rows, after-before, peak.Load(), after-base)
	}
	keep := p
	runtime.KeepAlive(keep)
}

func TestLiveRefreshMem(t *testing.T) {
	stop := make(chan struct{})
	var peak atomic.Int64
	go func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		last := time.Now()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				h := int64(m.HeapInuse >> 20)
				if h > peak.Load() {
					peak.Store(h)
				}
				if time.Since(last) > 3*time.Second {
					last = time.Now()
					t.Logf("%s heap_inuse=%d MB sys=%d MB peak=%d MB", last.Format("15:04:05"), h, m.Sys>>20, peak.Load())
				}
			}
		}
	}()
	defer close(stop)
	TestLiveRefresh(t)
	t.Logf("peak heap_inuse=%d MB", peak.Load())
}
