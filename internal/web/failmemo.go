package web

import (
	"sync"
	"time"
)

// failMemoPrune is the size past which a new failure first clears the
// expired ones, so the memo cannot grow without bound.
const failMemoPrune = 1024

// failMemo remembers keys whose lookup failed recently, so a dead upstream is
// not asked again on every visit. It is safe for concurrent use.
type failMemo struct {
	// ttl is how long a failure is remembered.
	ttl time.Duration
	// now returns the current time and is replaced in tests.
	now func() time.Time
	// mu guards until.
	mu sync.Mutex
	// until maps each failed key to the time its failure is forgotten.
	until map[string]time.Time
}

// newFailMemo returns a failMemo that remembers each failure for ttl.
func newFailMemo(ttl time.Duration) *failMemo {
	return &failMemo{ttl: ttl, now: time.Now, until: make(map[string]time.Time)}
}

// Failed reports whether key failed within the last ttl.
func (m *failMemo) Failed(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.until[key]
	if !ok {
		return false
	}
	if !m.now().Before(until) {
		delete(m.until, key)
		return false
	}
	return true
}

// Fail records that key just failed.
func (m *failMemo) Fail(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if len(m.until) >= failMemoPrune {
		for k, until := range m.until {
			if !now.Before(until) {
				delete(m.until, k)
			}
		}
	}
	m.until[key] = now.Add(m.ttl)
}
