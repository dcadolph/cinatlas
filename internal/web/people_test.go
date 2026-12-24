package web

import (
	"net/http"
	"strings"
	"testing"
)

// TestFirstPeople checks the People page links the first listed people, each
// at an address of their own, and nobody after them.
func TestFirstPeople(t *testing.T) {
	t.Parallel()
	rec := get(t, newTestServer(t).Routes(), "/person", googlebot)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, p := range rankedPeople()[:firstPeople] {
		if !strings.Contains(body, `href="`+p.path()+`"`) {
			t.Errorf("the People page does not link %s", p.path())
		}
	}
	if got := strings.Count(body, `href="/people/`); got != firstPeople {
		t.Errorf("the People page links %d people, want %d", got, firstPeople)
	}
}
