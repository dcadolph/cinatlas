package web

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/locate"
)

// answering returns a transport wrapper that answers the paths in bodies, with
// a 500 for an empty body, and leaves the rest to the one it wraps.
func answering(bodies map[string]string) func(http.RoundTripper) http.RoundTripper {
	return func(base http.RoundTripper) http.RoundTripper {
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, ok := bodies[r.URL.Path]
			if !ok {
				return base.RoundTrip(r)
			}
			status := http.StatusOK
			if body == "" {
				status = http.StatusInternalServerError
			}
			return &http.Response{
				StatusCode: status, Header: http.Header{}, Request: r, Body: io.NopCloser(strings.NewReader(body)),
			}, nil
		})
	}
}

// failingAtlas is a place source that knows nowhere, or fails.
type failingAtlas struct {
	fakeAtlas
	// atErr fails every place's films.
	atErr error
	// locateErr fails every title's places.
	locateErr error
}

// At returns no films, or the error.
func (a failingAtlas) At(context.Context, string, locate.AtQuery) (*locate.AtResult, error) {
	if a.atErr != nil {
		return nil, a.atErr
	}
	return &locate.AtResult{}, nil
}

// Locate returns the title's places, or the error.
func (a failingAtlas) Locate(ctx context.Context, imdbID string) (*locate.Located, error) {
	if a.locateErr != nil {
		return nil, a.locateErr
	}
	return a.fakeAtlas.Locate(ctx, imdbID)
}

// TestFailedSourceIsNoAnswer checks a page never says there is nothing, and is
// never kept, when a source could not be asked.
func TestFailedSourceIsNoAnswer(t *testing.T) {
	t.Parallel()
	const none = `{"results":[]}`
	down := map[string]string{
		"/search/multi": "", "/search/person": "", "/search/movie": "", "/search/tv": "", "/search/keyword": "",
		"/person/5": "", "/movie/1": "", "/tv/77": "",
	}
	nothing := map[string]string{
		"/search/multi": none, "/search/person": none, "/search/movie": none, "/search/tv": none,
	}
	tests := []struct {
		Path       string
		Bodies     map[string]string
		Atlas      *failingAtlas
		WantStatus int
		WantText   string
	}{
		{ // Test 0: No title source, and no such place.
			Path: "/search?q=Heat", Bodies: down, Atlas: &failingAtlas{},
			WantStatus: http.StatusServiceUnavailable, WantText: laterSearchText,
		},
		{ // Test 1: No title source, but a place is found.
			Path: "/search?q=Chicago", Bodies: down, WantStatus: http.StatusOK, WantText: "Chicago",
		},
		{ // Test 2: No place source, and no such title.
			Path: "/search?q=Chicago", Bodies: nothing, Atlas: &failingAtlas{atErr: io.ErrUnexpectedEOF},
			WantStatus: http.StatusServiceUnavailable, WantText: laterSearchText,
		},
		{Path: "/globe?person=5", Bodies: down, WantStatus: http.StatusServiceUnavailable},       // Test 3: A person's globe.
		{Path: "/globe?q=Michael+Mann", Bodies: down, WantStatus: http.StatusServiceUnavailable}, // Test 4: Found by name.
		{Path: "/globe?id=1", Bodies: down, WantStatus: http.StatusServiceUnavailable},           // Test 5: A film's globe.
		{ // Test 6: A film's globe with its places unknown.
			Path: "/globe?id=1", Atlas: &failingAtlas{locateErr: io.ErrUnexpectedEOF}, WantStatus: http.StatusOK,
		},
		{Path: "/sin?person=5", Bodies: down, WantStatus: http.StatusServiceUnavailable},                                                   // Test 7: The back room.
		{Path: "/sin/shelf?person=5", Bodies: down, WantStatus: http.StatusBadGateway, WantText: "jammed"},                                 // Test 8: Its shelf.
		{Path: "/find?q=crime+with+Al+Pacino", Bodies: down, WantStatus: http.StatusServiceUnavailable},                                    // Test 9: A named actor.
		{Path: "/globe/pins?person=5", Bodies: map[string]string{"/movie/1": "", "/tv/77": ""}, WantStatus: 200, WantText: `"thin":false`}, // Test 10: Titles fail.
		{ // Test 11: Places fail.
			Path: "/globe/pins?person=5", Atlas: &failingAtlas{locateErr: io.ErrUnexpectedEOF},
			WantStatus: http.StatusOK, WantText: `"thin":false`,
		},
	}
	for testNum, test := range tests {
		s := newTestServerOver(t, answering(test.Bodies))
		if test.Atlas != nil {
			s.locator = *test.Atlas
		}
		rec := get(t, s.Routes(), test.Path, "Safari")
		if rec.Code != test.WantStatus || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("test %d: %d %q, want %d no-store", testNum, rec.Code, rec.Header().Get("Cache-Control"), test.WantStatus)
		}
		if !strings.Contains(rec.Body.String(), test.WantText) {
			t.Errorf("test %d: page lacks %q", testNum, test.WantText)
		}
	}
}

// laterSearchText is laterSearch as a page writes it.
const laterSearchText = "This search isn&#39;t loading right now"

// TestHugePageNumber checks a page number too large to count with is answered
// like any page past the end.
func TestHugePageNumber(t *testing.T) {
	t.Parallel()
	routes := newTestServer(t).Routes()
	tests := []struct {
		Path       string
		WantStatus int
	}{
		{Path: "/person?id=5&page=400000000000000000", WantStatus: http.StatusOK},           // Test 0: A person.
		{Path: "/place?q=Chicago&page=400000000000000000", WantStatus: http.StatusNotFound}, // Test 1: A place.
	}
	for testNum, test := range tests {
		if rec := get(t, routes, test.Path, "Safari"); rec.Code != test.WantStatus {
			t.Errorf("test %d: %d, want %d", testNum, rec.Code, test.WantStatus)
		}
	}
}

// TestSearchHasNoHero checks results of one kind only are not followed by the
// home page's opening.
func TestSearchHasNoHero(t *testing.T) {
	t.Parallel()
	for testNum, body := range []string{
		`{"results":[{"media_type":"tv","id":77,"name":"Night Shift","first_air_date":"2010-01-01"}]}`,          // Test 0: Series.
		`{"results":[{"media_type":"person","id":5,"name":"Michael Mann","known_for_department":"Directing"}]}`, // Test 1: A person.
	} {
		s := newTestServerOver(t, answering(map[string]string{"/search/multi": body}))
		s.locator = failingAtlas{}
		rec := get(t, s.Routes(), "/search?q="+[]string{"Night+Shift", "Michael+Mann"}[testNum], "Safari")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "home-hero\"") {
			t.Errorf("test %d: %d with the home page's opening: %t", testNum, rec.Code, strings.Contains(rec.Body.String(), "home-hero\""))
		}
	}
}
