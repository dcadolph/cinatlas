package wikidata

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
		err := a.stream(t.Context(), pull.query, func(row sparqlRow) { pull.add(p, row) })
		if err == nil {
			t.Fatalf("%s: cut-off answer read without error", pull.name)
		}
		pull.failed(p)
		if len(p.spotArticles) != 0 || len(p.ownArticles) != 0 {
			t.Errorf("%s: rows left after failure: %v %v", pull.name, p.spotArticles, p.ownArticles)
		}
		if want := pull.name == "own articles"; p.ownArticlesFailed != want {
			t.Errorf("%s: own articles failed = %v, want %v", pull.name, p.ownArticlesFailed, want)
		}
	}
}
