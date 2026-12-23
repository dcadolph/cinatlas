package wikidata

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

const (
	// memoryFloor is the least spare memory a refresh may leave the machine.
	// A refresh once took all of it, and the site was down for most of a day.
	memoryFloor = 100 << 20
	// memoryEvery is how often a refresh looks at the spare memory.
	memoryEvery = time.Second
	// memoryInfo is where Linux says how much memory is spare.
	memoryInfo = "/proc/meminfo"
)

// watchMemory returns a context that ends with ErrLowMemory once the machine
// has less than memoryFloor to spare, and a function that ends the watch.
// Garbage is given back first, so only memory in use can end it. Where the
// spare memory cannot be read nothing is watched.
func (a *Atlas) watchMemory(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	stop := func() { cancel(nil) }
	if _, ok := a.spareMemory(); !ok {
		return ctx, stop
	}
	log := logutil.FromContext(ctx)
	go func() {
		tick := time.NewTicker(a.memoryEvery)
		defer tick.Stop()
		for {
			if spare, ok := a.spareMemory(); ok && spare < memoryFloor {
				debug.FreeOSMemory()
				after, ok := a.spareMemory()
				log.Warn("atlas refresh low on memory", "spare_mb", spare>>20, "after_collecting_mb", after>>20)
				if ok && after < memoryFloor {
					cancel(fmt.Errorf("%w: %d MB to spare", ErrLowMemory, after>>20))
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return ctx, stop
}

// SpareMemory returns the bytes of memory the machine can still give out, and
// false where the system does not say.
func SpareMemory() (int64, bool) { return machineSpare() }

// machineSpare returns the bytes of memory the machine can still give out, and
// false where the system does not say.
func machineSpare() (int64, bool) {
	f, err := os.Open(memoryInfo)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	return parseSpare(f)
}

// parseSpare reads the MemAvailable line of r, which counts in kB.
func parseSpare(r io.Reader) (int64, bool) {
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		rest, ok := strings.CutPrefix(lines.Text(), "MemAvailable:")
		if !ok {
			continue
		}
		kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(rest, "kB")), 10, 64)
		return kb << 10, err == nil
	}
	return 0, false
}
