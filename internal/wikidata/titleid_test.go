package wikidata

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestTitleID checks what each kind of recorded value stands for.
func TestTitleID(t *testing.T) {
	t.Parallel()
	for testNum, test := range []struct{ In, WantResult string }{
		{In: "tt0113277", WantResult: "tt0113277"},
		{In: "tt39817365/?ref_=fn_t_2", WantResult: "tt39817365"},
		{In: "https://www.imdb.com/title/tt13443470/episodes/?season=2", WantResult: "tt13443470"},
		{In: "tt0113277/tt0113277", WantResult: "tt0113277"},
		{In: "tt0113277 tt0120338", WantResult: ""},
		{In: "co0035761", WantResult: ""},
		{In: "ev0002006", WantResult: ""},
		{In: "ni65187738", WantResult: ""},
		{In: "nm0000199", WantResult: ""},
		{In: "", WantResult: ""},
	} {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := titleID(test.In); got != test.WantResult {
				t.Errorf("titleID(%q) = %q, want %q", test.In, got, test.WantResult)
			}
		})
	}
}

// TestCleanIDs checks a saved copy loses what is no title, that a season joins
// its series without bringing doubt to a place it had, and that a title filed
// under an address keeps its place and doubt under its own id.
func TestCleanIDs(t *testing.T) {
	t.Parallel()
	d := &atlasData{
		Films: []atlasFilm{
			{Title: "Series", IMDBID: "tt13443470", Spots: []int32{0}},
			{Title: "Company", IMDBID: "co0035761", Spots: []int32{0, 1}},
			{Title: "Season", IMDBID: "tt13443470/episodes/?season=2", Spots: []int32{0, 1}},
			{Title: "Copied", IMDBID: "tt39817365/?ref_=x", Spots: []int32{1}},
		},
		Unconfirmed: []atlasDrop{
			{IMDBID: "co0035761", Spot: 0, Why: DropSet},
			{IMDBID: "tt13443470/episodes/?season=2", Spot: 0, Why: DropSet},
			{IMDBID: "tt13443470/episodes/?season=2", Spot: 1, Why: DropSet},
			{IMDBID: "tt39817365/?ref_=x", Spot: 1, Why: DropCountry},
		},
		Dropped: []atlasDrop{{IMDBID: "co0035761", Spot: 1, Why: DropWrong}, {IMDBID: "tt39817365/?ref_=x", Spot: 0, Why: DropWrong}},
	}
	d.cleanIDs()
	want := &atlasData{
		Films: []atlasFilm{
			{Title: "Series", IMDBID: "tt13443470", Spots: []int32{0, 1}},
			{Title: "Copied", IMDBID: "tt39817365", Spots: []int32{1}},
		},
		Unconfirmed: []atlasDrop{
			{IMDBID: "tt13443470", Spot: 1, Why: DropSet},
			{IMDBID: "tt39817365", Spot: 1, Why: DropCountry},
		},
		Dropped: []atlasDrop{{IMDBID: "tt39817365", Spot: 0, Why: DropWrong}},
	}
	for name, pair := range map[string][2]any{
		"films": {want.Films, d.Films}, "unconfirmed": {want.Unconfirmed, d.Unconfirmed}, "dropped": {want.Dropped, d.Dropped},
	} {
		if diff := cmp.Diff(pair[0], pair[1]); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
		}
	}
}

// TestPullsCleanIDs checks the pulls and the live answers read ids the same way.
func TestPullsCleanIDs(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"co0035761": "", "tt39817365/?ref_=x": "tt39817365"} {
		row := sparqlRow{
			"film": {Value: "http://www.wikidata.org/entity/Q1"}, "spot": {Value: "http://www.wikidata.org/entity/Q2"},
			"imdb": {Value: in}, "filmLabel": {Value: "Film"}, "shotLabel": {Value: "Here"}, "setLabel": {Value: "There"},
		}
		p := newAtlasPulls()
		atlasPullList()[0].add(p, row)
		if got := p.films[0].imdbID; got != want {
			t.Errorf("pulled id for %q = %q, want %q", in, got, want)
		}
		var live sparqlResponse
		live.Results.Bindings = append(live.Results.Bindings, row)
		wantFilms := min(len(want), 1)
		if got := live.films(); len(got) != wantFilms || wantFilms == 1 && got[0].IMDBID != want {
			t.Errorf("films for %q = %+v, want %q", in, got, want)
		}
		if got := live.stands("Here", false, nil); len(got) != wantFilms || wantFilms == 1 && got[0].Films[0].IMDBID != want {
			t.Errorf("stands for %q = %+v, want %q", in, got, want)
		}
	}
}
