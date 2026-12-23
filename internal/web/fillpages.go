package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// FillPause spaces the pages built for crawlers. Each may ask several
	// sources several questions, and nobody waits on it.
	FillPause = 30 * time.Second
	// fillPlaceFloor is how many titles a place needs for a saved page.
	fillPlaceFloor = 5
	// fillTitles is how many titles, most famous first, get a saved page.
	fillTitles = 4_000
	// fillRenew is how old a saved page gets before it is built again.
	fillRenew = 5 * 24 * time.Hour
	// fillRetry is how long a page that failed to build is left alone.
	fillRetry = 6 * time.Hour
	// fillSkip is how long a title that does not belong is left alone.
	fillSkip = 7 * 24 * time.Hour
	// fillTimeout bounds one page's lookups.
	fillTimeout = 5 * time.Minute
)

// PageCatalog lists what the pages saved for crawlers are about.
type PageCatalog interface {
	// CurrentAddresses returns the places with at least atLeast titles that
	// still exist as places, most filmed first.
	CurrentAddresses(atLeast int) []wikidata.Address
	// FamousTitles returns the IMDB ids of the first n titles, most famous
	// first.
	FamousTitles(n int) []string
}

// UsePageStore keeps whole pages for crawlers in dir. Without it crawlers get
// only what stored answers can draw, and the sitemap lists the main pages.
func (s *Server) UsePageStore(dir string) error {
	pages, err := openPageStore(dir)
	if err != nil {
		return err
	}
	s.pages = pages
	return nil
}

// pageFiller builds the saved pages one at a time.
type pageFiller struct {
	// server draws the pages and keeps them.
	server *Server
	// routes is the site's own handler.
	routes http.Handler
	// catalog lists what to build.
	catalog PageCatalog
	// failed remembers the keys whose page just failed.
	failed *memo[struct{}]
	// skipped remembers the titles that do not belong.
	skipped *memo[struct{}]
}

// newPageFiller returns a filler for server's page store.
func newPageFiller(server *Server, catalog PageCatalog) *pageFiller {
	return &pageFiller{
		server: server, routes: server.Routes(), catalog: catalog,
		failed: newMemo[struct{}](fillRetry), skipped: newMemo[struct{}](fillSkip),
	}
}

// FillPages builds the pages crawlers and the sitemap are given, one every
// pause, until ctx ends: first the places and titles with none, then the
// oldest again. It does nothing without a page store.
func (s *Server) FillPages(ctx context.Context, catalog PageCatalog, pause time.Duration) {
	if s.pages == nil {
		return
	}
	filler := newPageFiller(s, catalog)
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if n := s.pages.Expire(); n > 0 {
			s.log.Info("saved pages expired", "pages", n)
		}
		filler.step(ctx)
	}
}

// fillJob is one page to build.
type fillJob struct {
	// key is the place's item or the title's IMDB id.
	key string
	// path is a place's address, empty for a title, whose address its name
	// decides.
	path string
}

// next returns the page to build now: the first with none saved, else the
// oldest one past fillRenew. It reports false when every page is fresh.
func (f *pageFiller) next() (fillJob, bool) {
	var oldest fillJob
	var oldestBuilt time.Time
	consider := func(job fillJob) bool {
		if _, ok := f.failed.Get(job.key); ok {
			return false
		}
		if _, ok := f.skipped.Get(job.key); ok {
			return false
		}
		page, saved := f.server.pages.Find(job.key)
		if !saved {
			return true
		}
		due := f.server.pages.now().Sub(page.Built) > fillRenew
		if due && (oldest.key == "" || page.Built.Before(oldestBuilt)) {
			oldest, oldestBuilt = job, page.Built
		}
		return false
	}
	for _, addr := range f.catalog.CurrentAddresses(fillPlaceFloor) {
		if job := (fillJob{key: addr.Item, path: addr.Path()}); consider(job) {
			return job, true
		}
	}
	for _, id := range f.catalog.FamousTitles(fillTitles) {
		if job := (fillJob{key: id}); consider(job) {
			return job, true
		}
	}
	return oldest, oldest.key != ""
}

// step builds the next page, if one is due, and reports whether it saved it.
func (f *pageFiller) step(ctx context.Context) bool {
	job, ok := f.next()
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, fillTimeout)
	defer cancel()
	path, err := f.address(ctx, job)
	if err == nil && path == "" {
		f.skipped.Put(job.key, struct{}{})
		f.server.pages.Remove(job.key)
		return false
	}
	if err == nil {
		err = f.build(ctx, job.key, path)
	}
	if err != nil {
		f.failed.Put(job.key, struct{}{})
		f.server.log.Warn("saved page failed", "key", job.key, "path", path, "err", err)
		return false
	}
	return true
}

// address returns where a job's page lives, empty when the title should have
// no saved page: it has no poster, is too explicit, or has no filming place
// closer than its country.
func (f *pageFiller) address(ctx context.Context, job fillJob) (string, error) {
	if job.path != "" {
		return job.path, nil
	}
	s := f.server
	found, err := s.tmdb.FindByIMDB(ctx, job.key)
	if err != nil {
		return "", fmt.Errorf("%w: find title: %w", ErrPageBuild, err)
	}
	if found == nil {
		return "", nil
	}
	fetch := s.tmdb.Movie
	if found.IsTV() {
		fetch = s.tmdb.Show
	}
	title, err := fetch(ctx, found.TMDBID)
	if err != nil {
		return "", fmt.Errorf("%w: fetch title: %w", ErrPageBuild, err)
	}
	if title.PosterURL == "" {
		return "", nil
	}
	if !title.IsTV() {
		explicit, err := s.explicitTitle(ctx, title.TMDBID, title.IMDBID)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrPageBuild, err)
		}
		if explicit {
			return "", nil
		}
	}
	short := s.attachPlaces(ctx, title)
	placed := slices.ContainsFunc(title.Locations, func(l model.Location) bool { return l.Source != "country" })
	if !placed && short {
		return "", fmt.Errorf("%w: places came back short", ErrPageBuild)
	}
	if !placed {
		return "", nil
	}
	return title.Path(), nil
}

// build draws the page at path live, so its answers are stored, then again
// from the stored answers alone, and saves the second when it is whole.
func (f *pageFiller) build(ctx context.Context, key, path string) error {
	rec := warmGet(ctx, f.routes, path)
	if to := rec.Header().Get("Location"); rec.Code == http.StatusMovedPermanently && to != "" {
		path = to
		rec = warmGet(ctx, f.routes, path)
	}
	if rec.Code != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrPageBuild, rec.Code)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPageBuild, err)
	}
	rec, whole := storedRender(f.routes, req)
	if !whole || rec.Code != http.StatusOK {
		return fmt.Errorf("%w: answers missing", ErrPageBuild)
	}
	return f.server.pages.Put(path, key, rec.Body.Bytes())
}
