package sin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestParseOverrides checks the hand list parser accepts a good entry and
// refuses every malformed one.
func TestParseOverrides(t *testing.T) {
	t.Parallel()
	const good = "[[film]]\ntmdb_id = 7\ntitle = \"Film\"\npoints = 4\nreason = \"why\"\n"
	tests := []struct {
		WantPoints int
		Want       error
		In         string
	}{{ // Test 0: A good entry.
		In: good, WantPoints: 4, Want: nil,
	}, { // Test 1: Points above five.
		In: "[[film]]\ntmdb_id = 7\ntitle = \"Film\"\npoints = 6\nreason = \"why\"\n", Want: ErrOverrides,
	}, { // Test 2: Points below one.
		In: "[[film]]\ntmdb_id = 7\ntitle = \"Film\"\npoints = 0\nreason = \"why\"\n", Want: ErrOverrides,
	}, { // Test 3: No reason.
		In: "[[film]]\ntmdb_id = 7\ntitle = \"Film\"\npoints = 2\n", Want: ErrOverrides,
	}, { // Test 4: No id.
		In: "[[film]]\ntitle = \"Film\"\npoints = 2\nreason = \"why\"\n", Want: ErrOverrides,
	}, { // Test 5: The same film twice.
		In: good + good, Want: ErrOverrides,
	}, { // Test 6: Not TOML.
		In: "[[film]\n", Want: ErrOverrides,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := parseOverrides(test.In)
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if err == nil && got[7].Points != test.WantPoints {
				t.Errorf("points = %d, want %d", got[7].Points, test.WantPoints)
			}
		})
	}
}

// TestEmbeddedOverrides checks the shipped hand list parses and holds the
// entry the design started it with.
func TestEmbeddedOverrides(t *testing.T) {
	t.Parallel()
	want := Override{
		TMDBID: 152584, Title: "Blue Is the Warmest Color", Points: 4,
		Reason: "explicit sex scenes, lightly tagged on TMDB",
	}
	if diff := cmp.Diff(want, overrides[152584]); diff != "" {
		t.Errorf("entry mismatch (-want +got):\n%s", diff)
	}
}

// TestStrong checks which scores rest on a strong anchor: one of weight four
// or more, or two different anchors, never a booster.
func TestStrong(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantStrong bool
		In         []string
	}{{ // Test 0: One weight 3 anchor plus a booster, like Hellraiser.
		In: []string{"bdsm", "seduction"}, WantStrong: false,
	}, { // Test 1: One weight 3 anchor alone, like Nosferatu.
		In: []string{"eroticism"}, WantStrong: false,
	}, { // Test 2: Two mild anchors, like It Follows.
		In: []string{"voyeurism", "nudity"}, WantStrong: true,
	}, { // Test 3: One weight 4 anchor, like The Boy Next Door.
		In: []string{"erotic thriller", "infidelity"}, WantStrong: true,
	}, { // Test 4: No tags.
		In: nil, WantStrong: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := heat(test.In).strong(); got != test.WantStrong {
				t.Errorf("heat(%v).strong() = %v, want %v", test.In, got, test.WantStrong)
			}
		})
	}
}

// TestFindStrongShelf checks the opening shelf's rule end to end: a single
// mild anchor is culled, two anchors pass, and a hand list film with a single
// anchor passes with its points added.
func TestFindStrongShelf(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/keyword", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":501,"name":"eroticism"}]}`))
	})
	mux.HandleFunc("/discover/movie", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[
			{"id":51,"title":"One Mild","release_date":"2001-01-01"},
			{"id":52,"title":"Two Anchors","release_date":"2002-01-01"},
			{"id":152584,"title":"Listed","release_date":"2013-01-01"}]}`))
	})
	mux.HandleFunc("/movie/51", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":51,"vote_count":9000,
			"keywords":{"keywords":[{"name":"Bdsm"},{"name":"Seduction"}]}}`))
	})
	mux.HandleFunc("/movie/52", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":52,"vote_count":500,
			"keywords":{"keywords":[{"name":"Voyeurism"},{"name":"Nudity"}]}}`))
	})
	mux.HandleFunc("/movie/152584", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":152584,"vote_count":5000,
			"keywords":{"keywords":[{"name":"Eroticism"},{"name":"Lesbian Relationship"}]}}`))
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)

	got, err := newFinder(t, backend).Find(context.Background(), RoomQuery())
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	var titles []string
	for _, r := range got.Results {
		titles = append(titles, fmt.Sprintf("%s %d", r.Movie.Title, r.Score))
	}
	if diff := cmp.Diff([]string{"Listed 8", "Two Anchors 3"}, titles); diff != "" {
		t.Errorf("shelf mismatch (-want +got):\n%s", diff)
	}
}
