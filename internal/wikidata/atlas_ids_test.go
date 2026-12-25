package wikidata

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/shotin"
)

// TestKeepIDs checks a title with several IMDB ids goes by the lowest one TMDB
// has, that the others lead to it, and that an id another title has is left be.
func TestKeepIDs(t *testing.T) {
	t.Parallel()
	errDown := errors.New("down")
	tests := []struct {
		Rows     []pulledFilm
		Has      []string
		Err      error
		Last     *atlasData
		WantKept map[string]string
		WantSame map[string]string
	}{{ // Test 0: TMDB has only the higher one.
		Rows:     []pulledFilm{{film: "Q1", imdbID: "tt0040225"}, {film: "Q1", imdbID: "tt0361434"}},
		Has:      []string{"tt0361434"},
		WantKept: map[string]string{"Q1": "tt0361434"}, WantSame: map[string]string{"tt0040225": "tt0361434"},
	}, { // Test 1: TMDB has both.
		Rows:     []pulledFilm{{film: "Q1", imdbID: "tt4164468"}, {film: "Q1", imdbID: "tt2007993"}},
		Has:      []string{"tt4164468", "tt2007993"},
		WantKept: map[string]string{"Q1": "tt2007993"}, WantSame: map[string]string{"tt4164468": "tt2007993"},
	}, { // Test 2: TMDB has neither.
		Rows:     []pulledFilm{{film: "Q1", imdbID: "tt9"}, {film: "Q1", imdbID: "tt12"}},
		WantKept: map[string]string{"Q1": "tt9"}, WantSame: map[string]string{"tt12": "tt9"},
	}, { // Test 3: TMDB cannot be asked, so the last copy's id stands.
		Rows: []pulledFilm{{film: "Q1", imdbID: "tt1"}, {film: "Q1", imdbID: "tt2"}}, Err: errDown,
		Last:     &atlasData{Films: []atlasFilm{{Title: "One", IMDBID: "tt2"}}},
		WantKept: map[string]string{"Q1": "tt2"}, WantSame: map[string]string{"tt1": "tt2"},
	}, { // Test 4: The id left out is another title's own.
		Rows: []pulledFilm{{film: "Q1", imdbID: "tt1"}, {film: "Q1", imdbID: "tt2"}, {film: "Q2", imdbID: "tt2"}},
		Has:  []string{"tt1", "tt2"}, WantKept: map[string]string{"Q1": "tt1"},
	}, { // Test 5: One id each, so TMDB is not asked.
		Rows: []pulledFilm{{film: "Q1", imdbID: "tt1"}, {film: "Q2", imdbID: "tt2"}}, Err: errDown,
	}, { // Test 6: The lower id is another title's own, so the title goes by the higher.
		Rows: []pulledFilm{{film: "Q1", imdbID: "tt1"}, {film: "Q1", imdbID: "tt2"}, {film: "Q2", imdbID: "tt1"}},
		Has:  []string{"tt1", "tt2"}, WantKept: map[string]string{"Q1": "tt2"},
	}, { // Test 7: Both ids are shared, so the lower stands.
		Rows: []pulledFilm{
			{film: "Q1", imdbID: "tt1"}, {film: "Q1", imdbID: "tt2"},
			{film: "Q2", imdbID: "tt1"}, {film: "Q3", imdbID: "tt2"},
		},
		Has: []string{"tt1", "tt2"}, WantKept: map[string]string{"Q1": "tt1"},
	}}
	for testNum, test := range tests {
		a := NewAtlas(New(), WithTitleFinder(TitleFinderFunc(func(_ context.Context, id string) (bool, error) {
			return slices.Contains(test.Has, id), test.Err
		})))
		if test.Last != nil {
			test.Last.index()
			a.swap(test.Last)
		}
		p := newAtlasPulls()
		p.films = test.Rows
		a.keepIDs(t.Context(), p)
		if diff := cmp.Diff(test.WantKept, p.kept, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d: ids kept mismatch (-want +got):\n%s", testNum, diff)
		}
		if diff := cmp.Diff(test.WantSame, p.same, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d: ids left out mismatch (-want +got):\n%s", testNum, diff)
		}
		for film, id := range test.WantKept {
			if got := p.filmIDs()[film]; got != id {
				t.Errorf("test %d: %s goes by %q, want %q", testNum, film, got, id)
			}
		}
		a.swap(&atlasData{Same: p.same})
		for from, to := range test.WantSame {
			if got := a.KeptID(from); got != to {
				t.Errorf("test %d: KeptID(%s) = %q, want %q", testNum, from, got, to)
			}
		}
		if got := a.KeptID("tt777"); got != "tt777" {
			t.Errorf("test %d: KeptID of another title = %q", testNum, got)
		}
	}
}

// TestLeaveOutMusicVideos checks only the items marked as music videos go, each
// counted once.
func TestLeaveOutMusicVideos(t *testing.T) {
	t.Parallel()
	p := newAtlasPulls()
	p.films = []pulledFilm{{film: "Q1", spot: "Q10"}, {film: "Q2", spot: "Q10"}, {film: "Q1", spot: "Q11"}}
	p.musicVideos = map[string]bool{"Q1": true, "Q3": true}
	if got := p.leaveOutMusicVideos(); got != 1 {
		t.Errorf("left out %d titles, want 1", got)
	}
	if len(p.films) != 1 || p.films[0].film != "Q2" {
		t.Errorf("films left = %+v, want only Q2", p.films)
	}
}

// TestAddShotInKeptID checks a title the categories list under an id left out
// joins the title that goes by the other one.
func TestAddShotInKeptID(t *testing.T) {
	t.Parallel()
	var file bytes.Buffer
	if err := shotin.Write(&file, shotin.Header{
		Places:  []shotin.Place{{Item: "Q220", Name: "Rome", Lat: 41, Lon: 12}},
		Sources: []shotin.Source{{Place: 0, Category: "a"}},
	}, []shotin.Title{{IMDBID: "tt0040225", Name: "Chandralekha", Sources: []int32{0}}}); err != nil {
		t.Fatal(err)
	}
	a := NewAtlas(New(), WithShotIn(func() io.Reader { return bytes.NewReader(file.Bytes()) }))
	p := newAtlasPulls()
	p.films = []pulledFilm{{film: "Q1", spot: "Q34", imdbID: "tt0361434"}, {film: "Q1", spot: "Q34", imdbID: "tt0040225"}}
	p.filmLabels["Q1"], p.spotLabels["Q34"] = "Chandralekha", "Chennai"
	p.kept, p.same = map[string]string{"Q1": "tt0361434"}, map[string]string{"tt0040225": "tt0361434"}
	if _, err := a.addShotIn(p, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	data := assembleAtlas(time.Unix(0, 0), p, nil, nil, nil)
	if len(data.Films) != 1 || data.Films[0].IMDBID != "tt0361434" || len(data.Films[0].Spots) != 2 {
		t.Errorf("titles = %+v, want one under tt0361434 with two places", data.Films)
	}
}
