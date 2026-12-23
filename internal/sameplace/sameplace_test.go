package sameplace

import (
	"regexp"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// TestPairs checks every line of the hand list is whole, and that no record
// both goes and stays or goes twice.
func TestPairs(t *testing.T) {
	t.Parallel()
	item := regexp.MustCompile(`^Q[1-9][0-9]*$`)
	gone := map[string]bool{}
	for _, p := range All() {
		if !item.MatchString(p.Goes) || !item.MatchString(p.Stays) || p.Name == "" || p.Lat == 0 || p.Lon == 0 ||
			len(p.Names) == 0 || !strings.HasPrefix(p.Source, "https://") {
			t.Errorf("%s: the line lacks an item, a name, a point, or a source: %+v", p.Goes, p)
		}
		if gone[p.Goes] {
			t.Errorf("%s goes twice", p.Goes)
		}
		gone[p.Goes] = true
		for _, slug := range p.Slugs {
			if fold.Slug(slug) != slug {
				t.Errorf("%s: %q is no address", p.Goes, slug)
			}
		}
	}
	for _, p := range All() {
		if gone[p.Stays] {
			t.Errorf("%s stays for %s and goes itself", p.Stays, p.Goes)
		}
	}
}

// TestLookups checks an item and a typed name lead to the record that stays,
// and only by the whole name.
func TestLookups(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"Q24075247": "Q101546977", "Q101546977": "Q101546977", "Q90": "Q90", "": ""} {
		if got := Of(in); got != want {
			t.Errorf("Of(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"pinewood  atlanta": "Q101546977", "Pinewood Atlanta Studios": "Q101546977",
		"Pinewood": "", "Pinewood Studios": "", "Atlanta": "", "": ""} {
		if got := Named(in); got != want {
			t.Errorf("Named(%q) = %q, want %q", in, got, want)
		}
	}
}
