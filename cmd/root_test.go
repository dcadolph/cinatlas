package cmd

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestParseArgs checks flags are read on either side of the subject, and what
// ends a command before it starts.
func TestParseArgs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        []string
		WantWords []string
		WantCode  int
		WantOK    bool
		WantTV    bool
	}{{ // Test 0: Flags before the subject.
		In: []string{"--tv", "the", "wire"}, WantWords: []string{"the", "wire"}, WantOK: true, WantTV: true,
	}, { // Test 1: Flags after the subject are not part of the name.
		In: []string{"the", "wire", "--tv"}, WantWords: []string{"the", "wire"}, WantOK: true, WantTV: true,
	}, { // Test 2: Flags inside the subject.
		In: []string{"the", "--region", "GB", "wire"}, WantWords: []string{"the", "wire"}, WantOK: true,
	}, { // Test 3: Everything after a bare -- is the subject.
		In: []string{"--tv", "--", "-30-", "--json"}, WantWords: []string{"-30-", "--json"}, WantOK: true, WantTV: true,
	}, { // Test 4: Help is no mistake.
		In: []string{"-h"}, WantCode: CodeOK,
	}, { // Test 5: An unknown flag after the subject is a mistake.
		In: []string{"heat", "--nope"}, WantCode: CodeUsage,
	}, { // Test 6: An unknown log level is a mistake.
		In: []string{"--log-level", "loud", "heat"}, WantCode: CodeUsage,
	}, { // Test 7: Nothing at all.
		WantOK: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var opt options
			fs := newFlagSet("test", &opt)
			fs.SetOutput(io.Discard)
			words, code, ok := parseArgs(fs, &opt, test.In)
			if diff := cmp.Diff(test.WantWords, words, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("words mismatch (-want +got):\n%s", diff)
			}
			if code != test.WantCode || ok != test.WantOK || opt.TV != test.WantTV {
				t.Errorf("code %d, ok %t, tv %t, want %d, %t, %t", code, ok, opt.TV, test.WantCode, test.WantOK, test.WantTV)
			}
		})
	}
}

// TestUnknownSort checks a sort order no command has is refused before any
// lookup.
func TestUnknownSort(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"at", "films"} {
		if got := Execute(context.Background(), []string{command, "--sort", "loudest", "paris"}); got != CodeUsage {
			t.Errorf("%s with an unknown sort = %d, want %d", command, got, CodeUsage)
		}
	}
}
