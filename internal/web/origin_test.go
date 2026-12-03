package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestRequireOrigin checks that only requests carrying the secret reach the site, that the
// health path always answers, and that an empty secret leaves the site open.
func TestRequireOrigin(t *testing.T) {
	t.Parallel()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	tests := []struct {
		Secret     string
		Path       string
		Header     string
		WantStatus int
		WantBody   string
	}{{ // Test 0: Matching secret reaches the site.
		Secret: "s3cret", Path: "/", Header: "s3cret", WantStatus: http.StatusTeapot,
	}, { // Test 1: Missing header is refused.
		Secret: "s3cret", Path: "/", WantStatus: http.StatusForbidden, WantBody: "Forbidden.\n",
	}, { // Test 2: Wrong secret is refused.
		Secret: "s3cret", Path: "/globe", Header: "guess", WantStatus: http.StatusForbidden, WantBody: "Forbidden.\n",
	}, { // Test 3: A prefix of the secret is refused.
		Secret: "s3cret", Path: "/", Header: "s3cre", WantStatus: http.StatusForbidden, WantBody: "Forbidden.\n",
	}, { // Test 4: Health answers without the header.
		Secret: "s3cret", Path: healthPath, WantStatus: http.StatusOK, WantBody: "ok\n",
	}, { // Test 5: Empty secret leaves the site open.
		Path: "/", WantStatus: http.StatusTeapot,
	}, { // Test 6: Empty secret still serves health.
		Path: healthPath, WantStatus: http.StatusOK, WantBody: "ok\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, test.Path, nil)
			if test.Header != "" {
				req.Header.Set(OriginHeader, test.Header)
			}
			rec := httptest.NewRecorder()
			RequireOrigin(test.Secret, next).ServeHTTP(rec, req)
			if diff := cmp.Diff(test.WantStatus, rec.Code); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
			if test.WantBody != "" {
				if diff := cmp.Diff(test.WantBody, rec.Body.String()); diff != "" {
					t.Errorf("body mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// TestRequireOriginNilPanics checks that a missing handler is caught at construction.
func TestRequireOriginNilPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("RequireOrigin(nil) did not panic")
		}
	}()
	RequireOrigin("x", nil)
}
