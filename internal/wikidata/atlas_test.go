package wikidata

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
)

// atlasRows answers the atlas pulls from a small fixed world: Paris within
// France, Lyon within France, two films, one series of two episodes, and a
// title with only an item id for a name.
func atlasRows(query string) string {
	switch {
	case strings.Contains(query, "wdt:P840"), strings.Contains(query, "schema:about"),
		strings.Contains(query, "wd:Q202866"), strings.Contains(query, "wd:Q193977"), strings.Contains(query, "wdt:P495"):
		return `{"results":{"bindings":[]}}`
	case strings.Contains(query, "?spot wdt:P31 ?kind"):
		return `{"results":{"bindings":[{"spot":{"value":"` + entityPrefix + `Q2"},"kind":{"value":"` +
			entityPrefix + `Q515"}}]}}`
	case strings.Contains(query, "MIN(?released)"):
		return `{"results":{"bindings":[` +
			`{"film":{"value":"` + entityPrefix + `Q10"},"date":{"value":"2010-07-08T00:00:00Z"}},` +
			`{"film":{"value":"` + entityPrefix + `Q11"},"date":{"value":"2001-04-25T00:00:00Z"}}]}}`
	case strings.Contains(query, "wd:Q21191270"):
		return `{"results":{"bindings":[` +
			`{"film":{"value":"` + entityPrefix + `Q20"},"seriesLabel":{"value":"Emily in Paris"},` +
			`"seriesImdb":{"value":"tt8962124"},"seriesLinks":{"value":"70"},` +
			`"seriesStart":{"value":"2020-10-02T00:00:00Z"}},` +
			`{"film":{"value":"` + entityPrefix + `Q21"},"seriesLabel":{"value":"Emily in Paris"},` +
			`"seriesImdb":{"value":"tt8962124"},"seriesLinks":{"value":"70"},` +
			`"seriesStart":{"value":"2020-10-02T00:00:00Z"}}]}}`
	case strings.Contains(query, "wdt:P131*"):
		return `{"results":{"bindings":[` +
			`{"spot":{"value":"` + entityPrefix + `Q1"},"anc":{"value":"` + entityPrefix + `Q1"}},` +
			`{"spot":{"value":"` + entityPrefix + `Q1"},"anc":{"value":"` + entityPrefix + `Q90"}},` +
			`{"spot":{"value":"` + entityPrefix + `Q1"},"anc":{"value":"` + entityPrefix + `Q142"}},` +
			`{"spot":{"value":"` + entityPrefix + `Q2"},"anc":{"value":"` + entityPrefix + `Q142"}}]}}`
	case strings.Contains(query, "pq:P625"):
		return `{"results":{"bindings":[]}}`
	case strings.Contains(query, "?spot wdt:P625"):
		return `{"results":{"bindings":[{"spot":{"value":"` + entityPrefix +
			`Q1"},"coord":{"value":"Point(2.294 48.858)"}}]}}`
	case strings.Contains(query, "?filmLabel"):
		return labelRows("film", map[string]string{
			"Q11": "Amélie", "Q10": "Inception", "Q20": "Pilot", "Q21": "Episode Two", "Q30": "Q30",
		})
	case strings.Contains(query, "?spotLabel"):
		return labelRows("spot", map[string]string{"Q1": "Eiffel Tower", "Q2": "Lyon"})
	}
	row := func(film, imdb, links, spot string) string {
		return `{"film":{"value":"` + entityPrefix + film + `"},"imdb":{"value":"` + imdb +
			`"},"links":{"value":"` + links + `"},"spot":{"value":"` + entityPrefix + spot + `"}}`
	}
	return `{"results":{"bindings":[` + strings.Join([]string{
		row("Q11", "tt0211915", "60", "Q1"),
		row("Q10", "tt1375666", "90", "Q2"),
		row("Q10", "tt1375666", "90", "Q1"),
		row("Q20", "tt1111111", "5", "Q1"),
		row("Q21", "tt2222222", "4", "Q2"),
		row("Q30", "tt3333333", "50", "Q1"),
	}, ",") + `]}}`
}

