package gather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testPairs renders rows of a pairs table, each "imdb article shot set".
func testPairs(rows ...string) string {
	var b strings.Builder
	b.WriteString("?film\t?imdb\t?art\t?links\t?shot\t?set\n")
	for _, row := range rows {
		f := strings.Fields(row)
		fmt.Fprintf(&b, "<http://www.wikidata.org/entity/Q9>\t%q\t<https://en.wikipedia.org/wiki/%s>\t3\t"+
			"<http://www.wikidata.org/entity/%s>\t<http://www.wikidata.org/entity/%s>\n", f[0], f[1], f[2], f[3])
	}
	return b.String()
}

// testPlaces are Toronto and its Casa Loma in Ontario, New York, and Canada.
func testPlaces() atlas {
	ontario := [][]string{{"Q1904", "admin"}, {"Q16", "country"}}
	return atlas{
		"Q172":  {Label: "Toronto", Coord: "Point(-79.4 43.7)", Anc: ontario},
		"Q1066": {Label: "Casa Loma", Coord: "Point(-79.41 43.68)", Anc: append([][]string{{"Q172", "admin"}}, ontario...)},
		"Q1904": {Label: "Ontario", Coord: "Point(-85 50)", Anc: [][]string{{"Q16", "country"}}},
		"Q60":   {Label: "New York City", Names: []string{"New York"}, Coord: "Point(-74 40.7)"},
		"Q90":   {Label: "Paris", Coord: "Point(2.35 48.85)"},
		"Q99":   {Label: "Paris", Coord: "Point(-80.4 43.2)", Anc: ontario},
		"Q16":   {Label: "Canada", Coord: "Point(-109 56)", Reg: []string{"Q6256"}},
	}
}

// writeWork fills a work folder with pairs, places, and articles.
func writeWork(t *testing.T, pairs string, places atlas, articles map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	raw, err := json.Marshal(places)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{pairsFile: []byte(pairs), placesFile: raw} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, corpusDir), 0o700); err != nil {
		t.Fatal(err)
	}
	g := &gatherer{Config: Config{Dir: dir}}
	if err := g.saveCorpus([]string{"test"}, articles); err != nil {
		t.Fatal(err)
	}
	return dir
}

// testTitles answers with a film whose overview is given, by IMDB id, and
// knows no other.
func testTitles(overviews map[string]string) TitleFinder {
	return TitleFinderFunc(func(_ context.Context, id string) (*model.Movie, error) {
		overview, ok := overviews[id]
		if !ok {
			return nil, tmdb.ErrNotFound
		}
		return &model.Movie{TMDBID: 7, Title: "Film " + id, Year: 2003, Votes: 10, Overview: overview}, nil
	})
}

