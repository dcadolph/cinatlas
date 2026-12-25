package cmd

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// startServing runs serveUntil on a local port and returns its address, what
// stops it, and what it returned.
func startServing(t *testing.T, handler http.Handler) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	done := make(chan error, 1)
	go func() { done <- serveUntil(ctx, listener, handler) }()
	return listener.Addr().String(), stop, done
}

// TestServeUntilFinishesRequests checks that a stop lets a request in hand
// finish and takes no new one.
func TestServeUntilFinishesRequests(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	addr, stop, done := startServing(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "whole page") //nolint:errcheck // Irrelevant for this test.
	}))
	body := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + addr)
		if err != nil {
			body <- err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body) //nolint:errcheck // A cut body fails the check below.
		body <- string(b)
	}()
	<-started
	stop()
	closed := false
	for range 200 {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			closed = true
			break
		}
		_ = conn.Close()
		time.Sleep(5 * time.Millisecond)
	}
	if !closed {
		t.Error("new connections still taken after the stop")
	}
	close(release)
	if got := <-body; got != "whole page" {
		t.Errorf("request in hand got %q, want the whole page", got)
	}
	if err := <-done; err != nil {
		t.Errorf("serveUntil = %v, want nil after a clean stop", err)
	}
}

// TestServeUntilLimitsHeaders checks that oversized headers are refused.
func TestServeUntilLimitsHeaders(t *testing.T) {
	t.Parallel()
	addr, _, _ := startServing(t, http.NotFoundHandler())
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	go func() {
		big := strings.Repeat("a", 2*headerMaxBytes)
		io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\nX-Big: "+big+"\r\n\r\n") //nolint:errcheck // The server may hang up first.
	}()
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read answer: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusRequestHeaderFieldsTooLarge)
	}
}

// TestServeUntilListenerFails checks that a broken listener is an error.
func TestServeUntilListenerFails(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_ = listener.Close()
	if err := serveUntil(context.Background(), listener, http.NotFoundHandler()); err == nil {
		t.Error("serveUntil on a closed listener = nil, want an error")
	}
}
