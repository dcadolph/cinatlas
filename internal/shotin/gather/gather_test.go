package gather

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/shotin"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

// TestLeadPlace checks which link of a category page counts as its place.
func TestLeadPlace(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: The plain form.
		In: "Films shot in [[Austin, Texas]].", WantResult: "Austin, Texas",
	}, { // Test 1: Templates and notes before it.
		In: "{{Portal|Film|{{x|in [[Rome]]}}}}<!-- in [[Paris]] -->\nFilms shot partly in [[London]], [[England]].", WantResult: "London",
	}, { // Test 2: A piped link and a section.
		In: "Shot at [[Pinewood_Studios#Stages|Pinewood]].", WantResult: "Pinewood Studios",
	}, { // Test 3: Only parent categories.
		In: "[[Category:Films shot in Texas|Austin]]",
	}, { // Test 4: Nothing at all.
		In: "",
	}, { // Test 5: Words held in a template.
		In: "{{Category explanation|films partly shot in [[Chennai]] and its suburbs.}}", WantResult: "Chennai",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, leadPlace(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLeadsOf checks what a category's page leads to. Its name alone leads
// nowhere.
func TestLeadsOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name, Text string
		WantResult []lead
	}{{ // Test 0: Only parent categories.
		Name: "Films shot in Toledo, Spain", Text: "[[Category:Films shot in Spain by city|Toledo]]",
	}, { // Test 1: A main article, spaced oddly.
		Name: "Films shot at Weissensee Studios", Text: "{{CatAutoTOC}}{{Catmain|Weissensee  Studios}}",
		WantResult: []lead{{"Weissensee Studios", byMain}},
	}, { // Test 2: The first words link the studio's city, not the studio.
		Name: "Films shot at Stone Street Studios", Text: "Films made at Stone Street Studios in [[Wellington]].",
	}, { // Test 3: A related category is no main article.
		Name: "Television shows shot in Ohio", Text: "{{See also|Category:Television shows set in Ohio}}",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, leadsOf(test.Name, test.Text), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSharesWord checks a lead that links something else is not trusted.
func TestSharesWord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Category, Title string
		WantResult      bool
	}{
		{Category: "Films shot in Austin, Texas", Title: "Austin, Texas", WantResult: true}, // Test 0: The same.
		{Category: "Films shot in Vancouver", Title: "Canada"},                              // Test 1: Its country.
		{Category: "Films shot on the Isle of Man", Title: "List of films"},                 // Test 2: Small words only.
	}
	for testNum, test := range tests {
		if got := sharesWord(test.Category, test.Title); got != test.WantResult {
			t.Errorf("test %d: sharesWord = %v, want %v", testNum, got, test.WantResult)
		}
	}
}

// TestPlaceWide checks a state is wide and a city state is not.
func TestPlaceWide(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Classes    []string
		WantResult bool
	}{
		{Classes: []string{"Q10864048"}, WantResult: true}, // Test 0: A state.
		{Classes: []string{"Q10864048", "Q515"}},           // Test 1: Berlin.
		{Classes: nil},                                     // Test 2: A studio.
	}
	for testNum, test := range tests {
		if got := (place{Classes: test.Classes}).wide(); got != test.WantResult {
			t.Errorf("test %d: wide = %v, want %v", testNum, got, test.WantResult)
		}
	}
}

// TestUnfit checks which places a category cannot stand for.
func TestUnfit(t *testing.T) {
	t.Parallel()
	country := []string{"Q6256"}
	tests := []struct {
		Name, Item, Label, WantResult string
		Classes                       []string
	}{{ // Test 0: A country given for a city inside it.
		Name: "Films shot in Helsinki", Item: "Q33", Label: "Finland", Classes: country,
		WantResult: "place is the country around the one named",
	}, { // Test 1: The country is only the part after the comma.
		Name: "Films shot in Perth, Western Australia", Item: "Q408", Label: "Australia", Classes: country,
		WantResult: "place is the country around the one named",
	}, { // Test 2: The country itself.
		Name: "Films shot in Finland", Item: "Q33", Label: "Finland", Classes: country,
	}, { // Test 3: The country by its longer name.
		Name: "Films shot in China", Item: "Q148", Label: "People's Republic of China", Classes: country,
	}, { // Test 4: A city by another spelling.
		Name: "Films shot in Marrakesh", Item: "Q101625", Label: "Marrakech", Classes: []string{"Q515"},
	}, { // Test 5: A company in place of its studios.
		Name: "Films shot at Göttingen Studios", Item: "Q30166817", Label: "Filmaufbau GmbH",
		WantResult: "place is a company",
	}, { // Test 6: No name.
		Name: "Films shot in Oulu", Item: "Q1", WantResult: "place has no name",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			p := place{Label: test.Label, Coord: "Point(1 2)", Classes: test.Classes}
			if got := unfit(test.Name, category{Place: test.Item}, p); got != test.WantResult {
				t.Errorf("unfit = %q, want %q", got, test.WantResult)
			}
		})
	}
}

