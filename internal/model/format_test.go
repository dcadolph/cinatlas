package model

import (
	"fmt"
	"testing"
)

// TestFormatCount checks the counts place pages show.
func TestFormatCount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want string
		In   int
	}{
		{In: 0, Want: "0"},               // Test 0: Zero.
		{In: 874, Want: "874"},           // Test 1: Below a thousand.
		{In: 8883, Want: "8,883"},        // Test 2: One separator.
		{In: 1234567, Want: "1,234,567"}, // Test 3: Two separators.
		{In: -123, Want: "-123"},         // Test 4: A short negative.
		{In: -25578, Want: "-25,578"},    // Test 5: A negative with a separator.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := FormatCount(test.In); got != test.Want {
				t.Errorf("FormatCount(%d) = %q, want %q", test.In, got, test.Want)
			}
		})
	}
}
