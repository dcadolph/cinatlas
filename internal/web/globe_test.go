package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
)

func TestPersonGlobeCredits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []model.Credit
		WantTitles []string
	}{{ // Test 0: Films and series both stay, most voted first.
		In: []model.Credit{
			{TMDBID: 1, Kind: "movie", Title: "Drive", Votes: 10},
			{TMDBID: 2, Kind: model.MediaTV, Title: "Breaking Bad", Votes: 30, Episodes: 62},
			{TMDBID: 3, Kind: "movie", Title: "Argo", Votes: 20},
		},
		WantTitles: []string{"Breaking Bad", "Argo", "Drive"},
	}, { // Test 1: A one-episode guest spot is dropped.
		In: []model.Credit{
			{TMDBID: 4, Kind: model.MediaTV, Title: "Friends", Votes: 50, Episodes: 1},
			{TMDBID: 5, Kind: "movie", Title: "Heat", Votes: 5},
		},
		WantTitles: []string{"Heat"},
	}, { // Test 2: A series with an unknown episode count stays.
		In:         []model.Credit{{TMDBID: 6, Kind: model.MediaTV, Title: "Fargo", Votes: 7}},
		WantTitles: []string{"Fargo"},
	}, { // Test 3: A film and a series sharing an id are both kept.
		In: []model.Credit{
			{TMDBID: 7, Kind: "movie", Title: "Alien", Votes: 9},
			{TMDBID: 7, Kind: model.MediaTV, Title: "Lost", Votes: 8, Episodes: 20},
		},
		WantTitles: []string{"Alien", "Lost"},
	}, { // Test 4: Repeats, missing ids, and unknown media are dropped.
		In: []model.Credit{
			{TMDBID: 8, Kind: "movie", Title: "Jaws", Votes: 4},
			{TMDBID: 8, Kind: "movie", Title: "Jaws", Votes: 4},
			{TMDBID: 0, Kind: "movie", Title: "Untitled", Votes: 3},
			{TMDBID: 9, Title: "Mystery", Votes: 2},
		},
		WantTitles: []string{"Jaws"},
	}, { // Test 5: No credits yields no titles.
		In:         nil,
		WantTitles: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, c := range personGlobeCredits(test.In) {
				got = append(got, c.Title)
			}
			if diff := cmp.Diff(test.WantTitles, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGlobePinsServerTiming(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path        string
		WantStatus  int
		WantTimings *regexp.Regexp
	}{{ // Test 0: Actor pins report the person fetch and pin lookup times.
		Path:        "/globe/pins?person=5",
		WantStatus:  http.StatusOK,
		WantTimings: regexp.MustCompile(`^person;dur=\d+, pins;dur=\d+$`),
	}}
	routes := newTestServer(t).Routes()
	for _, test := range tests {
		t.Run(test.Path, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
			if rec.Code != test.WantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, test.WantStatus)
			}
			if got := rec.Header().Get("Server-Timing"); !test.WantTimings.MatchString(got) {
				t.Errorf("Server-Timing = %q, want match %s", got, test.WantTimings)
			}
		})
	}
}
