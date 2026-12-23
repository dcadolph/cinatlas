package gather

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

// TestLoadStudioNames checks which of the names Wikidata records count for a
// studio: none that is part of today's, none another place has, and none in
// another script.
func TestLoadStudioNames(t *testing.T) {
	t.Parallel()
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		query := r.Form.Get("query")
		if !strings.Contains(query, "wdt:P915") {
			_, _ = w.Write([]byte(rows("x=Q1 n=Disney_Studios_Australia g=en\nx=Q1 n=Fox_Studios_Australia g=en\n" +
				"x=Q1 n=福斯影城 g=zh\nx=Q2 n=Pinewood g=es\nx=Q2 n=Harbor_Studios g=en\n" +
				"x=Q101546977 n=Trilith_Studios g=en\n" +
				"x=Q3 n=Victorine_studios g=en\nx=Q3 n=Atlanta_Stages g=fr\nx=Q3 n=VSN g=en")))
			return
		}
		if !strings.Contains(query, `(wd:Q3 "Atlanta Stages"@fr)`) || strings.Contains(query, "VSN") {
			t.Errorf("names asked about: %s", query)
		}
		_, _ = w.Write([]byte(rows("x=Q3 n=Atlanta_Stages y=Q9")))
	}))
	defer host.Close()
	g := &gatherer{Config: Config{Dir: t.TempDir(), Progress: func(string) {}}, source: &wikibulk.Source{
		Client: host.Client(), Wikidata: host.URL, Wikipedia: host.URL, Progress: func(string) {},
		Sleep: func(context.Context, time.Duration) error { return nil }}}
	places := map[string]place{"Q1": {Label: "Disney Studios Australia"}, "Q2": {Label: "Pinewood Studios"},
		"Q3": {Label: "Studios de la Victorine"}, "Q4": {Label: "Harbor Studios"},
		"Q101546977": {Label: "Trilith Studios"}}
	got, err := g.loadStudioNames(t.Context(), []string{"Q1", "Q2", "Q3", "Q4", "Q101546977"}, places)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"Q1": {"Fox Studios Australia"}, "Q3": {"Victorine Studios"},
		"Q101546977": {"Pinewood Atlanta Studios"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("names mismatch (-want +got):\n%s", diff)
	}
}

// TestWeighStudios checks another name backs a studio, and is kept for the
// page only when it says something today's name does not.
func TestWeighStudios(t *testing.T) {
	t.Parallel()
	const fox, leavesden, riviera = "Films shot at Fox", "Films shot at Leavesden", "Films shot at Victorine"
	categories := map[string]category{fox: {Place: "Q1"}, leavesden: {Place: "Q2"}, riviera: {Place: "Q3"}}
	places := map[string]place{"Q1": {Label: "Disney Studios Australia"}, "Q2": {Label: "Warner Bros. Studios, Leavesden"},
		"Q3": {Label: "Studios de la Victorine"}}
	studios := map[string][]string{"Q1": {"Fox Studios Australia"}, "Q2": {"Leavesden Studios"},
		"Q3": {"Studios Riviera", "Victorine Studios"}}
	tests := []struct {
		Category, Text, WantAlso string
		WantBacked               bool
	}{{ // Test 0: Another name.
		Category: fox, Text: "Filming took place at Fox Studios Australia in Sydney.",
		WantBacked: true, WantAlso: "Fox Studios Australia",
	}, { // Test 1: Today's name.
		Category: fox, Text: "Filming took place at Disney Studios Australia.", WantBacked: true,
	}, { // Test 2: Today's name cut short.
		Category: leavesden, Text: "Some footage was filmed at Leavesden Studios.", WantBacked: true,
	}, { // Test 3: The other name is the later one.
		Category: riviera, Text: "It was shot at Victorine Studios (now known as Studios Riviera).", WantBacked: true,
	}, { // Test 4: Only part of the other name.
		Category: fox, Text: "Filming took place at Fox Studios in Los Angeles.",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			packed, err := pack(test.Text)
			if err != nil {
				t.Fatal(err)
			}
			got, err := weigh([]string{test.Category}, categories, places,
				map[string][]member{test.Category: {{Page: "A Film"}}}, map[string]article{"A Film": {Text: packed}}, studios)
			if err != nil {
				t.Fatal(err)
			}
			key := [2]string{"A Film", test.Category}
			if got.backed[key] != test.WantBacked || got.also[key] != test.WantAlso {
				t.Errorf("backed %v then %q, want %v and %q", got.backed[key], got.also[key], test.WantBacked, test.WantAlso)
			}
		})
	}
}
