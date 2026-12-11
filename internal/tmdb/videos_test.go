package tmdb

import (
	"fmt"
	"testing"
)

func TestVideosTrailer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []videoDTO
		WantResult string
	}{{ // Test 0: No videos picks nothing.
		In: nil, WantResult: "",
	}, { // Test 1: An official trailer beats an unofficial one and a teaser.
		In: []videoDTO{
			{Key: "teaser", Site: "YouTube", Type: "Teaser", Official: true},
			{Key: "fan", Site: "YouTube", Type: "Trailer"},
			{Key: "main", Site: "YouTube", Type: "Trailer", Official: true},
		},
		WantResult: "main",
	}, { // Test 2: Among official trailers the earliest published wins.
		In: []videoDTO{
			{Key: "final", Site: "YouTube", Type: "Trailer", Official: true, Published: "2024-05-01T00:00:00Z"},
			{Key: "first", Site: "YouTube", Type: "Trailer", Official: true, Published: "2024-01-01T00:00:00Z"},
			{Key: "undated", Site: "YouTube", Type: "Trailer", Official: true},
		},
		WantResult: "first",
	}, { // Test 3: A teaser stands in when there is no trailer.
		In: []videoDTO{
			{Key: "clip", Site: "YouTube", Type: "Clip", Official: true},
			{Key: "teaser", Site: "YouTube", Type: "Teaser"},
		},
		WantResult: "teaser",
	}, { // Test 4: Videos off YouTube, keyless videos, and featurettes are never picked.
		In: []videoDTO{
			{Key: "vimeo", Site: "Vimeo", Type: "Trailer", Official: true},
			{Key: "", Site: "YouTube", Type: "Trailer", Official: true},
			{Key: "bts", Site: "YouTube", Type: "Featurette", Official: true},
		},
		WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := videosDTO{Results: test.In}.trailer()
			if got != test.WantResult {
				t.Errorf("trailer() = %q, want %q", got, test.WantResult)
			}
		})
	}
}
