package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/game"
)

// newPlaySite returns a site whose clock stands at noon on day 3 of the game.
func newPlaySite(t *testing.T) *httptest.Server {
	t.Helper()
	s := newTestServer(t)
	s.now = func() time.Time { return game.Launch().AddDate(0, 0, 2).Add(9 * time.Hour) }
	site := httptest.NewServer(s.Routes())
	t.Cleanup(site.Close)
	return site
}

// guess posts a guess and returns the status and the body.
func guess(t *testing.T, site *httptest.Server, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(site.URL+"/play/guess", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return resp.StatusCode, string(raw)
}

// TestPlayHidesAnswers checks that neither the page nor a day's rounds give
// an answer away before the guess.
func TestPlayHidesAnswers(t *testing.T) {
	t.Parallel()
	site := newPlaySite(t)
	films, _ := game.Default().Day(1)
	for _, path := range []string{"/play", "/play/day/1"} {
		status, body := fetch(t, site, path)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d", path, status)
		}
		for _, film := range films {
			for _, secret := range []string{film.Text, film.Article, `"real"`, `"lat"`, `"text"`} {
				if strings.Contains(body, secret) {
					t.Errorf("%s holds %q before a guess", path, secret)
				}
			}
		}
	}
	var rounds []playRound
	_, body := fetch(t, site, "/play/day/1")
	if err := json.Unmarshal([]byte(body), &rounds); err != nil || len(rounds) != game.Rounds {
		t.Fatalf("rounds = %d, %v", len(rounds), err)
	}
	for i, round := range rounds {
		if round.Title != films[i].Title || len(round.Places) != game.Choices || round.Still == "" || round.Story == "" {
			t.Errorf("round %d = %+v", i+1, round)
		}
	}
}

// TestPlayDays checks which days are open: every day that has started
// somewhere on Earth, and none after it.
func TestPlayDays(t *testing.T) {
	t.Parallel()
	site := newPlaySite(t)
	tests := []struct {
		Path       string
		WantStatus int
	}{{ // Test 0: A past day.
		Path: "/play/day/1", WantStatus: http.StatusOK,
	}, { // Test 1: Today.
		Path: "/play/day/3", WantStatus: http.StatusOK,
	}, { // Test 2: A day that has not started anywhere yet.
		Path: "/play/day/4", WantStatus: http.StatusNotFound,
	}, { // Test 3: Before the first.
		Path: "/play/day/0", WantStatus: http.StatusNotFound,
	}, { // Test 4: Not a day.
		Path: "/play/day/x", WantStatus: http.StatusNotFound,
	}, { // Test 5: Text for a day not open.
		Path: "/play/share/4?points=1,2,3,4,5", WantStatus: http.StatusNotFound,
	}, { // Test 6: Too few points.
		Path: "/play/share/1?points=1,2", WantStatus: http.StatusBadRequest,
	}, { // Test 7: Points no round gives.
		Path: "/play/share/1?points=1,2,3,4,1001", WantStatus: http.StatusBadRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if status, body := fetch(t, site, test.Path); status != test.WantStatus {
				t.Errorf("status = %d, want %d: %s", status, test.WantStatus, body)
			}
		})
	}
}

// TestPlayGuess checks how a guess is scored and which are refused.
func TestPlayGuess(t *testing.T) {
	t.Parallel()
	site := newPlaySite(t)
	films, _ := game.Default().Day(1)
	real := films[0].Real[0]
	tests := []struct {
		Body       string
		WantStatus int
		WantPoints int
	}{{ // Test 0: A pin on the spot.
		Body:       fmt.Sprintf(`{"day":1,"round":1,"lat":%f,"lon":%f}`, real.Lat, real.Lon),
		WantStatus: http.StatusOK, WantPoints: game.RoundPoints,
	}, { // Test 1: The right place by name.
		Body:       fmt.Sprintf(`{"day":1,"round":1,"place":%q}`, real.Name),
		WantStatus: http.StatusOK, WantPoints: game.RoundPoints,
	}, { // Test 2: A place the round did not offer.
		Body: `{"day":1,"round":1,"place":"Atlantis"}`, WantStatus: http.StatusBadRequest,
	}, { // Test 3: No guess.
		Body: `{"day":1,"round":1}`, WantStatus: http.StatusBadRequest,
	}, { // Test 4: Off the map.
		Body: `{"day":1,"round":1,"lat":91,"lon":0}`, WantStatus: http.StatusBadRequest,
	}, { // Test 5: A round past the last.
		Body: `{"day":1,"round":6,"lat":0,"lon":0}`, WantStatus: http.StatusNotFound,
	}, { // Test 6: A day not open yet.
		Body: `{"day":4,"round":1,"lat":0,"lon":0}`, WantStatus: http.StatusNotFound,
	}, { // Test 7: Not JSON.
		Body: `day 1`, WantStatus: http.StatusBadRequest,
	}, { // Test 8: Far too long.
		Body: `{"place":"` + strings.Repeat("a", 2*maxGuessBytes) + `"}`, WantStatus: http.StatusBadRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			status, body := guess(t, site, test.Body)
			if status != test.WantStatus {
				t.Fatalf("status = %d, want %d: %s", status, test.WantStatus, body)
			}
			if status != http.StatusOK {
				return
			}
			var got playAnswer
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("answer: %v", err)
			}
			if got.Points != test.WantPoints || got.Real != real || got.Text != films[0].Text ||
				got.Article != films[0].Article || !strings.HasPrefix(got.Page, "/movie/") {
				t.Errorf("answer = %+v", got)
			}
		})
	}
}

// TestPlayShare checks the shared text comes through whole.
func TestPlayShare(t *testing.T) {
	t.Parallel()
	_, body := fetch(t, newPlaySite(t), "/play/share/2?points=1000,940,800,500,100")
	var got map[string]string
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("share: %v", err)
	}
	want := map[string]string{"text": "Cinatlas 2 · 3,340 / 5,000\n🟩🟩🟨🟧🟥\ncinatlas.com/play"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}