// TestRunOffline takes pairs through every check with the articles at hand.
func TestRunOffline(t *testing.T) {
	t.Parallel()
	const played = "== Production ==\nToronto stood in for New York."
	const castle = "== Production ==\nToronto stood in for New York. Casa Loma in Toronto doubled for New York."
	tests := []struct {
		Pairs       []string
		Article     string
		Overview    map[string]string
		Hand        []Hand
		Wrong       []wikidata.WrongPair
		WantOutcome map[string]Outcome
		WantEntries int
	}{{ // Test 0: The article matches, and the pair waits for a person to read it.
		Pairs: []string{"tt1 Film Q172 Q60"}, Article: played, Overview: map[string]string{"tt1": "A cop."},
		WantOutcome: map[string]Outcome{"Toronto as New York City": Found},
	}, { // Test 1: The overview goes to the filming place.
		Pairs: []string{"tt1 Film Q172 Q60"}, Article: played, Overview: map[string]string{"tt1": "Lost in Toronto."},
		WantOutcome: map[string]Outcome{"Toronto as New York City": InOverview},
	}, { // Test 2: The overview goes to a place inside the filming place.
		Pairs: []string{"tt1 Film Q172 Q60"}, Article: played, Overview: map[string]string{"tt1": "A ball at Casa Loma."},
		WantOutcome: map[string]Outcome{"Toronto as New York City": InOverview},
	}, { // Test 3: The plot goes to the filming place.
		Pairs: []string{"tt1 Film Q172 Q60"}, Article: "== Plot ==\nShe flees to Toronto.\n" + played,
		Overview:    map[string]string{"tt1": "A cop."},
		WantOutcome: map[string]Outcome{"Toronto as New York City": InPlot},
	}, { // Test 4: A name shared with a place elsewhere vetoes nothing.
		Pairs: []string{"tt1 Film Q1904 Q60"}, Article: "== Production ==\nOntario stood in for New York.",
		Overview:    map[string]string{"tt1": "A spy leaves Paris."},
		WantOutcome: map[string]Outcome{"Ontario as New York City": Found},
	}, { // Test 5: The more specific of two found pairs stays.
		Pairs: []string{"tt1 Film Q172 Q60", "tt1 Film Q1066 Q60"}, Article: castle,
		Overview:    map[string]string{"tt1": "A cop."},
		WantOutcome: map[string]Outcome{"Toronto as New York City": Wider, "Casa Loma as New York City": Found},
	}, { // Test 6: A pair read by hand overrides the plot.
		Pairs: []string{"tt1 Film Q172 Q60"}, Article: "== Plot ==\nShe flees to Toronto.\n" + played,
		Overview: map[string]string{"tt1": "Lost in Toronto."}, WantEntries: 1,
		Hand:        []Hand{{IMDBID: "tt1", Shot: "Q172", Story: "Q60", Article: "https://en.wikipedia.org/wiki/Film"}},
		WantOutcome: map[string]Outcome{"Toronto as New York City": ByHand},
	}, { // Test 7: A place the title was not shot at, or a place inside it, proves nothing.
		Pairs: []string{"tt1 Film Q1066 Q60"}, Article: castle, Overview: map[string]string{"tt1": "A cop."},
		Wrong: []wikidata.WrongPair{{IMDBID: "tt1", Place: "Q172"}},
	}, { // Test 8: TMDB does not know the title.
		Pairs: []string{"tt1 Film Q172 Q60"}, Article: played,
		WantOutcome: map[string]Outcome{"Toronto as New York City": NoTitle},
	}, { // Test 9: The filming place is a setting too, so it played itself.
		Pairs: []string{"tt1 Film Q172 Q60", "tt1 Film Q172 Q172"}, Article: played,
		Overview: map[string]string{"tt1": "A cop."},
	}, { // Test 10: No article at all.
		Pairs: []string{"tt1 Film Q172 Q60"}, Overview: map[string]string{"tt1": "A cop."},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := writeWork(t, testPairs(test.Pairs...), testPlaces(), map[string]string{"Film": test.Article})
			result, err := Run(t.Context(), Config{
				Dir: dir, Offline: true, Titles: testTitles(test.Overview), Hand: test.Hand, Wrong: test.Wrong,
			})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]Outcome{}
			for _, r := range result.Readings {
				got[r.Shot+" as "+r.Story] = r.Outcome
			}
			if diff := cmp.Diff(test.WantOutcome, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("outcomes mismatch (-want +got):\n%s", diff)
			}
			if len(result.Data.Entries) != test.WantEntries {
				t.Errorf("got %d entries, want %d", len(result.Data.Entries), test.WantEntries)
			}
		})
	}
}