// labelRows answers a label pull for item, one row per id in labels.
func labelRows(item string, labels map[string]string) string {
	var rows []string
	for id, label := range labels {
		rows = append(rows, `{"`+item+`":{"value":"`+entityPrefix+id+`"},"`+item+
			`Label":{"value":"`+label+`"}}`)
	}
	return `{"results":{"bindings":[` + strings.Join(rows, ",") + `]}}`
}

// atlasImages answers the main images of the fixed world's places: a skyline
// for Paris, a map for France, and a photo for the Eiffel Tower spot.
const atlasImages = `{"results":{"bindings":[` +
	`{"item":{"value":"` + entityPrefix + `Q90"},"itemLabel":{"value":"Paris"},` +
	`"img":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/Paris%20skyline.jpg"}},` +
	`{"item":{"value":"` + entityPrefix + `Q142"},"itemLabel":{"value":"France"},` +
	`"img":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/Old%20map%20of%20France.jpg"}},` +
	`{"item":{"value":"` + entityPrefix + `Q1"},"itemLabel":{"value":"Eiffel Tower"},` +
	`"img":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/Tour%20Eiffel.jpg"}}]}}`

// newAtlasWorld returns an atlas over fake Wikidata endpoints that answer
// atlasRows, with place names resolving as a search would, saved at path.
func newAtlasWorld(t *testing.T, path string) *Atlas {
	t.Helper()
	names := map[string]string{
		"Paris":  `[{"id":"Q90"},{"id":"Q999"}]`,
		"France": `[{"id":"Q142"}]`,
		"Lyon":   `[{"id":"Q2"}]`,
	}
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("prop") == "imageinfo" {
			file := strings.TrimPrefix(r.URL.Query().Get("titles"), "File:")
			_, _ = w.Write([]byte(`{"query":{"pages":[{"imageinfo":[{` +
				`"thumburl":"https://upload.example/` + file + `",` +
				`"descriptionurl":"https://commons.example/` + file + `",` +
				`"extmetadata":{"Artist":{"value":"<a href=\"/u\">Jane &amp; Co</a>"},` +
				`"LicenseShortName":{"value":"CC BY-SA 4.0"}}}]}]}}`))
			return
		}
		found, ok := names[r.URL.Query().Get("search")]
		if !ok {
			found = `[]`
		}
		_, _ = w.Write([]byte(`{"search":` + found + `}`))
	}))
	t.Cleanup(entity.Close)
	sparql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Query().Get("query"), "wdt:P18") {
			_, _ = w.Write([]byte(atlasImages))
			return
		}
		if err := r.ParseForm(); err != nil || r.Method != http.MethodPost {
			http.Error(w, "want a posted form", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(atlasRows(r.PostForm.Get("query"))))
	}))
	t.Cleanup(sparql.Close)
	client := New(WithEndpoint(sparql.URL), WithEntityEndpoint(entity.URL),
		WithCommonsEndpoint(entity.URL), WithHTTPClient(entity.Client()))
	atlas := NewAtlas(client, WithAtlasFile(path), WithAtlasPullClient(sparql.Client()))
	// A failed pull is not asked again here. TestAtlasPullRetries does that.
	atlas.pullWaits = nil
	return atlas
}

