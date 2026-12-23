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

// TestArticleName checks the title looked up for a category, and the name
// other places in the country are looked up by.
func TestArticleName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name, Country, WantTitle, WantBare string
	}{{ // Test 0: A plain name.
		Name: "Films shot in Kyoto", Country: "Japan", WantTitle: "Kyoto", WantBare: "Kyoto",
	}, { // Test 1: The country after a comma tells it from no other place there.
		Name: "Films shot in Toledo, Spain", Country: "Spain", WantTitle: "Toledo, Spain", WantBare: "Toledo",
	}, { // Test 2: A state after a comma does.
		Name: "Films shot in Phoenix, Arizona", Country: "United States",
		WantTitle: "Phoenix, Arizona", WantBare: "Phoenix, Arizona",
	}, { // Test 3: A small word and a note in brackets.
		Name: "Television shows filmed in the Isabela (province)", Country: "Philippines",
		WantTitle: "Isabela (province)", WantBare: "Isabela",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := articleName(test.Name); got != test.WantTitle {
				t.Errorf("articleName = %q, want %q", got, test.WantTitle)
			}
			if got := bareName(test.Name, test.Country); got != test.WantBare {
				t.Errorf("bareName = %q, want %q", got, test.WantBare)
			}
		})
	}
}

// nameAnswers is what the fake Wikimedia says when places are found by name.
var nameAnswers = []struct{ part, text string }{
	{"prop=categories", `{"query":{"pages":[
		{"title":"Category:Films shot in Chennai","categories":[{"title":"Category:Films shot in Tamil Nadu"}]},
		{"title":"Category:Films shot in Tamil Nadu","categories":[{"title":"Category:Films shot in India by state"}]},
		{"title":"Category:Films shot in India by state","categories":[{"title":"Category:Films shot in India"},
			{"title":"Category:Films by state"}]},
		{"title":"Category:Films shot in Bijapur","categories":[{"title":"Category:Films shot in India"}]},
		{"title":"Category:Films shot in Bombay","categories":[{"title":"Category:Films shot in India"}]},
		{"title":"Category:Films shot in Aurangabad","categories":[{"title":"Category:Films shot in India"}]},
		{"title":"Category:Films shot in Toledo","categories":[{"title":"Category:Films shot in India"}]},
		{"title":"Category:Films shot in a Suburb","categories":[{"title":"Category:Films shot in India"}]}]}}`},
	{"titles=Category:", `{"query":{"pages":[{"title":"Category:Films shot in India","pageprops":{"wikibase_item":"Q1"}}]}}`},
	{"pq:P915", `x=Q1 l=Q668`},
	{"redirects=", `{"query":{"redirects":[{"from":"Chennai","to":"Madras"},
		{"from":"Bijapur","to":"Vijayapura"},{"from":"Bombay","to":"Mumbai"},
		{"from":"a Suburb","to":"Madras","tofragment":"Suburbs"}],
		"pages":[{"title":"Madras","pageprops":{"wikibase_item":"Q1352"}},
		{"title":"Tamil Nadu","pageprops":{"wikibase_item":"Q1445"}},
		{"title":"Vijayapura","pageprops":{"wikibase_item":"Q2"}},
		{"title":"Mumbai","pageprops":{"wikibase_item":"Q1156"}},
		{"title":"Aurangabad","pageprops":{"wikibase_item":"Q5","disambiguation":""}},
		{"title":"Toledo","pageprops":{"wikibase_item":"Q3"}}]}}`},
	{"skos:altLabel", "k=1 y=Q98\nk=0 y=Q97\nk=0 y=Q96"},
	{"SELECT DISTINCT ?y", "y=Q98\ny=Q97"},
	{"wdt:P625 ?c", "x=Q668 l=India c=Point(79_22)\nx=Q1352 l=Chennai c=Point(80_13)\nx=Q1445 l=Tamil_Nadu c=Point(78_11)\n" +
		"x=Q2 l=Vijayapura c=Point(75_16)\nx=Q1156 l=Mumbai c=Point(72_19)\nx=Q3 l=Toledo c=Point(-4_39)"},
	{"wdt:P17 ?a", "x=Q1352 a=Q1445\nx=Q1352 a=Q668\nx=Q1445 a=Q668\nx=Q2 a=Q668\nx=Q1156 a=Q668\nx=Q3 a=Q29\nx=Q97 a=Q1156"},
	{"wd:Q10864048", "x=Q668 k=Q6256\nx=Q1445 k=Q10864048"},
}

