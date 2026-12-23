package web

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestUnaskedTitleLink checks a card, a films answer, and a page's facts keep
// a title without its poster on this site, and send one TMDB lacks to IMDB.
func TestUnaskedTitleLink(t *testing.T) {
	t.Parallel()
	const (
		own     = "/movie?imdb=tt0000001"
		outside = "https://www.imdb.com/title/tt0000002/"
	)
	s := newTestServer(t)
	unasked := model.Movie{Title: "Unasked", Year: 1990, IMDBID: "tt0000001",
		IMDBURL: "https://www.imdb.com/title/tt0000001/"}
	lacking := model.Movie{Title: "Lacking", IMDBID: "tt0000002", IMDBURL: outside, Unlisted: true}
	titles := []model.Movie{unasked, lacking}
	pages := map[string]pageData{
		"place":  {Place: &placeView{Name: "Dhaka", Path: "/place/dhaka"}, PlaceMovies: titles},
		"search": {PlaceHit: &placeHit{placeLink: placeLink{Name: "Dhaka"}}, AtMovies: titles},
	}
	for name, data := range pages {
		var page bytes.Buffer
		if err := s.tmpl.ExecuteTemplate(&page, "index.html", data); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{
			`href="` + own + `" title="Unasked (1990)"`, `href="` + outside + `" title="Lacking on IMDB"`,
		} {
			if !strings.Contains(page.String(), want) {
				t.Errorf("the %s page lacks %s", name, want)
			}
		}
		if strings.Contains(page.String(), unasked.IMDBURL) {
			t.Errorf("the %s page sends an unasked title to IMDB", name)
		}
	}
	if got := toPlaceFilm(unasked).Link; got != own {
		t.Errorf("films answer link = %q, want %q", got, own)
	}
	if got := toPlaceFilm(lacking).Link; got != outside {
		t.Errorf("films answer link = %q, want %q", got, outside)
	}
	if got := briefFact(unasked).URL; got != siteURL+own {
		t.Errorf("fact address = %q, want %q", got, siteURL+own)
	}
	if got := briefFact(lacking).URL; got != outside {
		t.Errorf("fact address = %q, want %q", got, outside)
	}
}
