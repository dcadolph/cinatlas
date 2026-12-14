package web

import (
	"context"
	"sync"
	"time"
)

// flight is one lookup in progress. Its result is set before done closes.
type flight[T any] struct {
	// done closes once the lookup has finished.
	done chan struct{}
	// result is the lookup's answer, readable after done closes.
	result T
}

// flights runs at most one lookup per key at a time and lets every caller
// asking for that key share its answer, so readers asking at once, or asking
// again before the first lookup ends, add no load to the sources. It is safe
// for concurrent use.
type flights[T any] struct {
	// timeout bounds each lookup, which runs apart from any one caller.
	timeout time.Duration
	// mu guards calls.
	mu sync.Mutex
	// calls maps each key to its lookup in progress.
	calls map[string]*flight[T]
}

// newFlights returns flights whose lookups each run for at most timeout.
func newFlights[T any](timeout time.Duration) *flights[T] {
	return &flights[T]{timeout: timeout, calls: make(map[string]*flight[T])}
}

// Do returns the answer for key, starting fn when no lookup for key is in
// progress. The lookup keeps the values of ctx but not its end, so a caller
// that stops waiting leaves it to finish for the next one. Do reports false
// when ctx ends before the answer arrives.
func (f *flights[T]) Do(ctx context.Context, key string, fn func(context.Context) T) (T, bool) {
	f.mu.Lock()
	call, ok := f.calls[key]
	if !ok {
		call = &flight[T]{done: make(chan struct{})}
		f.calls[key] = call
		go func() {
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), f.timeout)
			defer cancel()
			call.result = fn(work)
			f.mu.Lock()
			delete(f.calls, key)
			f.mu.Unlock()
			close(call.done)
		}()
	}
	f.mu.Unlock()
	select {
	case <-call.done:
		return call.result, true
	case <-ctx.Done():
		var zero T
		return zero, false
	}
}

// inFlight returns how many lookups are in progress.
func (f *flights[T]) inFlight() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}