// TestAtlasFilmsAt checks place answers from a pulled copy: titles within a
// place by fame, a country taking in every spot inside it, episodes counted
// once as their series, and titles with no readable name left out.
func TestAtlasFilmsAt(t *testing.T) {
	t.Parallel()
	atlas := newAtlasWorld(t, "")
	if err := atlas.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	inception := Film{Title: "Inception", Year: 2010, IMDBID: "tt1375666"}
	emily := Film{Title: "Emily in Paris", Year: 2020, IMDBID: "tt8962124"}
	amelie := Film{Title: "Amélie", Year: 2001, IMDBID: "tt0211915", Place: "Eiffel Tower"}
	tests := []struct {
		Place      string
		WantResult []Film
	}{
		{ // Test 0: A city lists what was filmed at spots inside it, by fame.
			Place: "Paris",
			WantResult: []Film{
				withPlace(inception, "Eiffel Tower"), withPlace(emily, "Eiffel Tower"), amelie,
			},
		},
		{ // Test 1: A country takes in every spot within it, each title once.
			Place: "France",
			WantResult: []Film{
				withPlace(inception, "Lyon"), withPlace(emily, "Eiffel Tower"), amelie,
			},
		},
		{ // Test 2: A spot answers for itself.
			Place:      "Lyon",
			WantResult: []Film{withPlace(inception, "Lyon"), withPlace(emily, "Lyon")},
		},
		{ // Test 3: A name that matches no place.
			Place: "Nowhere",
		},
		{ // Test 4: A blank name.
			Place: "  ",
		},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := atlas.FilmsAt(context.Background(), test.Place)
			if err != nil {
				t.Fatalf("FilmsAt(%q): %v", test.Place, err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAtlasFilmsAtLongList checks that a place lists every title filmed
// there, however many, most famous first.
func TestAtlasFilmsAtLongList(t *testing.T) {
	t.Parallel()
	const count = 600
	data := &atlasData{Spots: []atlasSpot{{Label: "Montmartre", Within: []string{"Q90"}}}}
	for n := range count {
		data.Films = append(data.Films, atlasFilm{
			Title: fmt.Sprintf("Film %d", n), IMDBID: fmt.Sprintf("tt%07d", n), Spots: []int32{0},
		})
	}
	data.index()
	got := data.filmsAt([]string{"Q90"})
	if len(got) != count {
		t.Fatalf("filmsAt listed %d titles, want %d", len(got), count)
	}
	if got[0].Title != "Film 0" || got[count-1].Title != fmt.Sprintf("Film %d", count-1) {
		t.Errorf("filmsAt order: first %q, last %q", got[0].Title, got[count-1].Title)
	}
}

// withPlace returns film with its matched place set.
func withPlace(film Film, place string) Film {
	film.Place = place
	return film
}

// TestAtlasSavedCopy checks that a pulled copy is saved and that a fresh
// atlas loads it and answers the same, with no pull of its own.
func TestAtlasSavedCopy(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "atlas.json.gz")
	first := newAtlasWorld(t, path)
	if err := first.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	want, err := first.FilmsAt(context.Background(), "France")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}

	second := newAtlasWorld(t, path)
	second.pull = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("loading a saved copy pulled from Wikidata")
		return nil, fmt.Errorf("no pulls")
	})}
	if err := second.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !second.Built().Equal(first.Built()) {
		t.Errorf("Built() = %v, want %v", second.Built(), first.Built())
	}
	got, err := second.FilmsAt(context.Background(), "France")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip calls the underlying function.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// TestAtlasWithoutCopy checks that an atlas with no copy asks live, that a
// missing saved file is not an error, and that a failed pull leaves it
// asking live.
func TestAtlasWithoutCopy(t *testing.T) {
	t.Parallel()
	atlas := newAtlasWorld(t, filepath.Join(t.TempDir(), "missing.json.gz"))
	if err := atlas.Load(); err != nil {
		t.Fatalf("Load of a missing file: %v", err)
	}
	atlas.pull = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline")
	})}
	if err := atlas.Refresh(context.Background()); err == nil {
		t.Fatal("Refresh succeeded while offline")
	}
	live := []Film{{Title: "Heat", IMDBID: "tt0113277"}}
	atlas.live = PlaceSearcherFunc(func(context.Context, string) ([]Film, error) { return live, nil })
	got, err := atlas.FilmsAt(context.Background(), "Paris")
	if err != nil {
		t.Fatalf("FilmsAt: %v", err)
	}
	if diff := cmp.Diff(live, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	if !atlas.Built().IsZero() {
		t.Errorf("Built() = %v, want zero with no copy", atlas.Built())
	}
}

