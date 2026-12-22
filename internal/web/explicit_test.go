package web

import (
	"fmt"
	"testing"

	"github.com/dcadolph/cinatlas/internal/model"
)

// heatIMDB is the IMDB id the test server gives Heat.
const heatIMDB = "tt0113277"

// TestExplicitTitleSitsOut checks that a title on the explicit hand list sits
// out of the title prompts, the home shelves, and the pins, and that the same
// title off the list stays in.
func TestExplicitTitleSitsOut(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Hand       map[string]bool
		WantDetail string
		WantPass   bool
		WantShelf  bool
		WantPin    bool
	}{{ // Test 0: Off the hand list, Heat stays everywhere.
		WantDetail: "3 places, 1 stand-ins", WantPass: true, WantShelf: true,
	}, { // Test 1: On the hand list, Heat sits out everywhere.
		Hand: map[string]bool{heatIMDB: true}, WantDetail: "explicit", WantPin: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.explicitHand = test.Hand
			verdict, err := s.checkTitle(t.Context(), "heat")
			if err != nil {
				t.Fatalf("checkTitle: %v", err)
			}
			if verdict.Detail != test.WantDetail || verdict.Pass != test.WantPass {
				t.Errorf("title check = %+v, want %q and pass %v", verdict, test.WantDetail, test.WantPass)
			}
			heat := model.Movie{TMDBID: 1, Title: "Heat"}
			if got := s.titleFloored(t.Context(), heat); got != test.WantShelf {
				t.Errorf("titleFloored = %v, want %v", got, test.WantShelf)
			}
			if got := s.pinFilmExplicit(t.Context(), "Heat"); got != test.WantPin {
				t.Errorf("pinFilmExplicit = %v, want %v", got, test.WantPin)
			}
		})
	}
}

// TestPinFilmExplicitNamesake checks that a pin's film is read only when the
// first search match carries its name exactly.
func TestPinFilmExplicitNamesake(t *testing.T) {
	t.Parallel()
	s := newTestServer(t)
	s.explicitHand = map[string]bool{heatIMDB: true}
	if s.pinFilmExplicit(t.Context(), "Heat 2") {
		t.Error("a namesake match marked the pin film explicit")
	}
}