// TestPlaceByName walks categories that say nothing of their place. A state
// is proven by its country and then proves its city, through a category that
// only sorts others. A redirect counts unless its name is shared by a
// settlement neither inside the place nor around it. A place elsewhere, a name
// with several articles, and one that leads to a part of an article prove
// nothing.
func TestPlaceByName(t *testing.T) {
	t.Parallel()
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		var form strings.Builder
		for k, v := range r.Form {
			form.WriteString(k + "=" + v[0] + "&")
		}
		for _, a := range nameAnswers {
			if strings.Contains(form.String(), a.part) {
				text := a.text
				if r.Form.Has("query") {
					text = rows(text)
				}
				_, _ = w.Write([]byte(text))
				return
			}
		}
		t.Errorf("no answer for %s", form.String())
	}))
	defer host.Close()
	g := &gatherer{Config: Config{Dir: t.TempDir(), Progress: func(string) {}}, source: &wikibulk.Source{
		Client: host.Client(), Wikidata: host.URL, Wikipedia: host.URL, Progress: func(string) {},
		Sleep: func(context.Context, time.Duration) error { return nil }}}
	names := []string{"Films shot in Chennai", "Films shot in Tamil Nadu", "Films shot in Bijapur",
		"Films shot in Toledo", "Films shot in a Suburb", "Films shot in Bombay", "Films shot in Aurangabad",
		"Films shot in Lamphun"}
	before := map[string]category{}
	for _, name := range names {
		before[name] = category{How: unplaced}
	}
	after, places, err := g.placeByName(t.Context(), names, before)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]category{}
	for _, name := range names {
		got[name] = after[name]
		if before[name].How != unplaced {
			t.Errorf("%s changed in the map passed in", name)
		}
	}
	want := map[string]category{
		"Films shot in Chennai":    {Place: "Q1352", How: byName + "Films shot in Tamil Nadu"},
		"Films shot in Tamil Nadu": {Place: "Q1445", How: byName + "Films shot in India"},
		"Films shot in Bijapur":    {How: sharedName},
		"Films shot in Bombay":     {Place: "Q1156", How: byName + "Films shot in India"},
		"Films shot in Aurangabad": {How: severalArticles},
		"Films shot in Lamphun":    byHand["Films shot in Lamphun"],
		"Films shot in Toledo":     {How: noParent},
		"Films shot in a Suburb":   {How: noArticle},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("categories mismatch (-want +got):\n%s", diff)
	}
	if places["Q1352"].Label != "Chennai" {
		t.Errorf("Chennai is not among the places: %+v", places["Q1352"])
	}
}

// TestNamesakeTitled compares a category's place with the title of the article it
// leads to.
func TestNamesakeTitled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Asked, Title string
		Want         bool
	}{{ // Test 0: The same title.
		Asked: "Boston", Title: "Boston", Want: true,
	}, { // Test 1: A redirect to another name.
		Asked: "Bijapur", Title: "Vijayapura",
	}, { // Test 2: The whole title counts, with its note.
		Asked: "Georgia (U.S. state)", Title: "Georgia (U.S. state)", Want: true,
	}, { // Test 3: The country is not the state.
		Asked: "Georgia (U.S. state)", Title: "Georgia (country)",
	}, { // Test 4: Dropping the note does not make a match.
		Asked: "Georgia", Title: "Georgia (U.S. state)",
	}, { // Test 5: Nor does dropping the country.
		Asked: "Toledo, Spain", Title: "Toledo",
	}, { // Test 6: Only a leading "the", underscores and the first letter's case are ignored.
		Asked: "isle_of Man", Title: "The Isle of Man", Want: true,
	}, { // Test 7: The case of a later letter is not.
		Asked: "Isle Of Man", Title: "Isle of Man",
	}, { // Test 8: A first letter outside ASCII.
		Asked: "élancourt", Title: "Élancourt", Want: true,
	}, { // Test 9: No article.
		Asked: "Boston",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := (namesake{Title: test.Title}).titled(test.Asked); got != test.Want {
				t.Errorf("titled(%q) for %q = %t, want %t", test.Asked, test.Title, got, test.Want)
			}
		})
	}
}
