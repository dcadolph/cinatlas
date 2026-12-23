package wikidata

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPoint checks an item's coordinates are read, and what gives none.
func TestPoint(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Item    string
		Status  int
		Body    string
		WantLat float64
		WantLon float64
		WantOK  bool
		Want    error
	}{{ // Test 0: A place.
		Item: "Q16559", Status: http.StatusOK, WantLat: 30.3, WantLon: -97.7, WantOK: true,
		Body: `{"results":{"bindings":[{"coord":{"value":"Point(-97.7 30.3)"}}]}}`,
	}, { // Test 1: No coordinates.
		Item: "Q1", Status: http.StatusOK, Body: `{"results":{"bindings":[]}}`,
	}, { // Test 2: Not an item, which is never asked about.
		Item: "Q1 } DROP", Status: http.StatusInternalServerError,
	}, { // Test 3: The source is down.
		Item: "Q1", Status: http.StatusServiceUnavailable, Want: ErrRequest,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.Status)
				_, _ = w.Write([]byte(test.Body))
			}))
			defer server.Close()
			lat, lon, ok, err := New(WithEndpoint(server.URL)).Point(t.Context(), test.Item)
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if lat != test.WantLat || lon != test.WantLon || ok != test.WantOK {
				t.Errorf("got %v, %v, %v", lat, lon, ok)
			}
		})
	}
}
