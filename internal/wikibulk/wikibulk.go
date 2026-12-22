// Package wikibulk sends the bulk reads the data commands make of Wikidata and
// Wikipedia. It asks one request at a time and waits as long as a host says,
// since a command has no visitor waiting on it.
package wikibulk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// UserAgent identifies the gathering run to Wikimedia.
	UserAgent = "article-reader/1.0"
	// wikidataEndpoint is the Wikidata query service.
	wikidataEndpoint = "https://query.wikidata.org/sparql"
	// wikipediaEndpoint is the English Wikipedia action API.
	wikipediaEndpoint = "https://en.wikipedia.org/w/api.php"
	// MaxTries is how many times one request is sent before the run stops. A
	// stopped run picks up where it left off.
	MaxTries = 8
	// requestTimeout bounds one request, which may carry every title on record.
	requestTimeout = 2 * time.Minute
	// firstWait is the wait after a first refusal that names none. Each
	// further one doubles it.
	firstWait = 5 * time.Second
)

// Source sends requests to Wikimedia one at a time and waits out refusals for
// as long as the host asks.
type Source struct {
	// Client performs the requests.
	Client *http.Client
	// Wikidata is the query service's address.
	Wikidata string
	// Wikipedia is the action API's address.
	Wikipedia string
	// Progress receives a line for every wait.
	Progress func(string)
	// Sleep waits between requests, or until ctx ends.
	Sleep func(ctx context.Context, d time.Duration) error
}

// New returns a Source that talks to Wikimedia and reports its waits to
// progress.
func New(progress func(string)) *Source {
	return &Source{
		Client: &http.Client{Timeout: requestTimeout}, Wikidata: wikidataEndpoint, Wikipedia: wikipediaEndpoint,
		Progress: progress, Sleep: sleep,
	}
}

// sleep waits for d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Post sends a form and passes the answer's body to read, trying again after
// a refusal or a broken answer.
func (s *Source) Post(ctx context.Context, endpoint, accept string, form url.Values, read func(io.Reader) error) error {
	wait := firstWait
	var err error
	for range MaxTries {
		var asked time.Duration
		if asked, err = s.once(ctx, endpoint, accept, form, read); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrStopped) {
			return fmt.Errorf("%w: %w", ErrRequest, err)
		}
		pause := wait
		if asked > 0 {
			pause = asked
		}
		s.Progress(fmt.Sprintf("refused (%v): waiting %s", err, pause))
		if err := s.Sleep(ctx, pause); err != nil {
			return err
		}
		wait *= 2
	}
	return fmt.Errorf("%w: refused %d times: %w", ErrRequest, MaxTries, err)
}

// once sends a form a single time. It returns the wait the host asked for,
// zero when it named none.
func (s *Source) once(ctx context.Context, endpoint, accept string, form url.Values,
	read func(io.Reader) error) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, fmt.Errorf("%w: build request: %w", ErrStopped, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", UserAgent)
	resp, err := s.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	asked := time.Duration(max(secs, 0)) * time.Second
	switch {
	case resp.StatusCode == http.StatusOK:
		return asked, read(resp.Body)
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError:
		return asked, fmt.Errorf("status %d", resp.StatusCode)
	default:
		return 0, fmt.Errorf("%w: status %d", ErrStopped, resp.StatusCode)
	}
}

// Rows runs a query and returns its rows, each mapping a variable to its
// value.
func (s *Source) Rows(ctx context.Context, query string) ([]map[string]string, error) {
	var out []map[string]string
	err := s.Post(ctx, s.Wikidata, "application/sparql-results+json", url.Values{"query": {query}},
		func(r io.Reader) error {
			var answer struct {
				Results struct {
					Bindings []map[string]struct {
						Value string `json:"value"`
					} `json:"bindings"`
				} `json:"results"`
			}
			if err := json.NewDecoder(r).Decode(&answer); err != nil {
				return fmt.Errorf("decode rows: %w", err)
			}
			out = make([]map[string]string, len(answer.Results.Bindings))
			for i, b := range answer.Results.Bindings {
				out[i] = make(map[string]string, len(b))
				for k, v := range b {
					out[i][k] = v.Value
				}
			}
			return nil
		})
	return out, err
}

// ItemID returns the item id at the end of an entity's address, such as Q90.
func ItemID(uri string) string {
	return uri[strings.LastIndex(uri, "/")+1:]
}

// WriteFile writes a file whole or not at all.
func WriteFile(path string, raw []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil { //nolint:gosec // Public data.
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}
