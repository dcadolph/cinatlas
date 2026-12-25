package tmdb

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestNumbersListed checks the built-in list is whole and in order, and that
// none of its titles is one TMDB lacks.
func TestNumbersListed(t *testing.T) {
	t.Parallel()
	if len(numbersBIN)%numbersEach != 0 || len(numbersBIN) < 50_000*numbersEach {
		t.Fatalf("numbers.bin holds %d bytes", len(numbersBIN))
	}
	var last titleNumber
	for i := range len(numbersBIN) / numbersEach {
		number, id := listedAt(i)
		if number < last || number < 2 || id == 0 {
			t.Fatalf("title %d: number %d after %d, id %d", i, number, last, id)
		}
		if imdbID := fmt.Sprintf("tt%07d", id); lackingSet()[imdbID] {
			t.Errorf("%s has a number and is listed as missing", imdbID)
		}
		last = number
	}
}

// TestTitlesNumbered checks titles are found by medium and number, and that a
// film and a series with one number stay apart.
func TestTitlesNumbered(t *testing.T) {
	t.Parallel()
	c, asked := newTestLacking(t, func() (int, string) { return http.StatusOK, testNone })
	tests := []struct {
		Media string
		ID    int
		Want  []string
	}{
		{Media: "movie", ID: 597, Want: []string{"tt0120338"}},                       // Test 0: A film.
		{Media: model.MediaTV, ID: 119051, Want: []string{"tt13443470"}},             // Test 1: A series.
		{Media: model.MediaTV, ID: 1888761},                                          // Test 2: No such series.
		{Media: "", ID: 597}, {Media: "movie", ID: 0}, {Media: "movie", ID: 1 << 31}, // Test 3 to 5: No number.
	}
	for testNum, test := range tests {
		got := c.TitlesNumbered(test.Media, test.ID)
		if diff := cmp.Diff(test.Want, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d mismatch (-want +got):\n%s", testNum, diff)
		}
	}
	if *asked != 0 {
		t.Errorf("asked %d times, want none", *asked)
	}
}

// TestLearnNumber checks a new title's number is learned from either check, is
// kept once, and joins a title that already has it, and that only titles with
// no number are listed as such.
func TestLearnNumber(t *testing.T) {
	t.Parallel()
	body := `{"tv_results":[{"id":1999999,"name":"New"}]}`
	c, _ := newTestLacking(t, func() (int, string) { return http.StatusOK, body })
	const fresh, twin, missing = "tt99000001", "tt99000002", "tt0708416"
	ids := []string{"tt0120338", fresh, twin, missing}
	if diff := cmp.Diff([]string{fresh, twin}, c.Unnumbered(ids)); diff != "" {
		t.Errorf("unnumbered mismatch (-want +got):\n%s", diff)
	}
	for range 2 {
		if _, err := c.Learn(t.Context(), fresh); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Adult(t.Context(), twin); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{fresh, twin}, c.TitlesNumbered(model.MediaTV, 1999999)); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	if got := c.TitlesNumbered("movie", 1999999); len(got) != 0 {
		t.Errorf("the film with the same number is %v, want none", got)
	}
	if got := c.Unnumbered(ids); len(got) != 0 {
		t.Errorf("unnumbered = %v, want none", got)
	}
	body = testNone
	if _, err := c.Learn(t.Context(), "tt99000003"); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"tt99000003"}, c.Unnumbered([]string{"tt99000003"})); diff != "" {
		t.Errorf("a missing title got a number (-want +got):\n%s", diff)
	}
}

// TestCreditsCounted checks which credits a person's places are counted from.
func TestCreditsCounted(t *testing.T) {
	t.Parallel()
	const today = "2026-12-24"
	film := func(id int, date string) personCreditDTO {
		return personCreditDTO{ID: id, MediaType: "movie", Title: fmt.Sprint(id), ReleaseDate: date}
	}
	series := func(id, episodes int) personCreditDTO {
		return personCreditDTO{ID: id, MediaType: model.MediaTV, Name: fmt.Sprint(id), FirstAirDate: "2001-01-01",
			EpisodeCount: episodes}
	}
	job := func(c personCreditDTO, job string) personCreditDTO { c.Job = job; return c }
	adult := film(5, "2001-01-01")
	adult.Adult = true
	credits := combinedCredited{
		Cast: []personCreditDTO{film(1, today), film(2, "2026-12-25"), film(3, ""), series(4, 1), adult, series(6, 2), film(10, today)},
		Crew: []personCreditDTO{job(film(7, today), "Director"), job(film(8, today), "Producer"),
			job(series(9, 1), "Director"), job(film(10, today), "Producer")},
	}.creditModels(nil, today)
	out, acted, directed, worked := map[int]bool{}, map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, c := range credits {
		if c.Out {
			out[c.TMDBID] = true
		}
		if c.Acted {
			acted[c.TMDBID] = true
		}
		if c.Directed {
			directed[c.TMDBID] = true
		}
		if c.Worked {
			worked[c.TMDBID] = true
		}
	}
	if diff := cmp.Diff(map[int]bool{1: true, 4: true, 6: true, 7: true, 8: true, 9: true, 10: true}, out); diff != "" {
		t.Errorf("out mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[int]bool{1: true, 6: true, 10: true}, acted); diff != "" {
		t.Errorf("acted mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[int]bool{7: true}, directed); diff != "" {
		t.Errorf("directed mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[int]bool{1: true, 6: true, 7: true, 8: true, 10: true}, worked); diff != "" {
		t.Errorf("worked mismatch (-want +got):\n%s", diff)
	}
}

// TestCreditModelsKeepsMediaApart checks a film and a series that share a
// number and a name stay two credits.
func TestCreditModelsKeepsMediaApart(t *testing.T) {
	t.Parallel()
	credits := combinedCredited{Cast: []personCreditDTO{
		{ID: 9, MediaType: "movie", Title: "Fargo", ReleaseDate: "1996-03-08", Character: "Jerry"},
		{ID: 9, MediaType: "tv", Name: "Fargo", FirstAirDate: "2014-04-15", Character: "Lester"},
	}}.creditModels(nil, "2026-01-01")
	kinds := map[string]string{}
	for _, c := range credits {
		kinds[c.Kind] = c.Character
	}
	if diff := cmp.Diff(map[string]string{"movie": "Jerry", "tv": "Lester"}, kinds); diff != "" {
		t.Errorf("credits mismatch (-want +got):\n%s", diff)
	}
}