// TestJournal checks a journal keeps its answers and drops a line cut short.
func TestJournal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	j, err := openJournal[int](dir, "j.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := j.add(map[string]int{"a": 1, "b": 2}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "j.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"k":"c","v`)
	if err != nil || f.Close() != nil {
		t.Fatal(err)
	}
	if j, err = openJournal[int](dir, "j.jsonl"); err != nil {
		t.Fatal(err)
	}
	if err := j.add(map[string]int{"c": 3}); err != nil {
		t.Fatal(err)
	}
	if j, err = openJournal[int](dir, "j.jsonl"); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]int{"a": 1, "b": 2, "c": 3}, j.have); diff != "" {
		t.Errorf("answers mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"d"}, j.lacks([]string{"d", "a", "d"})); diff != "" {
		t.Errorf("lacks mismatch (-want +got):\n%s", diff)
	}
}

// answers is what the fake Wikimedia says to each request, picked by a part
// of the request.
var answers = []struct{ part, text string }{
	{"acprefix=Films shot in ", `{"query":{"allcategories":[{"category":"Films shot in Austin, Texas","pages":3},
		{"category":"Films shot in Texas","pages":2},{"category":"Films shot in Technicolor","pages":1},
		{"category":"Films shot in Nowhere","pages":0}]}}`},
	{"acprefix=", `{"query":{"allcategories":[]}}`},
	{"wdt:P1448 ?n", ""},
	{"?x wdt:P31 ?kind", "x=Q16559 kind=Q515\nx=Q16559 kind=Q21518270"},
	{"titles=Office Space|Paris, Texas (film)", `{"query":{"pages":[
		{"title":"Office Space","revisions":[{"slots":{"main":{"content":"Filming took place in Austin, Texas."}}}]},
		{"title":"Paris, Texas (film)","revisions":[{"slots":{"main":{"content":"A road movie by Wim Wenders."}}}]}]}}`},
	{"prop=categories", `{"query":{"pages":[{"title":"Category:Films shot in Technicolor","categories":[
		{"title":"Category:Color films"},{"title":"Category:Films shot in Texas"}]}]}}`},
	{"titles=Technicolor", `{"query":{"pages":[{"title":"Technicolor","pageprops":{"wikibase_item":"Q15"}}]}}`},
	{"redirects=", `{"query":{"redirects":[{"from":"Austin, TX","to":"Austin"}],
		"pages":[{"title":"Austin","pageprops":{"wikibase_item":"Q16559"}}]}}`},
	{"rvprop=", `{"query":{"pages":[
		{"title":"Category:Films shot in Austin, Texas","pageprops":{"wikibase_item":"Q1"},
			"revisions":[{"slots":{"main":{"content":"Films shot in [[Austin, TX]]."}}}]},
		{"title":"Category:Films shot in Texas","pageprops":{"wikibase_item":"Q2"}},
		{"title":"Category:Films shot in Technicolor","revisions":[{"slots":{"main":{"content":"Shot in [[color]]."}}}]}]}}`},
	{"gcmtitle=Category:Films shot in Austin, Texas", `{"query":{"pages":[
		{"title":"Office Space","pageprops":{"wikibase_item":"Q11"}},{"title":"A Cartoon","pageprops":{"wikibase_item":"Q12"}},
		{"title":"No Item"}]}}`},
	{"gcmtitle=Category:Films shot in Texas", `{"query":{"pages":[
		{"title":"Office Space","pageprops":{"wikibase_item":"Q11"}},
		{"title":"Paris, Texas (film)","pageprops":{"wikibase_item":"Q13"}},
		{"title":"A Redirect","redirect":true,"pageprops":{"wikibase_item":"Q14"}}]}}`},
	{"pq:P915", `x=Q2 l=Q1439`},
	{"wdt:P625 ?c", "x=Q16559 l=Austin c=Point(-97.7_30.3)\nx=Q1439 l=Texas c=Point(-99_31)"},
	{"wdt:P17 ?a", "x=Q16559 a=Q1439\nx=Q16559 a=Q30\nx=Q1439 a=Q30"},
	{"wd:Q10864048", "x=Q1439 k=Q10864048"},
	{"wikibase:sitelinks", "x=Q11 i=tt0151804 n=40 l=Office_Space\nx=Q12 i=tt0000012 n=9 l=Cartoon\nx=Q13 i=tt0087884 n=50"},
	{"MIN(YEAR", "x=Q11 y=1999\nx=Q13 y=1984"},
	{"wd:Q3464665", "x=Q11 k=Q11424\nx=Q12 k=Q11424\nx=Q13 k=Q11424"},
	{"wdt:P2079", "x=Q12 a=Q202866"},
}

