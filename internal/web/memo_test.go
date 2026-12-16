package web

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestMemo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Put       map[string]string
		Delete    []string
		After     time.Duration
		Key       string
		WantValue string
		WantFound bool
	}{{ // Test 0: A key never put is not remembered.
		Key: "tt1", WantValue: "", WantFound: false,
	}, { // Test 1: A fresh value is remembered.
		Put: map[string]string{"tt1": "a"}, After: time.Minute, Key: "tt1",
		WantValue: "a", WantFound: true,
	}, { // Test 2: A value is forgotten once its ttl has passed.
		Put: map[string]string{"tt1": "a"}, After: 15 * time.Minute, Key: "tt1",
		WantValue: "", WantFound: false,
	}, { // Test 3: One key's value says nothing about another.
		Put: map[string]string{"tt1": "a"}, After: time.Minute, Key: "tt2",
		WantValue: "", WantFound: false,
	}, { // Test 4: A deleted value is forgotten before its ttl.
		Put: map[string]string{"tt1": "a"}, Delete: []string{"tt1"}, After: time.Minute,
		Key: "tt1", WantValue: "", WantFound: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			start := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
			m := newMemo[string](15 * time.Minute)
			m.now = func() time.Time { return start }
			for key, value := range test.Put {
				m.Put(key, value)
			}
			for _, key := range test.Delete {
				m.Delete(key)
			}
			m.now = func() time.Time { return start.Add(test.After) }
			got, found := m.Get(test.Key)
			if diff := cmp.Diff(test.WantValue, got); diff != "" {
				t.Errorf("value mismatch (-want +got):\n%s", diff)
			}
			if found != test.WantFound {
				t.Errorf("found = %v, want %v", found, test.WantFound)
			}
		})
	}
}

func TestMemoPrunesExpired(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	m := newMemo[struct{}](time.Minute)
	m.now = func() time.Time { return start }
	for i := range memoPrune {
		m.Put(fmt.Sprintf("old%d", i), struct{}{})
	}
	m.now = func() time.Time { return start.Add(time.Hour) }
	m.Put("new", struct{}{})
	if got := len(m.entries); got != 1 {
		t.Errorf("entries = %d, want 1", got)
	}
}

func TestMemoCapsEntries(t *testing.T) {
	t.Parallel()
	m := newMemo[struct{}](time.Hour)
	for i := range memoMax + 10 {
		m.Put(fmt.Sprintf("tt%d", i), struct{}{})
	}
	if got := len(m.entries); got > memoMax {
		t.Errorf("entries = %d, want at most %d", got, memoMax)
	}
	if _, ok := m.Get(fmt.Sprintf("tt%d", memoMax+9)); !ok {
		t.Error("newest entry was dropped, want it kept")
	}
}
