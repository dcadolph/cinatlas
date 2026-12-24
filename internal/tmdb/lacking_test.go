package tmdb

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// testTripper is an http.RoundTripper made of a function.
type testTripper func(r *http.Request) (*http.Response, error)

// RoundTrip calls f.
func (f testTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// newTestLacking returns a client whose /find answers with what reply returns,
// and a count of its requests.
func newTestLacking(t *testing.T, reply func() (status int, body string)) (*HTTPClient, *int) {
	t.Helper()
	asked := new(int)
	c, err := New("k", WithHTTPClient(&http.Client{Transport: testTripper(func(r *http.Request) (*http.Response, error) {
		*asked++
		status, body := reply()
		return &http.Response{StatusCode: status, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader(body))}, nil
	})}))
	if err != nil {
		t.Fatal(err)
	}
	return c, asked
}

const (
	// testNone is TMDB's answer for a title it lacks.
	testNone = `{"movie_results":[],"tv_results":[]}`
	// testFilm is its answer for a film it has.
	testFilm = `{"movie_results":[{"id":1,"title":"Heat"}]}`
)

// TestListedTitle checks a listed title is missing from the start without a
// request, comes back when TMDB has it, and goes again when it does not.
func TestListedTitle(t *testing.T) {
	t.Parallel()
	body := testFilm
	c, asked := newTestLacking(t, func() (int, string) { return http.StatusOK, body })
	const listed = "tt0708416"
	if _, err := c.FindByIMDB(t.Context(), listed); !errors.Is(err, ErrNotFound) || *asked != 0 {
		t.Fatalf("err = %v after %d requests, want ErrNotFound after none", err, *asked)
	}
	if found, err := c.Learn(t.Context(), listed); !found || err != nil || c.Lacks(listed) {
		t.Fatalf("Learn = %v, %v, lacks %v, want the title back", found, err, c.Lacks(listed))
	}
	if m, err := c.FindByIMDB(t.Context(), listed); err != nil || m.TMDBID != 1 {
		t.Errorf("FindByIMDB = %+v, %v, want the film", m, err)
	}
	body = testNone
	if found, err := c.Learn(t.Context(), listed); found || err != nil || !c.Lacks(listed) {
		t.Errorf("Learn = %v, %v, lacks %v, want it missing again", found, err, c.Lacks(listed))
	}
}

// TestLearnedTitle checks a title TMDB lacks is missing for a week, that a
// failed request teaches nothing, and that a visitor's lookup does not either.
func TestLearnedTitle(t *testing.T) {
	t.Parallel()
	status, body := http.StatusOK, testNone
	c, _ := newTestLacking(t, func() (int, string) { return status, body })
	now := time.Now()
	c.lacking.now = func() time.Time { return now }
	if _, err := c.FindByIMDB(t.Context(), "tt1"); !errors.Is(err, ErrNotFound) || c.Lacks("tt1") {
		t.Errorf("err = %v, lacks %v, want ErrNotFound and nothing learned", err, c.Lacks("tt1"))
	}
	status = http.StatusInternalServerError
	if _, err := c.Learn(t.Context(), "tt1"); err == nil || c.Lacks("tt1") {
		t.Errorf("err = %v, lacks %v, want a failure and nothing learned", err, c.Lacks("tt1"))
	}
	status = http.StatusOK
	if _, err := c.Adult(t.Context(), "tt1"); !errors.Is(err, ErrNotFound) || !c.Lacks("tt1") {
		t.Errorf("err = %v, lacks %v, want the flag check to teach it", err, c.Lacks("tt1"))
	}
	now = now.Add(lackingKeep + time.Minute)
	if c.Lacks("tt1") {
		t.Error("the title is still missing after a week")
	}
}

// TestLackingRunDoubted checks a long run of missing titles is forgotten until
// TMDB knows one, while listed titles never count toward it.
func TestLackingRunDoubted(t *testing.T) {
	t.Parallel()
	l := newLacking()
	for _, id := range lackingList()[:lackingRun+5] {
		l.note(id, false)
	}
	for i := range lackingRun + 3 {
		id := fmt.Sprintf("tt%d", i)
		l.note(id, false)
		if want := i+1 < lackingRun; l.lacks(id) != want {
			t.Errorf("lacks title %d = %v, want %v", i, !want, want)
		}
	}
	if len(l.learned) != 0 {
		t.Errorf("%d titles still learned after a doubted run, want none", len(l.learned))
	}
	l.note("tt99", true)
	if l.note("tt98", false); !l.lacks("tt98") {
		t.Error("nothing is learned after TMDB knows a title again")
	}
}

// TestLackingPart checks seven days in a row cover the list once each.
func TestLackingPart(t *testing.T) {
	t.Parallel()
	seen := map[string]int{}
	day := time.Date(2026, 12, 24, 2, 40, 0, 0, time.UTC)
	for i := range lackingParts {
		for _, id := range LackingPart(day.AddDate(0, 0, i)) {
			seen[id]++
		}
	}
	if len(seen) != len(lackingList()) || len(seen) < 2_900 {
		t.Errorf("a week covers %d of %d titles", len(seen), len(lackingList()))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s comes up %d times in a week", id, n)
		}
	}
	if got := LackingPart(time.Time{}); len(got) != 0 {
		t.Errorf("%d titles come up before any refresh, want none", len(got))
	}
}
