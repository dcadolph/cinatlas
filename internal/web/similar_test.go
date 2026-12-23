package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// testCounter maps an IMDB id to its count of precise places. A nil one knows
// nothing yet.
type testCounter map[string]int

// PrecisePlaces returns the fixed count.
func (c testCounter) PrecisePlaces(imdbID string) (int, bool) {
	return c[imdbID], c != nil
}

// TestMappedFirst checks well mapped titles lead, unmapped ones drop out, and
// a title that could not be checked keeps the page from being stored.
func TestMappedFirst(t *testing.T) {
	t.Parallel()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.Split(strings.TrimPrefix(r.URL.Path, "/movie/"), "/")[0]
		if id == "500" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if id == "404" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"imdb_id":"tt%s"}`, id)
	}))
	t.Cleanup(backend.Close)
	client, err := tmdb.New("testkey", tmdb.WithBaseURL(backend.URL))
	if err != nil {
		t.Fatal(err)
	}
	counts := testCounter{"tt1": 1, "tt3": 3, "tt4": 9, "tt5": 2}
	tests := []struct {
		Counter    PlaceCounter
		In         []int
		WantResult []int
		WantShort  bool
	}{{ // Test 0: Three or more places lead, then fewer, each in the given order.
		Counter: counts, In: []int{1, 2, 3, 4, 5}, WantResult: []int{3, 4, 1, 5},
	}, { // Test 1: No mapped title leaves the row empty.
		Counter: counts, In: []int{2, 404},
	}, { // Test 2: A failed lookup drops the title and marks the row short.
		Counter: counts, In: []int{500, 3}, WantResult: []int{3}, WantShort: true,
	}, { // Test 3: Counts not loaded yet mark the row short.
		Counter: testCounter(nil), In: []int{3}, WantShort: true,
	}, { // Test 4: Without a counter the given order stays, capped.
		In: []int{1, 2, 3, 4, 5, 6, 7}, WantResult: []int{1, 2, 3, 4, 5, 6},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s, err := New(client, fakeAtlas{}, nil, logutil.New("error"))
			if err != nil {
				t.Fatal(err)
			}
			if test.Counter != nil {
				s.UsePlaceCounter(test.Counter)
			}
			var recs []model.Movie
			for _, id := range test.In {
				recs = append(recs, model.Movie{TMDBID: id})
			}
			row, short := s.mappedFirst(context.Background(), recs)
			var got []int
			for _, m := range row {
				got = append(got, m.TMDBID)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if short != test.WantShort {
				t.Errorf("short = %v, want %v", short, test.WantShort)
			}
		})
	}
}

// TestUnplaced checks drawn titles stay off the list of titles with no pin, a
// drawn documentary does not, and only a career mostly on series says so.
func TestUnplaced(t *testing.T) {
	t.Parallel()
	credits := []model.Credit{
		{TMDBID: 1, Kind: "movie", Title: "Drawn", Genres: []string{"Animation"}},
		{TMDBID: 2, Kind: "movie", Title: "Drawn Fact", Genres: []string{"Animation", "Documentary"}},
		{TMDBID: 3, Kind: model.MediaTV, Title: "Show", Year: 2010},
		{TMDBID: 4, Kind: model.MediaTV, Title: "Other"},
	}
	want := []unplacedTitle{
		{Title: "Drawn Fact", URL: "/movie/2-drawn-fact"},
		{Title: "Show", Year: 2010, URL: "/tv/3-show"},
		{Title: "Other", URL: "/tv/4-other"},
	}
	if diff := cmp.Diff(want, unplacedTitles(credits)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if mostlyTV(credits) {
		t.Error("half on series counts as mostly TV")
	}
	if !mostlyTV(credits[1:]) {
		t.Error("two of three on series does not count as mostly TV")
	}
}