// rows turns lines of name=value pairs into a query service's answer.
func rows(text string) string {
	var out []string
	for line := range strings.Lines(text) {
		var row []string
		for _, f := range strings.Fields(line) {
			k, v, _ := strings.Cut(f, "=")
			row = append(row, fmt.Sprintf(`%q:{"value":%q}`, k, strings.ReplaceAll(v, "_", " ")))
		}
		out = append(out, "{"+strings.Join(row, ",")+"}")
	}
	return `{"results":{"bindings":[` + strings.Join(out, ",") + `]}}`
}

// TestRun walks a small Wikipedia. Austin beats Texas for the title in both,
// the category about color finds no place, and the cartoon and the redirect are
// left out. The article that never says where its film was shot leaves the
// category alone to say it. A second run asks nothing.
func TestRun(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		var form strings.Builder
		for k, v := range r.Form {
			form.WriteString(k + "=" + v[0] + "&")
		}
		for _, a := range answers {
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
	result, err := g.run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []shotin.Title{
		{IMDBID: "tt0087884", Name: "Paris, Texas", Year: 1984, Links: 50, Sources: []int32{1},
			Backing: []shotin.Backing{shotin.Silent}},
		{IMDBID: "tt0151804", Name: "Office Space", Year: 1999, Links: 40, Sources: []int32{0}},
	}
	if diff := cmp.Diff(want, result.Titles); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	places := []shotin.Place{
		{Item: "Q16559", Name: "Austin", Lat: 30.3, Lon: -97.7, Within: []string{"Q1439", "Q30"},
			Kinds: []string{"Q21518270", "Q515"}},
		{Item: "Q1439", Name: "Texas", Lat: 31, Lon: -99, Wide: true, Within: []string{"Q30"}},
	}
	if diff := cmp.Diff(places, result.Header.Places); diff != "" {
		t.Errorf("places mismatch (-want +got):\n%s", diff)
	}
	skipped := []Skipped{{Page: "A Cartoon", Item: "Q12", Why: "animated"}, {Page: "No Item", Why: "no Wikidata item"}}
	if diff := cmp.Diff(skipped, result.Skipped); diff != "" {
		t.Errorf("skipped mismatch (-want +got):\n%s", diff)
	}
	how := map[string]string{}
	for _, c := range result.Categories {
		how[c.Category] = c.How
	}
	wantHow := map[string]string{"Films shot in Austin, Texas": byLead, "Films shot in Texas": byLocation,
		"Films shot in Technicolor": "place has no name"}
	if diff := cmp.Diff(wantHow, how); diff != "" {
		t.Errorf("categories mismatch (-want +got):\n%s", diff)
	}
	before := asked.Load()
	if _, err := g.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if after := asked.Load(); after != before {
		t.Errorf("a second run asked %d times, want 0", after-before)
	}
}
