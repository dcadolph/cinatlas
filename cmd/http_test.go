package cmd

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// testRoundTripper answers every request with a fixed status and header.
type testRoundTripper struct {
	// status is the answer's status code.
	status int
	// retryAfter is the answer's Retry-After header, empty for none.
	retryAfter string
}

// RoundTrip returns the fixed answer.
func (t testRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	header := http.Header{}
	if t.retryAfter != "" {
		header.Set("Retry-After", t.retryAfter)
	}
	return &http.Response{
		StatusCode: t.status, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: req,
	}, nil
}

func TestRefusalLog(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Status     int
		RetryAfter string
		WantLines  []string
	}{{ // Test 0: A plain answer logs nothing.
		Status: http.StatusOK, WantLines: nil,
	}, { // Test 1: Too many requests logs the host, path, and named wait.
		Status: http.StatusTooManyRequests, RetryAfter: "7",
		WantLines: []string{
			"msg=\"upstream refused request\" host=en.wikipedia.org path=/w/api.php status=429 retryAfter=7",
		},
	}, { // Test 2: Unavailable is logged too, with no wait when none is named.
		Status: http.StatusServiceUnavailable,
		WantLines: []string{
			"msg=\"upstream refused request\" host=en.wikipedia.org path=/w/api.php status=503 retryAfter=\"\"",
		},
	}, { // Test 3: Other errors are left to the caller.
		Status: http.StatusNotFound, WantLines: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			drop := func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey || a.Key == slog.LevelKey {
					return slog.Attr{}
				}
				return a
			}
			log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{ReplaceAttr: drop}))
			rt := refusalLog{base: testRoundTripper{status: test.Status, retryAfter: test.RetryAfter}, log: log}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
				"https://en.wikipedia.org/w/api.php?action=parse", nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			resp, err := rt.RoundTrip(req)
			if err != nil {
				t.Fatalf("round trip: %v", err)
			}
			_ = resp.Body.Close()
			if diff := cmp.Diff(test.Status, resp.StatusCode); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
			var got []string
			for line := range strings.Lines(buf.String()) {
				got = append(got, strings.TrimSpace(line))
			}
			if diff := cmp.Diff(test.WantLines, got); diff != "" {
				t.Errorf("log lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
