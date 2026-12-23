package httpcache

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestStoredOnly checks that a stored-only request is answered from its entry
// at any age, and that everything else fails and is counted with no request
// reaching the backend.
func TestStoredOnly(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Method      string
		Path        string
		NoDir       bool
		Age         time.Duration
		Want        error
		WantMissing int
	}{{ // Test 0: A fresh entry answers.
		Method: http.MethodGet, Path: "/kept", Age: 0,
	}, { // Test 1: An entry long past its window still answers.
		Method: http.MethodGet, Path: "/kept", Age: 100 * time.Hour,
	}, { // Test 2: A question never asked is missing.
		Method: http.MethodGet, Path: "/other", Want: ErrNotStored, WantMissing: 1,
	}, { // Test 3: Anything but a GET is missing.
		Method: http.MethodPost, Path: "/kept", Want: ErrNotStored, WantMissing: 1,
	}, { // Test 4: With no cache directory everything is missing.
		Method: http.MethodGet, Path: "/kept", NoDir: true, Want: ErrNotStored, WantMissing: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv, hits := newBackend(t, http.StatusOK, "x")
			dir := t.TempDir()
			if test.NoDir {
				dir = ""
			}
			tr := New(dir, time.Hour)
			get(t, tr, srv.URL+"/kept")
			before := hits.Load()
			tr.now = func() time.Time { return time.Now().Add(test.Age) }

			ctx, stored := StoredOnly(context.Background())
			req, err := http.NewRequestWithContext(ctx, test.Method, srv.URL+test.Path, strings.NewReader(""))
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			resp, err := (&http.Client{Transport: tr}).Do(req)
			if !errors.Is(err, test.Want) {
				t.Fatalf("error = %v, want %v", err, test.Want)
			}
			if err == nil {
				_ = resp.Body.Close()
			}
			if got := stored.Missing(); got != test.WantMissing {
				t.Errorf("missing = %d, want %d", got, test.WantMissing)
			}
			if got := hits.Load(); got != before {
				t.Errorf("backend hits rose from %d to %d", before, got)
			}
		})
	}
}

// TestIsStoredOnly checks the mark survives derived contexts and is absent
// otherwise.
func TestIsStoredOnly(t *testing.T) {
	t.Parallel()
	ctx, _ := StoredOnly(context.Background())
	if !IsStoredOnly(context.WithoutCancel(ctx)) {
		t.Error("a derived context lost the mark")
	}
	if IsStoredOnly(context.Background()) {
		t.Error("a plain context carries the mark")
	}
}