// TestAtlasRunRetries checks that Run retries a failed pull soon instead of
// waiting a full interval: with no copy on a doubling wait, and with a stale
// copy on the shorter loaded wait, which keeps the copy in use meanwhile.
func TestAtlasRunRetries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		// loaded starts the atlas with a stale copy.
		loaded bool
		// failures is how many pull requests fail before the rest succeed.
		failures int32
	}{
		{loaded: false, failures: 3},
		{loaded: true, failures: 2},
	}
	for testNum, tc := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := newAtlasWorld(t, filepath.Join(t.TempDir(), "atlas.json.gz"))
			stale := time.Now().Add(-48 * time.Hour)
			if tc.loaded {
				if err := atlas.Refresh(context.Background()); err != nil {
					t.Fatalf("Refresh: %v", err)
				}
				atlas.mu.Lock()
				atlas.data.Built = stale
				atlas.mu.Unlock()
			}
			// Waits other than the one under test are an hour, so taking
			// the wrong one shows up as no refresh.
			atlas.retryFirst, atlas.retryMax, atlas.retryLoaded = time.Millisecond,
				2*time.Millisecond, time.Hour
			if tc.loaded {
				atlas.retryFirst, atlas.retryMax, atlas.retryLoaded = time.Hour, time.Hour,
					time.Millisecond
			}
			next := atlas.pull.Transport
			var calls atomic.Int32
			atlas.pull = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) <= tc.failures {
					return nil, fmt.Errorf("offline")
				}
				return next.RoundTrip(r)
			})}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				atlas.Run(ctx, time.Hour)
			}()
			defer func() {
				cancel()
				<-done
			}()
			deadline := time.Now().Add(5 * time.Second)
			for !atlas.Built().After(stale) {
				if time.Now().After(deadline) {
					t.Fatalf("no fresh copy after %d pull requests", calls.Load())
				}
				if tc.loaded && atlas.Built().IsZero() {
					t.Fatal("stale copy dropped after a failed pull")
				}
				time.Sleep(time.Millisecond)
			}
			got, err := atlas.FilmsAt(context.Background(), "Paris")
			if err != nil || len(got) == 0 {
				t.Errorf("FilmsAt(Paris) = %d films, %v, want some", len(got), err)
			}
		})
	}
}

// TestAtlasPicture checks the photo chosen for a place: its own when that is
// a photo, else the spot inside it with the most titles, and none for a name
// that matches no place.
func TestAtlasPicture(t *testing.T) {
	t.Parallel()
	atlas := newAtlasWorld(t, "")
	if err := atlas.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	credit := func(file, subject string) *Picture {
		return &Picture{
			URL: "https://upload.example/" + file, Page: "https://commons.example/" + file,
			Artist: "Jane & Co", License: "CC BY-SA 4.0", Subject: subject,
		}
	}
	tests := []struct {
		WantResult *Picture
		Place      string
	}{
		{Place: "Paris", WantResult: credit("Paris skyline.jpg", "")},            // Test 0: Its own photo.
		{Place: "France", WantResult: credit("Tour Eiffel.jpg", "Eiffel Tower")}, // Test 1: A map, so its top spot.
		{Place: "Nowhere"}, // Test 2: No place.
		{Place: " "},       // Test 3: A blank name.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := atlas.Picture(context.Background(), test.Place)
			if err != nil {
				t.Fatalf("Picture(%q): %v", test.Place, err)
			}
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestIsPhoto checks which Commons files count as photos of a place.
func TestIsPhoto(t *testing.T) {
	t.Parallel()
	tests := []struct {
		File       string
		WantResult bool
	}{
		{File: "La Tour Eiffel vue de la Tour Saint-Jacques.jpg", WantResult: true}, // Test 0: A photo.
		{File: "Reykjavík 5545 (cropped).JPG", WantResult: true},                    // Test 1: Upper-case extension.
		{File: "Satellite image of Japan in May 2003.jpg"},                          // Test 2: A satellite view.
		{File: "United States - Location Map (2013).svg"},                           // Test 3: A drawing.
		{File: "New Zealand Topography.jpg"},                                        // Test 4: A relief map.
		{File: "Flag of France.png"},                                                // Test 5: A flag.
		{File: "Paris montage.jpg"},                                                 // Test 6: A collage.
		{File: "Old map of Rome.jpg"},                                               // Test 7: A map named only as a map.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, isPhoto(test.File)); diff != "" {
				t.Errorf("isPhoto(%q) mismatch (-want +got):\n%s", test.File, diff)
			}
		})
	}
}

