package web

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// wantedCap bounds the titles waiting for a page.
	wantedCap = 1_000
	// wantedPerDay is how many titles crawlers were refused get a page in a day.
	wantedPerDay = 200
)

// wantedTitles are the titles a crawler was refused, waiting for a page. It
// keeps their IMDB ids alone, in memory, and nothing about who asked. It is
// safe for concurrent use.
type wantedTitles struct {
	// mu guards the fields below.
	mu sync.Mutex
	// waiting lists the titles in the order they were refused.
	waiting []string
	// placed counts the refusals of titles that have a place on record.
	placed int
	// other counts the refusals of every other title.
	other int
}

// add notes that a crawler was refused the title known by ids, which is empty
// for one with no place on record.
func (w *wantedTitles) add(ids []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(ids) == 0 {
		w.other++
		return
	}
	w.placed++
	if len(w.waiting) < wantedCap && !slices.Contains(w.waiting, ids[0]) {
		w.waiting = append(w.waiting, ids[0])
	}
}

// take returns the title that has waited longest and takes it off the list.
func (w *wantedTitles) take() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.waiting) == 0 {
		return "", false
	}
	id := w.waiting[0]
	w.waiting = w.waiting[1:]
	return id, true
}

// totals returns the refusals counted since the start, and the titles waiting.
func (w *wantedTitles) totals() (placed, other, waiting int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.placed, w.other, len(w.waiting)
}

// titleNumbered reads the medium and TMDB number out of a title page's
// address. It reports false for any other address.
func titleNumbered(path string) (string, int, bool) {
	media := ""
	rest, ok := strings.CutPrefix(path, "/movie/")
	if !ok {
		media = model.MediaTV
		if rest, ok = strings.CutPrefix(path, "/tv/"); !ok {
			return "", 0, false
		}
	}
	number, _, _ := strings.Cut(rest, "-")
	id, err := strconv.Atoi(number)
	return media, id, err == nil && id > 0
}

// savedTitle returns the address of the saved page of the title at path, for a
// link that spells its name another way. It is empty when none is saved.
func (s *Server) savedTitle(path string) string {
	media, id, ok := titleNumbered(path)
	if !ok || s.pages == nil {
		return ""
	}
	for _, key := range s.tmdb.TitlesNumbered(media, id) {
		if page, saved := s.pages.Find(key); saved {
			return page.Path
		}
	}
	return ""
}

// noteRefused notes the title at path as refused to a crawler. Any other
// address is let be.
func (s *Server) noteRefused(path string) {
	if media, id, ok := titleNumbered(path); ok {
		s.wanted.add(s.tmdb.TitlesNumbered(media, id))
	}
}
