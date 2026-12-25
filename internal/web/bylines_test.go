package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBylineLinks checks a title links its director and creators by person id,
// since a name search can find somebody else of the same name.
func TestBylineLinks(t *testing.T) {
	routes := newTestServer(t).Routes()
	tests := []struct {
		Path string
		Want string
	}{{ // Test 0: A film's director.
		Path: "/movie/1-heat", Want: `Directed by <a href="` + personPath(20) + `">Michael Mann</a>`,
	}, { // Test 1: A series' creator.
		Path: "/tv/77-night-shift", Want: `Created by <a href="` + personPath(30) + `">Ann Writer</a>`,
	}}
	for testNum, test := range tests {
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Path, nil))
		if !strings.Contains(rec.Body.String(), test.Want) {
			t.Errorf("test %d: %s does not hold %q", testNum, test.Path, test.Want)
		}
	}
}