// TestRunFetches runs from an empty folder against stand-in hosts, one of
// which refuses the first request, then runs again without asking anything.
func TestRunFetches(t *testing.T) {
	t.Parallel()
	asked, waits := 0, []time.Duration(nil)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if got := r.Header.Get("User-Agent"); got != wikibulk.UserAgent {
			t.Errorf("User-Agent = %q", got)
		}
		if asked == 1 {
			w.Header().Set("Retry-After", "47")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_ = r.ParseForm()
		query := r.PostForm.Get("query")
		type cell map[string]map[string]string
		var rows []cell
		add := func(item, key, value string) {
			if strings.Contains(query, "wd:"+item+" ") {
				rows = append(rows, cell{"x": {"value": "http://www.wikidata.org/entity/" + item}, key: {"value": value}})
			}
		}
		switch {
		case r.PostForm.Get("titles") != "":
			_, _ = io.WriteString(w, `{"query": {"redirects": [{"from": "Film", "to": "Film (2003)"}], "pages": [
				{"title": "Film (2003)", "revisions": [{"slots": {"main": {"content": "Toronto stood in for New York City."}}}]}]}}`)
			return
		case strings.Contains(query, "P915"):
			_, _ = io.WriteString(w, testPairs("tt1 Film Q172 Q60"))
			return
		case strings.Contains(query, "P625"):
			add("Q172", "m", "Toronto")
			rows[len(rows)-1]["c"] = map[string]string{"value": "Point(-79.4 43.7)"}
			add("Q60", "l", "New York City")
			rows[len(rows)-1]["c"] = map[string]string{"value": "Point(-74 40.7)"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": map[string]any{"bindings": rows}})
	}))
	defer host.Close()
	dir := t.TempDir()
	for range 2 {
		g := newGatherer(Config{Dir: dir, Titles: testTitles(map[string]string{"tt1": "A cop."}),
			Hand: []Hand{{IMDBID: "tt1", Shot: "Q172", Story: "Q60", Article: "https://en.wikipedia.org/wiki/Film"}}})
		g.source.Wikidata, g.source.Wikipedia = host.URL, host.URL
		g.source.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
		result, err := g.run(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Data.Entries) != 1 || len(result.Data.Places) != 2 {
			t.Fatalf("data = %+v", result.Data)
		}
		if len(result.Readings) != 1 || result.Readings[0].Words != "Toronto stood in for New York City." {
			t.Errorf("readings = %+v, want the hand-read pair with its sentence", result.Readings)
		}
	}
	if len(waits) == 0 || waits[0] != 47*time.Second {
		t.Errorf("waits = %v, want the 47 seconds asked for first", waits)
	}
	// The refusal, the pairs, four questions about places, and one of articles.
	if want := 7; asked != want {
		t.Errorf("sent %d requests over two runs, want %d", asked, want)
	}
}

// TestEntryNames checks that a puzzling label gives way to a plain name and
// stays on as an alias.
func TestEntryNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Item        string
		In          place
		WantName    string
		WantAliases []string
	}{{ // Test 0: A label that reads as a person.
		Item: "Q599866", In: place{Label: "Lev Tolstoy", Names: []string{"Astapovo"}},
		WantName: "Astapovo", WantAliases: []string{"Lev Tolstoy"},
	}, { // Test 1: A label that needs no help.
		Item: "Q172", In: place{Label: "Toronto", Title: "Toronto", Names: []string{"Hogtown"}},
		WantName: "Toronto", WantAliases: []string{"Hogtown"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := test.In.entry(test.Item, nil)
			if got.Name != test.WantName {
				t.Errorf("name = %q, want %q", got.Name, test.WantName)
			}
			if diff := cmp.Diff(test.WantAliases, got.Aliases); diff != "" {
				t.Errorf("aliases mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestParsePairs checks that a table cut short is refused.
func TestParsePairs(t *testing.T) {
	t.Parallel()
	whole := testPairs("tt1 Film_(2003) Q172 Q60")
	tests := []struct {
		Raw         string
		WantArticle string
		Want        error
	}{{ // Test 0: A whole table.
		Raw: whole, WantArticle: "Film (2003)",
	}, { // Test 1: An error message in place of the rest.
		Raw: whole + "java.util.concurrent.TimeoutException\n", Want: ErrWork,
	}, { // Test 2: Nothing.
		Raw: "", Want: ErrWork,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := parsePairs([]byte(test.Raw))
			if !errors.Is(err, test.Want) {
				t.Fatalf("error = %v, want %v", err, test.Want)
			}
			if err == nil && (len(got) != 1 || got[0].article != test.WantArticle) {
				t.Errorf("titles = %+v", got)
			}
		})
	}
}
