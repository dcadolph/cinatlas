package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// tryLaterWait is the least time a page asks a reader to wait when TMDB could
// not be asked about its subject.
const tryLaterWait = 5 * time.Minute

// tryLaterText explains a page TMDB could not be asked about.
const tryLaterText = "We couldn't reach our film database. Please try again in a few minutes."

const (
	// laterTitle heads the page of a title whose medium is not known yet.
	laterTitle = "This page isn't loading right now"
	// laterFilm heads a film's page.
	laterFilm = "This film page isn't loading right now"
	// laterSeries heads a series' page.
	laterSeries = "This series page isn't loading right now"
	// laterPerson heads a person's page.
	laterPerson = "This person's page isn't loading right now"
	// laterSearch heads a search for people.
	laterSearch = "This search isn't loading right now"
	// laterGlobe heads a globe.
	laterGlobe = "This globe isn't loading right now"
)

// laterMedia returns the heading for a title page of the given medium.
func laterMedia(media string) string {
	if media == model.MediaTV {
		return laterSeries
	}
	return laterFilm
}

// tryLater is a page that could not be loaded now and may load soon.
type tryLater struct {
	// Heading says which kind of page is not loading.
	Heading string
	// Again is the address the button loads.
	Again string
}

// orStored asks TMDB, and when it cannot be asked asks again for the answer
// stored before, however old. It reports whether the answer is a stored one.
// TMDB's own "not found" is an answer and stands.
func orStored[T any](ctx context.Context, ask func(context.Context) (T, error)) (T, bool, error) {
	got, err := ask(ctx)
	if err == nil || errors.Is(err, tmdb.ErrNotFound) || httpcache.IsStoredOnly(ctx) {
		return got, false, err
	}
	stored, _ := httpcache.StoredOnly(ctx)
	if old, storedErr := ask(stored); storedErr == nil {
		return old, true, nil
	}
	return got, false, err
}

// renderTryLater answers a page TMDB could not be asked about, under heading.
// The answer is a 503 no cache may keep, since what it is about may well exist.
func (s *Server) renderTryLater(w http.ResponseWriter, r *http.Request, data pageData, heading string, err error) {
	data.Title, data.Error = heading, tryLaterText
	data.TryLater = &tryLater{Heading: heading, Again: r.URL.RequestURI()}
	w.Header().Set("Retry-After", strconv.Itoa(tryLaterSeconds(err)))
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, http.StatusServiceUnavailable, "index.html", data)
}

// renderMissing answers a page whose subject could not be had: a 404 when TMDB
// says there is no such thing, else the page that asks to try later.
func (s *Server) renderMissing(w http.ResponseWriter, r *http.Request, heading string, err error) {
	if errors.Is(err, tmdb.ErrNotFound) {
		s.handleNotFound(w, r)
		return
	}
	s.renderTryLater(w, r, pageData{}, heading, err)
}

// tryLaterSeconds returns how many seconds to wait after err: tryLaterWait, or
// the wait TMDB named when that is longer.
func tryLaterSeconds(err error) int {
	wait := tryLaterWait
	var refused *tmdb.RefusedError
	if errors.As(err, &refused) {
		wait = max(wait, refused.Wait)
	}
	return int((wait + time.Second - 1) / time.Second)
}
