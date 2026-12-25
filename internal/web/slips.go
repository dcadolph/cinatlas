package web

import (
	"context"
	"errors"
	"sync"

	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// slipsKey is the context key of a request's slips.
type slipsKey struct{}

// slips remembers whether a source failed while an answer was put together, so
// a page never says there is nothing when it could not ask. It is safe for
// concurrent use.
type slips struct {
	// mu guards first.
	mu sync.Mutex
	// first is the first failure, nil when every source answered.
	first error
}

// watchSlips returns a context whose lookups note their failures in the slips.
func watchSlips(ctx context.Context) (context.Context, *slips) {
	noted := &slips{}
	return context.WithValue(ctx, slipsKey{}, noted), noted
}

// slipped notes that a source failed with err. A source's own "not found" is
// an answer and is not noted.
func slipped(ctx context.Context, err error) {
	noted, ok := ctx.Value(slipsKey{}).(*slips)
	if !ok || err == nil || errors.Is(err, tmdb.ErrNotFound) {
		return
	}
	noted.mu.Lock()
	defer noted.mu.Unlock()
	if noted.first == nil {
		noted.first = err
	}
}

// Err returns the first failure noted, nil when every source answered.
func (n *slips) Err() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.first
}
