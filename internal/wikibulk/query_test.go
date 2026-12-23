package wikibulk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestQueryContinues checks each part is asked for with only the parameters
// the part before it gave.
func TestQueryContinues(t *testing.T) {
	t.Parallel()
	var asked []string
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.FormValue("one")+"/"+r.FormValue("two"))
		text := []string{`{"continue":{"one":"x"},"query":1}`, `{"continue":{"two":"y"},"query":2}`, `{"query":3}`}
		_, _ = w.Write([]byte(text[len(asked)-1]))
	}))
	defer host.Close()
	s := &Source{Client: host.Client(), Wikipedia: host.URL, Progress: func(string) {},
		Sleep: func(context.Context, time.Duration) error { return nil }}
	var parts []string
	err := s.Query(t.Context(), nil, func(part json.RawMessage) error {
		parts = append(parts, string(part))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"1", "2", "3"}, parts); diff != "" {
		t.Errorf("parts mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"/", "x/", "/y"}, asked); diff != "" {
		t.Errorf("continued with (-want +got):\n%s", diff)
	}
}
