package web

import (
	"sync"
	"time"
)

const (
	// memoPrune is the size past which a new entry first clears the expired
	// ones.
	memoPrune = 1024
	// memoMax caps the entries, so a memo cannot grow without bound. Past it
	// a new entry drops arbitrary others.
	memoMax = 8192
)

// memoEntry is one remembered value and the time it is forgotten.
type memoEntry[T any] struct {
	// value is the remembered value.
	value T
	// until is the time the value is forgotten.
	until time.Time
}

// memo remembers values for a short while, so a slow or dead upstream is not
// asked again on every visit. It is safe for concurrent use.
type memo[T any] struct {
	// ttl is how long each value is remembered.
	ttl time.Duration
	// now returns the current time and is replaced in tests.
	now func() time.Time
	// mu guards entries.
	mu sync.Mutex
	// entries maps each key to its remembered value.
	entries map[string]memoEntry[T]
}

// newMemo returns a memo that remembers each value for ttl.
func newMemo[T any](ttl time.Duration) *memo[T] {
	return &memo[T]{ttl: ttl, now: time.Now, entries: make(map[string]memoEntry[T])}
}

// Get returns the value put for key within the last ttl, and false when
// there is none.
func (m *memo[T]) Get(key string) (T, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[key]
	if !ok {
		var zero T
		return zero, false
	}
	if !m.now().Before(entry.until) {
		delete(m.entries, key)
		var zero T
		return zero, false
	}
	return entry.value, true
}

// Put remembers value for key, replacing any earlier one.
func (m *memo[T]) Put(key string, value T) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if len(m.entries) >= memoPrune {
		for k, entry := range m.entries {
			if !now.Before(entry.until) {
				delete(m.entries, k)
			}
		}
	}
	for k := range m.entries {
		if len(m.entries) < memoMax {
			break
		}
		delete(m.entries, k)
	}
	m.entries[key] = memoEntry[T]{value: value, until: now.Add(m.ttl)}
}

// Delete forgets key.
func (m *memo[T]) Delete(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, key)
}
