package wikipedia

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestFilmedTitles checks which links a filming section's sentences name as
// where shooting happened.
func TestFilmedTitles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult map[string]bool
		In         string
	}{{ // Test 0: Empty wikitext.
		In: "", WantResult: nil,
	}, { // Test 1: Places after a filming phrase, with piped and anchored links.
		In: "Filming took place in [[Kitulgala]], [[Sri_Lanka|Sri Lanka]], and at " +
			"[[Pinewood Studios#Stages|Pinewood]].",
		WantResult: map[string]bool{"Kitulgala": true, "Sri Lanka": true, "Pinewood Studios": true},
	}, { // Test 2: A place before the filming phrase is not kept.
		In:         "The [[General Post Office, Melbourne|Post Office]] was filmed as the navy.",
		WantResult: nil,
	}, { // Test 3: Distance markers and stand-ins are dropped.
		In: "Filming took place outside [[Hondo, Texas|Hondo]], near [[San Antonio]]. " +
			"Scenes were shot at [[Sirkeci railway station]], which was used for [[Belgrade]].",
		WantResult: map[string]bool{"Sirkeci railway station": true},
	}, { // Test 4: A shoot that did not happen, or is disputed, is dropped.
		In: "It was not filmed in [[Long Island]]. Some sources say it was filmed at " +
			"[[Beverly Estate]]. They were denied permission and never shot at [[Bellevue Hospital]].",
		WantResult: nil,
	}, { // Test 5: A phrase in an earlier sentence does not carry over.
		In:         "It was shot in [[Paris]]. The author was born in [[Lyon]].",
		WantResult: map[string]bool{"Paris": true},
	}, { // Test 6: Citations, templates, files, and categories carry no places.
		In: "It was filmed in [[Toronto]].<ref>{{cite web|work=[[Variety (magazine)|Variety]]}}</ref> " +
			"Shot in {{lang|fr|[[Lille]]}} and [[File:Set.jpg|thumb|shot in [[Rome]]]] " +
			"[[Category:Films shot in Oslo]].",
		WantResult: map[string]bool{"Toronto": true, "Rome": true},
	}, { // Test 7: A lowercase target is reported with a capital first letter.
		In:         "Location shooting in [[ölüdeniz]] lasted a week.",
		WantResult: map[string]bool{"Ölüdeniz": true},
	}, { // Test 8: A festival after the shoot is dropped.
		In: "Principal photography began in [[Toronto]] and it premiered at " +
			"[[Toronto International Film Festival|TIFF]].",
		WantResult: map[string]bool{"Toronto": true},
	}, { // Test 9: A direction marker, a birthplace, and an area are dropped.
		In: "Scenes were filmed at [[Karekare]], west of [[Auckland]]. It was shot in " +
			"[[Kenya]] with the [[Zanzibar]]-born actor. Filming began in the [[Asheville]] area.",
		WantResult: map[string]bool{"Karekare": true, "Kenya": true},
	}, { // Test 10: A pilot shot down, a screen test, and a camera shot are dropped.
		In: "He was shot down over [[Austria]]. Malden filmed a screen test of " +
			"[[Actors Studio]] members. In the panning shot, the towers of [[Goldington]] show.",
		WantResult: nil,
	}, { // Test 11: A shoot stated as a condition is dropped.
		In:         "He asked that the film be shot on location in [[Tahiti]].",
		WantResult: nil,
	}, { // Test 12: Footage that was cut from the film is dropped.
		In: "Some filming took place on the [[USS Texas]], but these scenes were cut. " +
			"It was shot in [[Rome]]. The cut was long.",
		WantResult: map[string]bool{"Rome": true},
	}, { // Test 13: Hedged, denied, and nearby shoots are dropped, plain ones kept.
		In: "Other scenes may have been shot in [[St Kilda]], and possibly [[Eltham]]. " +
			"No filming was done in [[Marienbad]]. It was filmed at a house next to " +
			"[[Roman Forum|the Forum]], about six miles southeast of [[Builth Wells]]. " +
			"Filming began in May in [[Toronto]] at the University of [[Ottawa]].",
		WantResult: map[string]bool{"Toronto": true, "Ottawa": true},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := map[string]bool{}
			for title := range filmedTitles(test.In) {
				got[title] = true
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFilmingAt checks where a filming section first puts the shoot at a
// place, by a link or by its plain name.
func TestFilmingAt(t *testing.T) {
	t.Parallel()
	f := NewFilming([]model.Location{{Name: "Leeds"}}, "The story is set in [[Paris]]. Filming took place in "+
		"[[Leeds]] and [[Trilith Studios|Pinewood Atlanta Studios]]. It was shot in Hull. "+
		"The cast flew to [[Madrid]] between shooting scenes.")
	at := func(name string) int { return strings.Index(f.text, name) + 1 }
	tests := []struct {
		In         []string
		WantResult int
	}{
		{In: []string{"Leeds"}, WantResult: at("Leeds")},              // Test 0: Linked.
		{In: []string{"Trilith Studios"}, WantResult: at("Pinewood")}, // Test 1: Linked under another name.
		{In: []string{"Hull", ""}, WantResult: at("Hull")},            // Test 2: Named in plain text.
		{In: []string{"Paris"}},                                       // Test 3: Only the story's.
		{In: []string{"Hull", "Leeds"}, WantResult: at("Leeds")},      // Test 4: The first of two names.
		{In: []string{"Madrid"}},                                      // Test 6: Only near talk of the shoot.
		{In: nil},                                                     // Test 5: No name.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := f.At(test.In...); got != test.WantResult {
				t.Errorf("At(%q) = %d, want %d", test.In, got, test.WantResult)
			}
		})
	}
	if f.Places[0].Article != at("Leeds") {
		t.Errorf("Article = %d, want %d", f.Places[0].Article, at("Leeds"))
	}
	if !f.Speaks("Madrid") || f.Speaks("Paris", "") || (*Filming)(nil).Speaks("Leeds") {
		t.Error("only Madrid is spoken of with the shoot")
	}
	if got := (*Filming)(nil).At("Leeds"); got != 0 {
		t.Errorf("no section: At = %d, want 0", got)
	}
}
