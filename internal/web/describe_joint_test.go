package web

import "testing"

// TestJoint checks names joined one at a time read as listNames joins them.
func TestJoint(t *testing.T) {
	t.Parallel()
	for _, names := range [][]string{{"A"}, {"A", "B"}, {"A", "B", "C"}, {"A", "B", "C", "D"}} {
		got := ""
		for i, name := range names {
			got += joint(i, len(names)) + name
		}
		if want := listNames(names); got != want {
			t.Errorf("joined %q, want %q", got, want)
		}
	}
}
