package wikipedia

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestArticleStandIn checks which words prove that one place played another.
func TestArticleStandIn(t *testing.T) {
	t.Parallel()
	toronto, newYork := []string{"Toronto"}, []string{"New York City", "New York"}
	tests := []struct {
		Text string
		Pair StandInPair
		Want string
	}{{ // Test 0: One city stood in for another.
		Text: "The cast is large. Toronto stood in for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
		Want: "Toronto stood in for New York.",
	}, { // Test 1: The places the other way around prove nothing.
		Text: "New York stood in for Toronto.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 2: A phrase past a relative and small words.
		Text: "Scenes were shot in Picton, which doubled as a town in Canada's Yukon region.",
		Pair: StandInPair{Shot: []string{"Picton"}, Story: []string{"Yukon"}},
		Want: "Scenes were shot in Picton, which doubled as a town in Canada's Yukon region.",
	}, { // Test 3: A list where each place stood in.
		Text: "Filming was done in Spain, with Seville, Granada and Madrid all doubling for Tangier and Fez.",
		Pair: StandInPair{Shot: []string{"Granada"}, Story: []string{"Fez"}, Rivals: []string{"Madrid", "Seville"}},
		Want: "Filming was done in Spain, with Seville, Granada and Madrid all doubling for Tangier and Fez.",
	}, { // Test 4: Only the last place of a list stood in.
		Text: "It was filmed in Toronto and Prague, with Prague doubling for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork, Rivals: []string{"Prague"}},
	}, { // Test 5: A new clause has a subject of its own.
		Text: "The pool in Toronto was closed, Ascot Racecourse stood in for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 6: A place that opens the next clause was not played.
		Text: "Ascot Racecourse stood in for Shanghai Airport, and London's Broadgate Tower was used as the lobby.",
		Pair: StandInPair{Shot: []string{"Ascot Racecourse"}, Story: []string{"London"}},
	}, { // Test 7: A plan is no proof.
		Text: "The producers considered Toronto as a stand-in for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 8: A shoot near the place is not at it.
		Text: "A studio near Toronto doubled for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 9: Use as a plain location plays nothing.
		Text: "Toronto was used as a base before a location in New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 10: Recreated somewhere else.
		Text: "New York was recreated in Toronto.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
		Want: "New York was recreated in Toronto.",
	}, { // Test 11: Scenes set in one place and filmed in another, though both saw cameras.
		Text: "Filming began in New York. Scenes set in New York City were filmed in Downtown Toronto.",
		Pair: StandInPair{Shot: toronto, Story: newYork, StoryShot: true},
		Want: "Scenes set in New York City were filmed in Downtown Toronto.",
	}, { // Test 12: The shoot moved for scenes set elsewhere.
		Text: "Filming moved to Hawaii for the opening scenes set in Peru.",
		Pair: StandInPair{Shot: []string{"Hawaii"}, Story: []string{"Peru"}},
		Want: "Filming moved to Hawaii for the opening scenes set in Peru.",
	}, { // Test 13: The next sentence points back to the place.
		Text: "The film was shot in Toronto. The city doubled for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
		Want: "The film was shot in Toronto. The city doubled for New York.",
	}, { // Test 14: Pointing back at two places is unclear.
		Text: "The film was shot in Toronto and Prague. The city doubled for New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork, Rivals: []string{"Prague"}},
	}, { // Test 15: Set in one place and filmed in the other.
		Text: "The film is set in New York. It was shot in Toronto.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
		Want: "The film is set in New York. It was shot in Toronto.",
	}, { // Test 16: Set and filmed in one place and also filmed in another.
		Text: "The film is set in New York. It was shot in Toronto and New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork, StoryShot: true},
	}, { // Test 17: The article itself puts the shoot at the story's place.
		Text: "The film is set in New York. It was shot in Toronto. More was filmed in New York.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 18: Where a novel is set says nothing of the film.
		Text: "The novel is set in New York. The film was shot in Toronto.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 19: Part of another place's name is not the place.
		Text: "Toronto doubled for New Mexico.",
		Pair: StandInPair{Shot: toronto, Story: []string{"Mexico"}},
	}, { // Test 20: A two-letter code is never read.
		Text: "Toronto doubled for NY.",
		Pair: StandInPair{Shot: toronto, Story: []string{"NY"}},
	}, { // Test 21: Places matched one to one are not untangled.
		Text: "Toronto and Prague doubled for Boston and New York, respectively.",
		Pair: StandInPair{Shot: toronto, Story: newYork, Rivals: []string{"Prague"}},
	}, { // Test 22: The plot proves nothing.
		Text: "== Plot ==\nToronto doubled for New York.\n== Production ==\nIt was filmed.",
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Test 23: An empty article proves nothing.
		Pair: StandInPair{Shot: toronto, Story: newYork},
	}, { // Scenes set in one place say nothing of the next sentence's scene.
		Text: "The opening scenes set in Ohio were filmed at a school. " +
			"The scene at the station was filmed in Toronto.",
		Pair: StandInPair{Shot: toronto, Story: []string{"Ohio"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := ReadArticle(test.Text).StandIn(test.Pair)
			if diff := cmp.Diff(test.Want, got); diff != "" || ok != (test.Want != "") {
				t.Errorf("found %v, mismatch (-want +got):\n%s", ok, diff)
			}
		})
	}
}

// TestArticlePlotNames checks that only the plot can name a place there, by
// a whole name.
func TestArticlePlotNames(t *testing.T) {
	t.Parallel()
	a := ReadArticle("A film set in Paris.\n== Plot ==\nElise takes the train to [[Venice]].\n" +
		"== Cast ==\n* A man as the Duke of Milan\n== Production ==\nFilmed in Rome.")
	tests := []struct {
		Names     []string
		WantNamed bool
	}{{ // Test 0: The plot names it.
		Names: []string{"Venezia", "Venice"}, WantNamed: true,
	}, { // Test 1: The lead names it, not the plot.
		Names: []string{"Paris"},
	}, { // Test 2: The cast list does not count.
		Names: []string{"Milan"},
	}, { // Test 3: The production section does not count.
		Names: []string{"Rome"},
	}, { // Test 4: Part of a word is no name.
		Names: []string{"Ven"},
	}, { // Test 5: No names, nothing named.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := a.PlotNames(test.Names...); got != test.WantNamed {
				t.Errorf("PlotNames(%q) = %v, want %v", test.Names, got, test.WantNamed)
			}
		})
	}
}
