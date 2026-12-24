package tmdb

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	// lackingKeep is how long a title TMDB said it lacks is taken to be
	// missing before it is asked about again.
	lackingKeep = 7 * 24 * time.Hour
	// lackingRun is how many titles in a row TMDB may lack before its answers
	// are doubted. The longest real run seen was 3.
	lackingRun = 10
	// lackingParts is how many parts the built-in list is asked about again
	// in, one part for each refresh of the places.
	lackingParts = 7
)

// lackingTXT lists the IMDB id of every title with a recorded filming place
// that TMDB said it does not have, one to a line.
//
//go:embed lacking.txt
var lackingTXT string

// lackingList returns the built-in list in order.
var lackingList = sync.OnceValue(func() []string {
	return strings.Fields(lackingTXT)
})

// lackingSet returns the built-in list as a set.
var lackingSet = sync.OnceValue(func() map[string]bool {
	out := make(map[string]bool, len(lackingList()))
	for _, id := range lackingList() {
		out[id] = true
	}
	return out
})

// lacking knows which titles TMDB does not have: the built-in list, less the
// titles TMDB has since added, and those it said it lacks since the start.
type lacking struct {
	// mu guards the fields below.
	mu sync.Mutex
	// found holds the listed titles TMDB has since added.
	found map[string]bool
	// learned holds when TMDB said it lacks a title the list does not hold.
	learned map[string]time.Time
	// run lists the unlisted titles TMDB lacked since it last knew one.
	run []string
	// now returns the current time, overridable in tests.
	now func() time.Time
}

// newLacking returns a lacking that knows the built-in list.
func newLacking() *lacking {
	return &lacking{found: map[string]bool{}, learned: map[string]time.Time{}, now: time.Now}
}

// lacks reports whether TMDB is known not to have the title.
func (l *lacking) lacks(imdbID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if lackingSet()[imdbID] {
		return !l.found[imdbID]
	}
	at, ok := l.learned[imdbID]
	return ok && l.now().Sub(at) < lackingKeep
}

// note records TMDB's answer about a title. Once lackingRun unlisted titles in
// a row are missing the answers are doubted: the whole run is forgotten, and
// nothing is learned until TMDB knows a title again.
func (l *lacking) note(imdbID string, known bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	listed := lackingSet()[imdbID]
	switch {
	case known && listed:
		l.run, l.found[imdbID] = nil, true
	case known:
		l.run = nil
		delete(l.learned, imdbID)
	case listed:
		delete(l.found, imdbID)
	case len(l.run)+1 < lackingRun:
		l.run = append(l.run, imdbID)
		l.learned[imdbID] = l.now()
	default:
		for _, id := range append(l.run, imdbID) {
			delete(l.learned, id)
		}
		if len(l.run) < lackingRun {
			l.run = append(l.run, imdbID)
		}
	}
}

// Lacks reports whether TMDB is known not to have the title with the given
// IMDB id. It asks nothing, so a title no one has asked about is not lacking.
func (c *HTTPClient) Lacks(imdbID string) bool {
	return c.lacking.lacks(imdbID)
}

// Learn asks TMDB about a title even when it is known to lack it, remembers
// the answer for Lacks, and reports whether TMDB has the title. A failed
// request teaches nothing.
func (c *HTTPClient) Learn(ctx context.Context, imdbID string) (bool, error) {
	_, err := c.find(ctx, imdbID)
	switch {
	case err == nil:
		c.lacking.note(imdbID, true)
		return true, nil
	case errors.Is(err, ErrNotFound):
		c.lacking.note(imdbID, false)
		return false, nil
	}
	return false, err
}

// LackingPart returns the part of the built-in list to ask about again after
// the places' refresh at built. Each title's turn comes once in lackingParts
// days.
func LackingPart(built time.Time) []string {
	part := int(built.Unix()/int64(24*time.Hour/time.Second)) % lackingParts
	var out []string
	for i, id := range lackingList() {
		if i%lackingParts == part {
			out = append(out, id)
		}
	}
	return out
}