// TestPlainCredit checks that Commons credits lose their markup and stay
// short.
func TestPlainCredit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{
		{In: `<a href="/wiki/User:Morio">Morio</a>`, WantResult: "Morio"},         // Test 0: A link.
		{In: "Yann  Caradec\n from Paris", WantResult: "Yann Caradec from Paris"}, // Test 1: Loose spacing.
		{In: "Jane &amp; Co", WantResult: "Jane & Co"},                            // Test 2: An entity.
		{In: strings.Repeat("a", 100), WantResult: strings.Repeat("a", 79) + "…"}, // Test 3: Too long.
		{In: "", WantResult: ""}, // Test 4: None.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, plainCredit(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAtlasRunOldRules checks that a fresh copy built under older rules is
// pulled again at once, and that a copy built under the current rules waits.
func TestAtlasRunOldRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Rules     int
		WantPulls bool
	}{{ // Test 0: Older rules pull at once.
		Rules: atlasRules - 1, WantPulls: true,
	}, { // Test 1: Current rules wait out the interval.
		Rules: atlasRules, WantPulls: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			atlas := newAtlasWorld(t, "")
			if err := atlas.Refresh(context.Background()); err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			atlas.mu.Lock()
			atlas.data.Rules = test.Rules
			built := atlas.data.Built
			atlas.mu.Unlock()
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				atlas.Run(ctx, time.Hour)
			}()
			// A pull that should come gets long enough for a busy machine.
			wait := 500 * time.Millisecond
			if test.WantPulls {
				wait = 30 * time.Second
			}
			deadline := time.Now().Add(wait)
			for time.Now().Before(deadline) && !atlas.Built().After(built) {
				time.Sleep(time.Millisecond)
			}
			cancel()
			<-done
			if pulled := atlas.Built().After(built); pulled != test.WantPulls {
				t.Errorf("pulled = %v, want %v", pulled, test.WantPulls)
			}
		})
	}
}

// TestAtlasRunNotSaved checks a copy that cannot be saved is used, and is not
// pulled again until the next one is due.
func TestAtlasRunNotSaved(t *testing.T) {
	t.Parallel()
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	atlas := newAtlasWorld(t, filepath.Join(blocked, "atlas.json.gz"))
	atlas.retryLoaded = time.Millisecond
	if err := atlas.Refresh(context.Background()); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("Refresh = %v, want ErrNotSaved", err)
	}
	atlas.mu.Lock()
	atlas.data = nil
	atlas.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		atlas.Run(ctx, time.Hour)
	}()
	for deadline := time.Now().Add(30 * time.Second); atlas.Built().IsZero() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	built := atlas.Built()
	time.Sleep(300 * time.Millisecond)
	again := atlas.Built()
	cancel()
	<-done
	if built.IsZero() || !again.Equal(built) {
		t.Errorf("built %v then %v, want one copy in use and no second pull", built, again)
	}
}

// TestPlaceSeats checks that a spot with no point of its own takes its seat's,
// and that a failed pull of seats leaves the points last had.
func TestPlaceSeats(t *testing.T) {
	t.Parallel()
	own, seat, last := atlasPoint{48.8, 2.2}, atlasPoint{51.4, -0.4}, atlasPoint{52.3, 13.1}
	tests := []struct {
		Points map[string]atlasPoint
		Seats  map[string]atlasPoint
		Want   map[string]atlasPoint
	}{{ // Test 0: A seat fills a gap, and the last points are not asked.
		Points: map[string]atlasPoint{"Q1": own}, Seats: map[string]atlasPoint{"Q2": seat},
		Want: map[string]atlasPoint{"Q1": own, "Q2": seat},
	}, { // Test 1: A spot's own point stands.
		Points: map[string]atlasPoint{"Q1": own}, Seats: map[string]atlasPoint{"Q1": seat},
		Want: map[string]atlasPoint{"Q1": own},
	}, { // Test 2: With no seats pulled, the point last had fills the gap.
		Points: map[string]atlasPoint{"Q1": own}, Want: map[string]atlasPoint{"Q1": own, "Q2": last},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			p := &atlasPulls{spotPoints: test.Points, seatPoints: test.Seats}
			p.placeSeats(func() map[string]atlasPoint { return map[string]atlasPoint{"Q1": last, "Q2": last} })
			if !maps.Equal(p.spotPoints, test.Want) {
				t.Errorf("points = %v, want %v", p.spotPoints, test.Want)
			}
		})
	}
}
