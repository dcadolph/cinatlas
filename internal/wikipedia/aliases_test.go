package wikipedia

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// aliasRedirect is one redirect the fake API lists for a page.
type aliasRedirect struct {
	// Title is the redirect's title.
	Title string `json:"title"`
	// Fragment is the section it leads to.
	Fragment string `json:"fragment,omitempty"`
}

// aliasPage is one page in a fake redirects answer.
type aliasPage struct {
	// Title is the page title.
	Title string `json:"title"`
	// Redirects holds the redirects to it.
	Redirects []aliasRedirect `json:"redirects,omitempty"`
}

// aliasServer serves the redirects of pages, cutting each answer after one
// page so the client must follow the continuation. A page asked for under a
// lowercase first letter comes back normalized. With failAll it fails every
// request. Any other query is passed to rest.
func aliasServer(t *testing.T, pages map[string][]aliasRedirect, failAll bool, rest http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("prop") != "redirects" {
			rest(w, r)
			return
		}
		if failAll {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		titles := strings.Split(q.Get("titles"), "|")
		skip := 0
		_, _ = fmt.Sscan(q.Get("rdcontinue"), &skip)
		type norm struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		var out struct {
			Continue map[string]string `json:"continue,omitempty"`
			Query    struct {
				Normalized []norm      `json:"normalized,omitempty"`
				Pages      []aliasPage `json:"pages"`
			} `json:"query"`
		}
		for i, title := range titles {
			written := strings.ToUpper(title[:1]) + title[1:]
			if written != title {
				out.Query.Normalized = append(out.Query.Normalized, norm{From: title, To: written})
			}
			page := aliasPage{Title: written}
			if i == skip {
				page.Redirects = pages[written]
			}
			out.Query.Pages = append(out.Query.Pages, page)
		}
		if skip+1 < len(titles) {
			out.Continue = map[string]string{"rdcontinue": fmt.Sprint(skip + 1), "continue": "||"}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestAliases checks that every part of a cut answer is read, that titles
// come back under the title asked for, and that redirects to a section or
// with a short name are left out.
func TestAliases(t *testing.T) {
	t.Parallel()
	srv := aliasServer(t, map[string][]aliasRedirect{
		"New York City": {
			{Title: "Big Apple"}, {Title: "NYC"}, {Title: "Gotham (city)"}, {Title: "Abc (city)"},
			{Title: "History of New York City", Fragment: "Early history"},
		},
		"Paris": {{Title: "City of Light"}, {Title: "Lutèce"}},
	}, false, nil)
	client := New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client()))
	got, err := client.aliases(t.Context(), []string{"New York City", "paris", "Rome"})
	if err != nil {
		t.Fatalf("aliases: %v", err)
	}
	want := map[string][]string{
		"New York City": {"Big Apple", "Gotham (city)"},
		"paris":         {"City of Light", "Lutèce"},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestPlaceBackedAliases checks that a place's aliases back it by category,
// by link, and by name, and that an alias with a disambiguator does not
// match by its bare name.
func TestPlaceBackedAliases(t *testing.T) {
	t.Parallel()
	claim := Claim{Place: "New York City", Label: "New York City"}
	tests := []struct {
		Wikitext   string
		Aliases    []string
		WantBacked bool
	}{{ // Test 0: A shot-in category under an alias.
		Wikitext: "A story.\n[[Category:Films shot in Big Apple]]", Aliases: []string{"Big Apple"},
		WantBacked: true,
	}, { // Test 1: A link to a redirect in a filming sentence.
		Wikitext: "Filming took place in [[Gotham (city)|the city]].", Aliases: []string{"Gotham (city)"},
		WantBacked: true,
	}, { // Test 2: An unlinked alias in a filming sentence.
		Wikitext: "Filming took place in the Big Apple.", Aliases: []string{"Big Apple"},
		WantBacked: true,
	}, { // Test 3: The same sentences without the aliases back nothing.
		Wikitext: "Filming took place in the Big Apple and [[Gotham (city)|the city]].",
	}, { // Test 4: An alias with a disambiguator does not match its bare name.
		Wikitext: "Filming took place in Gotham.", Aliases: []string{"Gotham (city)"},
	}, { // Test 5: An alias in a sentence that only sets the story there.
		Wikitext: "The film is set in the Big Apple.", Aliases: []string{"Big Apple"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			text, links := plainText(storyless(test.Wikitext))
			got := placeBacked(text, links, shotInCategories(test.Wikitext), claim, test.Aliases)
			if got != test.WantBacked {
				t.Errorf("got %v, want %v", got, test.WantBacked)
			}
		})
	}
}

// TestBackedAliases checks that a read matches a place by its aliases, states
// a contrast through them and remembers it, and that with the alias lookup
// failed it states no contrast and keeps nothing to answer from memory.
func TestBackedAliases(t *testing.T) {
	t.Parallel()
	pages := map[string]backingPage{
		"Shot There": {rev: 1, text: "Filming took place in the Big Apple."},
		"Doubled":    {rev: 1, text: "Toronto stood in for the Big Apple."},
		"Plain":      {rev: 1, text: "Toronto stood in for New York City."},
		"Both":       {rev: 1, text: "Toronto stood in for the Big Apple. It was also filmed in the Big Apple."},
	}
	claims := []Claim{
		{Article: "Shot There", Place: "New York City", Label: "New York City"},
		{Article: "Doubled", Place: "New York City", Label: "New York City"},
		{Article: "Plain", Place: "New York City", Label: "New York City"},
		{Article: "Both", Place: "New York City", Label: "New York City"},
	}
	tests := []struct {
		FailAliases  bool
		WantVerdicts []Verdict
		WantCached   int
	}{{ // Test 0: The aliases back one claim and carry a contrast against the other.
		WantVerdicts: []Verdict{
			{Known: true, Backed: true, Mentioned: []string{"Big Apple"}},
			{Known: true, Contrast: Contrast{Stated: true}},
			{Known: true, Contrast: Contrast{Stated: true}},
			{Known: true, Backed: true, Mentioned: []string{"Big Apple"}},
		},
		WantCached: 4,
	}, { // Test 1: A failed alias lookup backs neither, states nothing, and keeps nothing.
		FailAliases: true,
		WantVerdicts: []Verdict{
			{Known: true, Mentioned: []string{"Big Apple"}}, {Known: true}, {Known: true},
			{Known: true, Mentioned: []string{"Big Apple"}},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			api, _ := newBackingAPI(t, pages)
			srv := aliasServer(t, map[string][]aliasRedirect{"New York City": {{Title: "Big Apple"}}},
				test.FailAliases, func(w http.ResponseWriter, r *http.Request) {
					resp, err := api.httpClient.Get(api.endpoint + "?" + r.URL.RawQuery)
					if err != nil {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					defer func() { _ = resp.Body.Close() }()
					w.WriteHeader(resp.StatusCode)
					var body json.RawMessage
					_ = json.NewDecoder(resp.Body).Decode(&body)
					_, _ = w.Write(body)
				})
			b := NewBacking(New(WithEndpoint(srv.URL), WithHTTPClient(srv.Client())), "")
			b.busyWait = 0
			got, err := b.Backed(t.Context(), claims)
			if err != nil {
				t.Fatalf("Backed: %v", err)
			}
			if diff := cmp.Diff(test.WantVerdicts, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("verdicts mismatch (-want +got):\n%s", diff)
			}
			if n := len(b.cache); n != test.WantCached {
				t.Errorf("kept %d articles, want %d", n, test.WantCached)
			}
			if test.WantCached > 0 {
				loaded := b.cache["Doubled"].verdict(claims[1].key(), false)
				if !loaded.Contrast.Stated {
					t.Errorf("kept verdict %+v lost its contrast", loaded)
				}
			}
		})
	}
}
