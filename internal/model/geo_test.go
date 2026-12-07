package model

import (
	"fmt"
	"testing"
)

// TestFormatKM checks the distance text the doubles cards and stand-ins use.
func TestFormatKM(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   float64
		Want string
	}{ // Test 0 through 3: separators appear only above a thousand.
		{In: 66, Want: "66 km"},
		{In: 3904, Want: "3,904 km"},
		{In: 18257, Want: "18,257 km"},
		{In: 0, Want: "0 km"},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := FormatKM(test.In); got != test.Want {
				t.Errorf("FormatKM(%v) = %q, want %q", test.In, got, test.Want)
			}
		})
	}
}
