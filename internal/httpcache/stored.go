package httpcache

import (
	"context"
	"sync/atomic"
)

// storedKey carries a Stored in a context.
type storedKey struct{}

// Stored counts the requests a StoredOnly context could not answer. A caller
// that hides one failed lookup still shows here, so a page built short is
// never taken for a whole one.
type Stored struct {
	// missing counts the refused requests.
	missing atomic.Int64
}

// Missing returns how many requests had no stored answer so far.
func (s *Stored) Missing() int {
	return int(s.missing.Load())
}

// StoredOnly returns a context whose requests are answered from the cache
// alone, however old the entry, and fail with ErrNotStored when it holds
// none. No source is ever asked.
func StoredOnly(ctx context.Context) (context.Context, *Stored) {
	s := &Stored{}
	return context.WithValue(ctx, storedKey{}, s), s
}

// IsStoredOnly reports whether ctx came from StoredOnly.
func IsStoredOnly(ctx context.Context) bool {
	return storedFrom(ctx) != nil
}

// storedFrom returns the Stored ctx carries, nil when it carries none.
func storedFrom(ctx context.Context) *Stored {
	s, _ := ctx.Value(storedKey{}).(*Stored)
	return s
}
