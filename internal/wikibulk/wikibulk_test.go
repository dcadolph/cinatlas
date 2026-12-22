package wikibulk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestPostStops checks that a refusal that will not change ends the run at
// once, and that one that never lifts ends it in time.
func TestPostStops(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Status    int
		WantTries int
	}{{ // Test 0: A bad request.
		Status: http.StatusBadRequest, WantTries: 1,
	}, { // Test 1: A host that stays down.
		Status: http.StatusServiceUnavailable, WantTries: MaxTries,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			tries := 0
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				tries++
				w.WriteHeader(test.Status)
			}))
			defer host.Close()
			s := &Source{Client: host.Client(), Wikidata: host.URL, Progress: func(string) {},
				Sleep: func(context.Context, time.Duration) error { return nil }}
			if _, err := s.Rows(t.Context(), "SELECT"); !errors.Is(err, ErrRequest) {
				t.Errorf("error = %v, want %v", err, ErrRequest)
			}
			if tries != test.WantTries {
				t.Errorf("sent %d times, want %d", tries, test.WantTries)
			}
		})
	}
}
