package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestDoublesPage checks both directions, the empty form, and the case where a
// place has no recorded stand-ins.
func TestDoublesPage(t *testing.T) {
	t.Parallel()
	site := newSite(t)

	tests := []struct {
		Name       string
		Path       string
		WantStatus int
		Want       []string
		WantNone   []string
	}{{ // Test 0: The bare page offers the form and seeds some places to try.
		Name: "empty form", Path: "/doubles", WantStatus: http.StatusOK,
		Want:     []string{"The great fakes", `<h3 class="fake-pair">Toronto as Chicago</h3>`, "Heat", "km apart", "Filmed here, set elsewhere", "/doubles?q=Berlin"},
		WantNone: []string{`class="doubles-head"`, `class="doubles-count"`},
	}, { // Test 1: A proven pair leads and the rest are folded below it.
		Name: "forward", Path: "/doubles?q=Toronto", WantStatus: http.StatusOK,
		Want: []string{"What Toronto has pretended to be", "Only 1 confirmed stand-in so far.", "Toronto as Chicago", "Heat",
			`<details class="unproven">`, "We haven't confirmed", "Set in New York City", "Titanic"},
		WantNone: []string{"What has pretended to be Toronto"},
	}, { // Test 2: The flipped question.
		Name: "reverse", Path: "/doubles?q=Chicago&reverse=1", WantStatus: http.StatusOK,
		Want: []string{"What has pretended to be Chicago", "Toronto as Chicago", "Filmed in New York City"},
	}, { // Test 3: Nothing proven says so, and the claim words stay off the rest.
		Name: "unproven only", Path: "/doubles?q=Vancouver", WantStatus: http.StatusOK,
		Want:     []string{"No confirmed stand-ins yet.", "Set in New York City", "Titanic", "3,904 km apart"},
		WantNone: []string{"Vancouver as "},
	}, { // Test 4: A place with nothing recorded says so and why.
		Name: "no stand-ins", Path: "/doubles?q=nowhere", WantStatus: http.StatusNotFound,
		Want: []string{"No recorded stand-ins", "thin outside film hubs"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			status, body := fetch(t, site, test.Path)
			if status != test.WantStatus {
				t.Errorf("status = %d, want %d", status, test.WantStatus)
			}
			for _, want := range test.Want {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %q", want)
				}
			}
			for _, none := range test.WantNone {
				if strings.Contains(body, none) {
					t.Errorf("body should not contain %q", none)
				}
			}
		})
	}
}
