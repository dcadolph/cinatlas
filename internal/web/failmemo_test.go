package web

import (
	"fmt"
	"testing"
	"time"
)

func TestFailMemo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Fail       []string
		After      time.Duration
		Key        string
		WantFailed bool
	}{{ // Test 0: A key that never failed is not remembered.
		Key: "tt1", WantFailed: false,
	}, { // Test 1: A fresh failure is remembered.
		Fail: []string{"tt1"}, After: time.Minute, Key: "tt1", WantFailed: true,
	}, { // Test 2: A failure is forgotten once its ttl has passed.
		Fail: []string{"tt1"}, After: 15 * time.Minute, Key: "tt1", WantFailed: false,
	}, { // Test 3: One key's failure says nothing about another.
		Fail: []string{"tt1"}, After: time.Minute, Key: "tt2", WantFailed: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			start := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
			memo := newFailMemo(15 * time.Minute)
			memo.now = func() time.Time { return start }
			for _, key := range test.Fail {
				memo.Fail(key)
			}
			memo.now = func() time.Time { return start.Add(test.After) }
			if got := memo.Failed(test.Key); got != test.WantFailed {
				t.Errorf("Failed(%q) = %v, want %v", test.Key, got, test.WantFailed)
			}
		})
	}
}

func TestFailMemoPrunesExpired(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	memo := newFailMemo(time.Minute)
	memo.now = func() time.Time { return start }
	for i := range failMemoPrune {
		memo.Fail(fmt.Sprintf("old%d", i))
	}
	memo.now = func() time.Time { return start.Add(time.Hour) }
	memo.Fail("new")
	if got := len(memo.until); got != 1 {
		t.Errorf("entries = %d, want 1", got)
	}
}
