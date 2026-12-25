package wikidata

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// TestSpotWithinSlips checks a listed spot leaves the country it is in by
// mistake, and that disputed places and places over a border keep all theirs.
func TestSpotWithinSlips(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Spot       string
		Places     []string
		WantResult []string
	}{{ // Test 0: Stralsund is German only.
		Spot: "Q4065", Places: []string{"Q183", "Q1196", "Q35"}, WantResult: []string{"Q183"},
	}, { // Test 1: The church in Radruż is Polish only.
		Spot: "Q421806", Places: []string{"Q36", "Q54175", "Q212"}, WantResult: []string{"Q36"},
	}, { // Test 2: So is the museum in Lubaczów.
		Spot: "Q16913424", Places: []string{"Q36", "Q212"}, WantResult: []string{"Q36"},
	}, { // Test 3: Shanghai County is Chinese only.
		Spot: "Q11359590", Places: []string{"Q148", "Q8686", "Q865"}, WantResult: []string{"Q148"},
	}, { // Test 4: Simferopol is disputed, and stays under both.
		Spot: "Q19566", Places: []string{"Q159", "Q212"}, WantResult: []string{"Q159", "Q212"},
	}, { // Test 5: The Bieszczady cross a border.
		Spot: "Q125529", Places: []string{"Q36", "Q214"}, WantResult: []string{"Q214", "Q36"},
	}, { // Test 6: A place in Denmark stays there.
		Spot: "Q1748", Places: []string{"Q35"}, WantResult: []string{"Q35"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := countriesOf(spotWithin(test.Spot, test.Places))
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLogNewTies checks only a spot newly in several countries is logged.
func TestLogNewTies(t *testing.T) {
	t.Parallel()
	last := &atlasData{Spots: []atlasSpot{
		{Label: "Simferopol", Within: []string{"Q19566", "Q159", "Q212"}},
		{Label: "Paris", Within: []string{"Q90", "Q142"}},
		{},
	}}
	data := &atlasData{Spots: []atlasSpot{
		{Label: "Simferopol", Within: []string{"Q19566", "Q212", "Q159"}},
		{Label: "Paris", Within: []string{"Q90", "Q142", "Q183"}},
		{Label: "Belfast", Within: []string{"Q10686", "Q26", "Q145"}},
		{},
	}}
	tests := []struct {
		Last      *atlasData
		WantLines int
	}{
		{Last: last, WantLines: 1}, // Test 0: Paris is newly in Germany too.
		{Last: nil, WantLines: 0},  // Test 1: Nothing to compare with.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			ctx := logutil.WithLogger(t.Context(), slog.New(slog.NewTextHandler(&out, nil)))
			logNewTies(ctx, test.Last, data)
			if got := strings.Count(out.String(), "newly in several countries"); got != test.WantLines {
				t.Errorf("logged %d lines, want %d:\n%s", got, test.WantLines, out.String())
			}
			if test.WantLines > 0 && !strings.Contains(out.String(), `countries="France, Germany"`) {
				t.Errorf("the line does not name both countries:\n%s", out.String())
			}
		})
	}
}
