package wikidata

import (
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// adultTXT lists the IMDB id of every title with a recorded filming place
// that TMDB flags adult, one to a line, less the few it flags by mistake.
// TMDB answers that one title at a time, so the answer is kept here.
//
//go:embed adult.txt
var adultTXT string

// imdbIDPattern matches an IMDB title id.
var imdbIDPattern = regexp.MustCompile(`^tt\d{7,}$`)

// adultTitles returns the embedded list as a set. It panics on a malformed
// line, which only an edit to the file can cause.
var adultTitles = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for line := range strings.Lines(adultTXT) {
		id := strings.TrimSuffix(line, "\n")
		if !imdbIDPattern.MatchString(id) {
			panic(fmt.Sprintf("wikidata: malformed adult title %q", line))
		}
		out[id] = true
	}
	return out
})

// dropAdult removes the adult titles from the copy, so no place lists or
// counts them.
func (d *atlasData) dropAdult() {
	adult := adultTitles()
	d.Films = slices.DeleteFunc(d.Films, func(f atlasFilm) bool { return adult[f.IMDBID] })
}
