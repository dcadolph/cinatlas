package wikidata

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestDecodeRows checks that rows come out one at a time, in order, past
// any other members, and that a malformed answer is an error.
func TestDecodeRows(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		WantRows []map[string]string
		WantErr  bool
	}{{ // Test 0: Rows come out in order, and the head is skipped.
		In: `{"head":{"vars":["a","b"]},"results":{"bindings":[` +
			`{"a":{"type":"uri","value":"x"},"b":{"value":"y"}},{"a":{"value":"z"}}]}}`,
		WantRows: []map[string]string{{"a": "x", "b": "y"}, {"a": "z"}},
	}, { // Test 1: No rows.
		In: `{"results":{"bindings":[]}}`,
	}, { // Test 2: Null rows are no rows.
		In: `{"results":{"bindings":null}}`,
	}, { // Test 3: Members after the rows are not read.
		In:       `{"results":{"distinct":false,"bindings":[{"a":{"value":"x"}}]},"tail":1}`,
		WantRows: []map[string]string{{"a": "x"}},
	}, { // Test 4: No results.
		In: `{"head":{}}`, WantErr: true,
	}, { // Test 5: Not an object.
		In: `[]`, WantErr: true,
	}, { // Test 6: Rows that are not a list.
		In: `{"results":{"bindings":{}}}`, WantErr: true,
	}, { // Test 7: Cut off partway.
		In: `{"results":{"bindings":[{"a":{"value":"x"}},{"a":`, WantErr: true,
		WantRows: []map[string]string{{"a": "x"}},
	}, { // Test 8: Empty.
		In: ``, WantErr: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []map[string]string
			err := decodeRows(strings.NewReader(test.In), func(row sparqlRow) {
				out := map[string]string{}
				for k, v := range row {
					out[k] = v.Value
				}
				got = append(got, out)
			})
			if (err != nil) != test.WantErr {
				t.Fatalf("err = %v, want error %v", err, test.WantErr)
			}
			if diff := cmp.Diff(test.WantRows, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("rows mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAtlasPullsShareIDs checks that an item id named by many rows is kept
// once.
func TestAtlasPullsShareIDs(t *testing.T) {
	t.Parallel()
	p := newAtlasPulls()
	feed(t, p, "ancestry",
		map[string]string{"spot": "Q34", "anc": "Q30"}, map[string]string{"spot": "Q65", "anc": "Q30"})
	a, b := p.ancestry["Q34"][0], p.ancestry["Q65"][0]
	if a != "Q30" || b != "Q30" {
		t.Fatalf("ancestry = %v, want Q30 for both", p.ancestry)
	}
	if unsafe.StringData(a) != unsafe.StringData(b) {
		t.Error("Q30 is kept twice")
	}
	if len(p.ids) != 3 {
		t.Errorf("kept %d ids, want 3", len(p.ids))
	}
}

// TestAtlasOptionalPullFails checks that an optional pull that fails
// partway leaves none of its rows behind, and that a failed own-language
// pull is noted.
func TestAtlasOptionalPullFails(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":{"bindings":[{"film":{"value":"` + entityPrefix +
			`Q1"},"article":{"value":"https://fr.wikipedia.org/wiki/Un"}},{"film":`))
	}))
	t.Cleanup(srv.Close)
	a := NewAtlas(New(WithEndpoint(srv.URL)), WithAtlasPullClient(srv.Client()))
	for _, pull := range atlasPullList() {
		if pull.failed == nil {
			continue
		}
		p := newAtlasPulls()
		err := pull.run(t.Context(), a, p, nil)
		if err == nil {
			t.Fatalf("%s: cut-off answer read without error", pull.name)
		}
		pull.failed(p)
		if len(p.spotKinds) != 0 || len(p.spotArticles) != 0 || len(p.ownArticles) != 0 {
			t.Errorf("%s: rows left after failure: %v %v", pull.name, p.spotArticles, p.ownArticles)
		}
		if want := pull.name == "own articles"; p.ownArticlesFailed != want {
			t.Errorf("%s: own articles failed = %v, want %v", pull.name, p.ownArticlesFailed, want)
		}
	}
}

// TestAtlasPullRetries checks that a pull is asked again after an answer that
// ends early, does not parse, or is an error status, that no row of a cut-off
// answer is kept or counted twice, and that it gives up after its last wait.
func TestAtlasPullRetries(t *testing.T) {
	t.Parallel()
	row := func(film string) string {
		return `{"film":{"value":"` + entityPrefix + film + `"},"spot":{"value":"` + entityPrefix +
			`Q1"},"imdb":{"value":"tt1"},"links":{"value":"3"}}`
	}
	whole := `{"results":{"bindings":[` + row("Q7") + `,` + row("Q8") + `]}}`
	cut := `{"results":{"bindings":[` + row("Q7") + `,{"film":`
	garbled := `{"results":{"bindings":[` + row("Q9") + `,{SPARQL-QUERY: timeout`
	tests := []struct {
		Answers   []string
		WantFilms []string
		WantErr   bool
	}{
		{Answers: []string{whole}, WantFilms: []string{"Q7", "Q8"}},                   // Test 0: Whole at once.
		{Answers: []string{cut, whole}, WantFilms: []string{"Q7", "Q8"}},              // Test 1: Cut off once.
		{Answers: []string{garbled, "", cut, whole}, WantFilms: []string{"Q7", "Q8"}}, // Test 2: Good on the last try.
		{Answers: []string{cut, garbled, cut, cut, whole}, WantErr: true},             // Test 3: One failure too many.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				answer := test.Answers[calls.Add(1)-1]
				if answer == "" {
					http.Error(w, "busy", http.StatusTooManyRequests)
					return
				}
				_, _ = w.Write([]byte(answer))
			}))
			t.Cleanup(srv.Close)
			a := NewAtlas(New(WithEndpoint(srv.URL)), WithAtlasPullClient(srv.Client()))
			p := newAtlasPulls()
			waits := []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
			err := atlasPullList()[0].run(t.Context(), a, p, waits)
			if (err != nil) != test.WantErr {
				t.Fatalf("err = %v, want error %v", err, test.WantErr)
			}
			var got []string
			for _, f := range p.films {
				got = append(got, f.film)
			}
			if diff := cmp.Diff(test.WantFilms, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("films mismatch (-want +got):\n%s", diff)
			}
			if test.WantErr && (calls.Load() != 4 || !strings.Contains(err.Error(), "4 tries")) {
				t.Errorf("gave up after %d calls with %v, want 4 tries", calls.Load(), err)
			}
		})
	}
}

// TestAtlasPullRetryStops checks that a wait between tries ends with ctx.
func TestAtlasPullRetryStops(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
		time.AfterFunc(20*time.Millisecond, cancel)
	}))
	t.Cleanup(srv.Close)
	a := NewAtlas(New(WithEndpoint(srv.URL)), WithAtlasPullClient(srv.Client()))
	done := make(chan error, 1)
	go func() { done <- atlasPullList()[0].run(ctx, a, newAtlasPulls(), []time.Duration{time.Hour}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a stopped pull reports no error")
		}
	case <-time.After(20 * time.Second):
		t.Error("the wait went on after ctx ended")
	}
}

// TestAtlasPullResets checks every pull that a repeat could double or leave
// half done takes its rows back.
func TestAtlasPullResets(t *testing.T) {
	t.Parallel()
	for _, pull := range atlasPullList() {
		// The cited origins only take marks away, which twice is as good as once.
		if want := pull.name != "cited origins"; (pull.reset != nil) != want {
			t.Errorf("%s: has reset = %v, want %v", pull.name, pull.reset != nil, want)
		}
	}
}
