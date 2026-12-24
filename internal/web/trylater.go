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
// not be asked about its title.
const tryLaterWait = 5 * time.Minute

// tryLaterText explains a title page TMDB could not be asked about.
const tryLaterText = "We couldn't reach our film database. Please try again in a few minutes."

// mediaUnknown marks a title whose medium is not known yet.
const mediaUnknown = "unknown"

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

// renderTryLater answers a title page TMDB could not be asked about. The
// answer is a 503 no cache may keep, since the title may well exist.
func (s *Server) renderTryLater(w http.ResponseWriter, r *http.Request, data pageData, media string, err error) {
	page := tryLater{Heading: "This film page isn't loading right now", Again: r.URL.RequestURI()}
	switch media {
	case model.MediaTV:
		page.Heading = "This series page isn't loading right now"
	case mediaUnknown:
		page.Heading = "This page isn't loading right now"
	}
	data.Title, data.Error, data.TryLater = page.Heading, tryLaterText, &page
	w.Header().Set("Retry-After", strconv.Itoa(tryLaterSeconds(err)))
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, http.StatusServiceUnavailable, "index.html", data)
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
