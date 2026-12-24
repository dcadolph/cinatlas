package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestParseQuestion checks that the sentences people type reach the right
// question with the subject as they typed it, and that plain names and titles
// are left for the normal search.
func TestParseQuestion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult question
		WantOK     bool
	}{{ // Test 0: The home page's own wording, typed back.
		In: "Which cities have played New York?", WantResult: question{askStandIns, "New York"}, WantOK: true,
	}, { // Test 1: Another place noun and verb.
		In: "what places stood in for Paris", WantResult: question{askStandIns, "Paris"}, WantOK: true,
	}, { // Test 2: Who has doubled for a place.
		In: "Who has doubled for Chicago?", WantResult: question{askStandIns, "Chicago"}, WantOK: true,
	}, { // Test 3: Body doubles for a place.
		In: "body doubles for Seattle", WantResult: question{askStandIns, "Seattle"}, WantOK: true,
	}, { // Test 4: What a place has pretended to be.
		In: "What has Vancouver pretended to be?", WantResult: question{askDisguises, "Vancouver"}, WantOK: true,
	}, { // Test 5: A place's body doubles.
		In: "Malta body doubles", WantResult: question{askDisguises, "Malta"}, WantOK: true,
	}, { // Test 6: What was shot at a place.
		In: "What was shot in Wadi Rum?", WantResult: question{askPlace, "Wadi Rum"}, WantOK: true,
	}, { // Test 7: Movies filmed at a place, with a polite opening.
		In: "show me movies filmed in Prague", WantResult: question{askPlace, "Prague"}, WantOK: true,
	}, { // Test 8: What films were made near a place.
		In: "which films were made near Monument Valley", WantResult: question{askPlace, "Monument Valley"},
		WantOK: true,
	}, { // Test 9: Where a film was filmed.
		In: "Where was Fargo really filmed?", WantResult: question{askTitle, "Fargo"}, WantOK: true,
	}, { // Test 10: Where they shot a series.
		In: "where did they film Breaking Bad", WantResult: question{askTitle, "Breaking Bad"}, WantOK: true,
	}, { // Test 11: Filming locations for a title.
		In: "The Godfather filming locations", WantResult: question{askTitle, "The Godfather"}, WantOK: true,
	}, { // Test 12: Everywhere a person has filmed.
		In: "Everywhere Bryan Cranston has filmed", WantResult: question{askCareer, "Bryan Cranston"}, WantOK: true,
	}, { // Test 12b: Where a person's titles were filmed, as the home page asks it.
		In: "Where Bryan Cranston's titles were filmed", WantResult: question{askCareer, "Bryan Cranston"}, WantOK: true,
	}, { // Test 13: Where a person has filmed.
		In: "where has Emma Stone filmed?", WantResult: question{askCareer, "Emma Stone"}, WantOK: true,
	}, { // Test 14: A city name alone searches as typed.
		In: "Vancouver", WantOK: false,
	}, { // Test 15: A title that starts like a question searches as typed.
		In: "Where Eagles Dare", WantOK: false,
	}, { // Test 16: A person's name searches as typed.
		In: "Bryan Cranston", WantOK: false,
	}, { // Test 17: Who played a role is about actors, not places.
		In: "who played Batman", WantOK: false,
	}, { // Test 18: A title with the word filmed in it but no question shape.
		In: "Filmed in Supermarionation", WantOK: false,
	}, { // Test 19: A curly apostrophe and extra spaces still read.
		In: "  what’s  shot in   Iceland ", WantResult: question{askPlace, "Iceland"}, WantOK: true,
	}, { // Test 20: The city-of prefix is dropped.
		In: "what was filmed in the city of Toronto", WantResult: question{askPlace, "Toronto"}, WantOK: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := parseQuestion(test.In)
			if ok != test.WantOK {
				t.Fatalf("parseQuestion(%q) ok = %v, want %v (got %+v)", test.In, ok, test.WantOK, got)
			}
			if diff := cmp.Diff(test.WantResult, got); ok && diff != "" {
				t.Errorf("parseQuestion(%q) mismatch (-want +got):\n%s", test.In, diff)
			}
		})
	}
}

// TestSearchAnswersQuestions checks that search redirects a question to the
// page that answers it, resolving a title question to the film itself.
func TestSearchAnswersQuestions(t *testing.T) {
	t.Parallel()
	routes := newTestServer(t).Routes()
	tests := []struct {
		In           string
		WantLocation string
	}{{ // Test 0: Stand-ins go to the flipped doubles page.
		In: "Which cities have played New York?", WantLocation: "/doubles?q=New+York+City&reverse=1",
	}, { // Test 1: A place question goes to the place page.
		In: "what was filmed in Los Angeles", WantLocation: "/place?q=Los+Angeles",
	}, { // Test 2: A career question goes to the person's globe.
		In: "where has Michael Mann filmed", WantLocation: "/globe?q=Michael+Mann",
	}, { // Test 3: A title question lands on the film itself.
		In: "where was Heat filmed", WantLocation: "/movie/1-heat",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/search?q="+url.QueryEscape(test.In), nil)
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, req)
			if rec.Code != http.StatusFound {
				t.Fatalf("GET /search?q=%q = %d, want 302", test.In, rec.Code)
			}
			if got := rec.Header().Get("Location"); got != test.WantLocation {
				t.Errorf("redirect = %q, want %q", got, test.WantLocation)
			}
		})
	}
}

// TestPlaceName checks that short names expand to their city and every other
// name passes through as typed.
func TestPlaceName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: New York alone means the city, not the state.
		In: "New York", WantResult: "New York City",
	}, { // Test 1: An abbreviation in any case expands.
		In: " nyc ", WantResult: "New York City",
	}, { // Test 2: LA expands.
		In: "LA", WantResult: "Los Angeles",
	}, { // Test 3: Any other name is kept, trimmed.
		In: " Wadi Rum ", WantResult: "Wadi Rum",
	}, { // Test 4: The full city name is kept.
		In: "New York City", WantResult: "New York City",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := placeName(test.In); got != test.WantResult {
				t.Errorf("placeName(%q) = %q, want %q", test.In, got, test.WantResult)
			}
		})
	}
}
