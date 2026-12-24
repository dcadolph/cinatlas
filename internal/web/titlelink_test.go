package web

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestUnaskedTitleLink checks a card, a films answer, and a page's facts keep
// a title without its poster on this site, and link one TMDB lacks nowhere
// while still showing its name and year.
func TestUnaskedTitleLink(t *testing.T) {
	t.Parallel()
	const (
		own     = "/movie?imdb=tt0000001"
		outside = "https://www.imdb.com/title/tt0000002/"
	)
	s := newTestServer(t)
	unasked := model.Movie{Title: "Unasked", Year: 1990, IMDBID: "tt0000001",
		IMDBURL: "https://www.imdb.com/title/tt0000001/"}
	lacking := model.Movie{Title: "Lacking", Year: 1991, IMDBID: "tt0000002", IMDBURL: outside, Unlisted: true}
	titles := []model.Movie{unasked, lacking}
	pages := map[string]pageData{
		"place":  {Place: &placeView{Name: "Dhaka", Path: "/place/dhaka"}, PlaceMovies: titles},
		"search": {PlaceHit: &placeHit{placeLink: placeLink{Name: "Dhaka"}}, AtMovies: titles},
	}
	near := nearPage{Heading: "Dhaka", Titles: []nearTitle{{Movie: unasked}, {Movie: lacking}}}
	draw := map[string]func(io.Writer) error{
		"near": func(w io.Writer) error { return s.tmpl.ExecuteTemplate(w, "nearResults", near) },
	}
	for name, data := range pages {
		draw[name] = func(w io.Writer) error { return s.tmpl.ExecuteTemplate(w, "index.html", data) }
	}
	for name, write := range draw {
		var page bytes.Buffer
		if err := write(&page); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{
			`href="` + own + `" title="Unasked (1990)"`, `<span class="shelf-title">Lacking</span>`,
			`<span class="year-badge">1991</span>`, `<div class="shelf-card shelf-flat">`,
		} {
			if !strings.Contains(page.String(), want) {
				t.Errorf("the %s page lacks %s", name, want)
			}
		}
		for _, link := range []string{`href="` + unasked.IMDBURL, `href="` + outside, `href="/movie?imdb=tt0000002`} {
			if strings.Contains(page.String(), link) {
				t.Errorf("the %s page has %s", name, link)
			}
		}
	}
	if got := toPlaceFilm(unasked).Link; got != own {
		t.Errorf("films answer link = %q, want %q", got, own)
	}
	if got := toPlaceFilm(lacking).Link; got != "" {
		t.Errorf("films answer link = %q, want none", got)
	}
	if got := briefFact(unasked).URL; got != siteURL+own {
		t.Errorf("fact address = %q, want %q", got, siteURL+own)
	}
	if got := briefFact(lacking); got.URL != "" || got.SameAs != outside {
		t.Errorf("fact address = %q, same as %q, want none and %q", got.URL, got.SameAs, outside)
	}
}
