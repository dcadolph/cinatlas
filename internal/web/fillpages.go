package web

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/throttle"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// fillIdle is how long the filler rests when every page is fresh.
	fillIdle = 30 * time.Second
	// fillTitlePause spaces title pages. TMDB allows about 40 requests a
	// second, and a title asks it for far fewer than two seconds' worth.
	fillTitlePause = 2 * time.Second
	// fillTitleBusy spaces title pages while people are on the site.
	fillTitleBusy = 4 * time.Second
	// fillTitleFail is the rest after a title fails. A source that turns one
	// away would turn the next away too.
	fillTitleFail = time.Minute
	// fillAgainPause spaces the lookups of titles TMDB lacks.
	fillAgainPause = 2 * time.Second
	// fillPlaceRest is the least rest between place pages.
	fillPlaceRest = 10 * time.Millisecond
	// fillPlaceBusy is how many times as long as a place page took to draw
	// the filler rests after it while people are on the site.
	fillPlaceBusy = 4
	// fillVisit is how long after a person's last page the site counts as
	// having people on it.
	fillVisit = 2 * time.Minute
	// fillSpare is the spare memory the filler waits for.
	fillSpare = 150 << 20
	// fillSpareWait is how long the filler waits before it looks again.
	fillSpareWait = 5 * time.Second
	// fillPicturePause spaces the pages whose pictures are filled in.
	fillPicturePause = time.Second
	// fillPictureBusy is the wait when Wikimedia is busy and names no time.
	fillPictureBusy = time.Minute
	// fillLinkedKeep is how long the list of linked titles is kept.
	fillLinkedKeep = time.Hour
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
	// Built returns when the places were last pulled, the zero time when they
	// have not been.
	Built() time.Time
	// CurrentAddresses returns the places with at least atLeast titles that
	// still exist as places, most filmed first.
	CurrentAddresses(atLeast int) []wikidata.Address
	// LinkedTitles returns the IMDB ids of the titles on the first page of
	// the places with at least atLeast titles, most famous first.
	LinkedTitles(atLeast, perPage int) []string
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
	pages.dropHomePages()
	s.pages = pages
	return nil
}

// NoteVisits remembers when a person last asked for a page, so the filler
// can slow down while people are on the site.
func (s *Server) NoteVisits(next http.Handler) http.Handler {
	if next == nil {
		panic("NoteVisits: handler required")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !machinePath(r.URL.Path) && !isCrawler(r.UserAgent()) {
			s.lastVisit.Store(s.now().Unix())
		}
		next.ServeHTTP(w, r)
	})
}

// visited reports whether people are on the site.
func (s *Server) visited() bool {
	return s.now().Sub(time.Unix(s.lastVisit.Load(), 0)) < fillVisit
}

// pageFiller builds the saved pages. One loop draws pages and another fills in
// the pictures of the places drawn without them.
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
	// missing lists the titles TMDB said it lacks since it last knew one.
	missing []string
	// doubting is set while so many titles in a row are missing that TMDB's
	// answers are doubted.
	doubting bool
	// again lists the titles TMDB lacks that are still to be asked about after
	// the refresh at againFor.
	again []string
	// againFor is the refresh again was listed for.
	againFor time.Time
	// spare returns the machine's spare memory, false when it is not known.
	spare func() (int64, bool)
	// prunedFor is the refresh the saved places were last checked against.
	prunedFor time.Time
	// people are the people who get a saved page.
	people []listedPerson
	// peopleFor is the refresh every one of them was last found saved for.
	peopleFor time.Time
	// holding is set while too few file slots are free for new title pages.
	holding bool
	// wantedDay is the day wantedBuilt counts for.
	wantedDay string
	// wantedBuilt counts the titles taken from the server's wanted list that day.
	wantedBuilt int
	// linked holds the titles the place pages link, as of linkedAt.
	linked []string
	// linkedAt is when linked was listed.
	linkedAt time.Time
}

// newPageFiller returns a filler for server's page store.
func newPageFiller(server *Server, catalog PageCatalog) *pageFiller {
	return &pageFiller{
		server: server, routes: server.Routes(), catalog: catalog,
		failed: newMemo[struct{}](fillRetry), skipped: newMemo[struct{}](fillSkip),
		spare: wikidata.SpareMemory, people: rankedPeople(),
	}
}

// FillPages builds the pages crawlers and the sitemap are given until ctx
// ends: first the places with none, from what is stored, then the listed
// people, then the titles the places link and the famous ones, then the oldest
// again. The places'
// pictures are filled in alongside, and part of the titles TMDB lacks is asked
// about again. It does nothing without a page store.
func (s *Server) FillPages(ctx context.Context, catalog PageCatalog) {
	if s.pages == nil {
		return
	}
	filler := newPageFiller(s, catalog)
	var wg sync.WaitGroup
	for _, turn := range []func(context.Context) time.Duration{filler.drawTurn, filler.pictureTurn, filler.againTurn} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			filler.loop(ctx, turn)
		}()
	}
	wg.Wait()
}

// loop takes turns until ctx ends, resting as long as each one says, and
// takes none while the machine is short of memory.
func (f *pageFiller) loop(ctx context.Context, turn func(context.Context) time.Duration) {
	for {
		rest := fillSpareWait
		if spare, ok := f.spare(); !ok || spare >= fillSpare {
			rest = turn(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(rest):
		}
	}
}

// fillJob is one page to build.
type fillJob struct {
	// key is the place's item, the person's key or the title's IMDB id.
	key string
	// path is a place's or a person's address, empty for a title, whose
	// address its name decides.
	path string
	// person marks a person's page, which asks TMDB as a title's does.
	person bool
}

// left reports whether a job's page just failed or does not belong, or TMDB
// lacks the title.
func (f *pageFiller) left(job fillJob) bool {
	_, failed := f.failed.Get(job.key)
	_, skipped := f.skipped.Get(job.key)
	return failed || skipped || f.server.tmdb.Lacks(job.key)
}

// due reports whether a saved page is old enough to build again.
func (f *pageFiller) due(page savedPage) bool {
	return f.server.pages.now().Sub(page.Built) > fillRenew
}

// next returns the page to draw now: the first place with none saved at the
// address it has now, or one older than the places' own facts, else the first
// such person, else a title a crawler was refused, else the first title with
// none, else the oldest title past
// fillRenew. While few file slots are free a title with none waits, since its
// page would only push out something else. It reports false when there is
// nothing to draw.
func (f *pageFiller) next() (fillJob, bool) {
	pulled := f.catalog.Built()
	for _, addr := range f.catalog.CurrentAddresses(fillPlaceFloor) {
		job := fillJob{key: addr.Item, path: addr.Path()}
		page, saved := f.server.pages.Find(job.key)
		stale := !saved || page.Path != job.path || page.Built.Before(pulled)
		if stale && !f.left(job) {
			return job, true
		}
	}
	if job, ok := f.nextPerson(pulled); ok {
		return job, true
	}
	holding := f.holdsTitles()
	if !holding {
		if job, ok := f.nextWanted(); ok {
			return job, true
		}
	}
	var oldest fillJob
	var oldestBuilt time.Time
	for _, ids := range [][]string{f.linkedTitles(), f.catalog.FamousTitles(fillTitles)} {
		for _, id := range ids {
			job := fillJob{key: id}
			page, saved := f.server.pages.Find(id)
			if saved && !f.due(page) || !saved && holding || f.left(job) {
				continue
			}
			if !saved {
				return job, true
			}
			if oldest.key == "" || page.Built.Before(oldestBuilt) {
				oldest, oldestBuilt = job, page.Built
			}
		}
	}
	return oldest, oldest.key != ""
}

// nextWanted returns the next title a crawler was refused that has no saved
// page, up to wantedPerDay in a day. It reports false when there is none.
func (f *pageFiller) nextWanted() (fillJob, bool) {
	if day := f.server.pages.now().UTC().Format(time.DateOnly); day != f.wantedDay {
		f.wantedDay, f.wantedBuilt = day, 0
	}
	for f.wantedBuilt < wantedPerDay {
		id, ok := f.server.wanted.take()
		if !ok {
			break
		}
		job := fillJob{key: id}
		if _, saved := f.server.pages.Find(id); saved || f.left(job) {
			continue
		}
		f.wantedBuilt++
		return job, true
	}
	return fillJob{}, false
}

// holdsTitles reports whether new title pages wait for file slots, and logs
// when that changes.
func (f *pageFiller) holdsTitles() bool {
	if short := f.server.slotsShort(); short != f.holding {
		f.holding = short
		f.server.log.Info("new title pages wait for file slots", "waiting", short)
	}
	return f.holding
}

// nextPerson returns the first listed person with no saved page at their
// address, or one older than the places' facts, which were pulled at pulled. It
// reports false when there is none, and while no places are loaded, since a
// person's page is about places.
func (f *pageFiller) nextPerson(pulled time.Time) (fillJob, bool) {
	if pulled.IsZero() {
		return fillJob{}, false
	}
	saved := 0
	for _, p := range f.people {
		job := fillJob{key: p.key(), path: p.path(), person: true}
		page, ok := f.server.pages.Find(job.key)
		if ok && page.Path == job.path && !page.Built.Before(pulled) {
			saved++
			continue
		}
		if !f.left(job) {
			return job, true
		}
	}
	if saved == len(f.people) && !pulled.Equal(f.peopleFor) {
		f.peopleFor = pulled
		f.server.log.Info("people pages saved", "pages", saved, "since", pulled)
	}
	return fillJob{}, false
}

// linkedTitles returns the titles the saved place pages link, listed again
// once the list is older than fillLinkedKeep.
func (f *pageFiller) linkedTitles() []string {
	if now := f.server.pages.now(); len(f.linked) == 0 || now.Sub(f.linkedAt) > fillLinkedKeep {
		f.linked, f.linkedAt = f.catalog.LinkedTitles(fillPlaceFloor, maxPlaceMovies), now
	}
	return f.linked
}

// prune removes the saved pages of places that no longer have enough titles
// for one, once for each refresh. It does nothing while no places are loaded.
func (f *pageFiller) prune() {
	built := f.catalog.Built()
	if built.Equal(f.prunedFor) {
		return
	}
	places := map[string]bool{}
	for _, addr := range f.catalog.CurrentAddresses(fillPlaceFloor) {
		places[addr.Item] = true
	}
	if len(places) == 0 {
		return
	}
	f.prunedFor = built
	for _, page := range f.server.pages.All() {
		if placeAddress(page.Path) && !places[page.Key] {
			f.server.pages.Remove(page.Key)
			f.server.log.Info("saved place page removed", "path", page.Path)
		}
	}
}

// drawTurn draws one page and returns how long to rest.
func (f *pageFiller) drawTurn(ctx context.Context) time.Duration {
	f.prune()
	job, ok := f.next()
	if job.path == "" {
		if n := f.server.pages.Expire(); n > 0 {
			f.server.log.Info("saved pages expired", "pages", n)
		}
	}
	if !ok {
		return fillIdle
	}
	start := time.Now()
	built := f.step(ctx, job)
	switch {
	case job.path != "" && !job.person && f.server.visited():
		return max(fillPlaceRest, fillPlaceBusy*time.Since(start))
	case job.path != "" && !job.person:
		return max(fillPlaceRest, time.Since(start))
	case !built:
		if _, failed := f.failed.Get(job.key); failed {
			return fillTitleFail
		}
	}
	if f.server.visited() {
		return fillTitleBusy
	}
	return fillTitlePause
}

// step builds one page and reports whether it saved it.
func (f *pageFiller) step(ctx context.Context, job fillJob) bool {
	ctx, cancel := context.WithTimeout(ctx, fillTimeout)
	defer cancel()
	path, err := f.address(ctx, job)
	if job.path == "" && errors.Is(err, tmdb.ErrNotFound) {
		f.lacks(job)
		return false
	}
	if err == nil && job.path == "" {
		f.settle()
	}
	if err == nil && path == "" {
		f.skipped.Put(job.key, struct{}{})
		f.server.pages.Remove(job.key)
		return false
	}
	if err == nil && job.path != "" && !job.person {
		err = f.save(ctx, job.key, path, true)
	} else if err == nil {
		err = f.build(ctx, job.key, path, false)
	}
	return f.kept(job, err)
}

// lacks notes a title TMDB has no record of. When so many came in a row that
// the answer is doubted, every title of the run is a failure like any other.
func (f *pageFiller) lacks(job fillJob) {
	f.server.log.Info("title not on tmdb", "key", job.key)
	f.missing = append(f.missing, job.key)
	if f.server.tmdb.Lacks(job.key) {
		return
	}
	if !f.doubting {
		f.server.log.Warn("tmdb lacks too many titles in a row: slowing down", "titles", len(f.missing))
	}
	f.doubting = true
	for _, key := range f.missing {
		f.failed.Put(key, struct{}{})
	}
	f.missing = nil
}

// settle ends a run of missing titles once TMDB knows one. The pages saved for
// the titles it does lack go.
func (f *pageFiller) settle() {
	for _, key := range f.missing {
		if f.server.tmdb.Lacks(key) {
			f.server.pages.Remove(key)
		}
	}
	f.missing, f.doubting = nil, false
}

// againTurn asks TMDB again about one title it lacks, or one whose number there
// is not known, and returns how long to rest. One that could not be asked about
// goes to the back of the line. Each refresh of the places, and each start,
// brings a new part of the list and every title with no number.
func (f *pageFiller) againTurn(ctx context.Context) time.Duration {
	if built := f.catalog.Built(); !built.Equal(f.againFor) {
		unnumbered := f.server.tmdb.Unnumbered(f.catalog.FamousTitles(math.MaxInt))
		f.again, f.againFor = append(tmdb.LackingPart(built), unnumbered...), built
	}
	if len(f.again) == 0 {
		return fillIdle
	}
	key := f.again[0]
	f.again = f.again[1:]
	lacked := f.server.tmdb.Lacks(key)
	found, err := f.server.tmdb.Learn(ctx, key)
	if err != nil {
		f.server.log.Warn("missing title not asked about", "key", key, "err", err)
		f.again = append(f.again, key)
		return fillTitleFail
	}
	if found && lacked {
		f.server.log.Info("title now on tmdb", "key", key)
	}
	if len(f.again) == 0 {
		f.server.log.Info("missing titles asked about again")
	}
	return fillAgainPause
}

// kept reports whether a page was built, and leaves one that was not alone
// for a while.
func (f *pageFiller) kept(job fillJob, err error) bool {
	if err == nil {
		return true
	}
	f.failed.Put(job.key, struct{}{})
	f.server.log.Warn("saved page failed", "key", job.key, "path", job.path, "err", err)
	return false
}

// nextPicture returns the place to fill in now: the first saved without all
// its pictures, else the oldest past fillRenew. It reports false when every
// saved place is whole and fresh.
func (f *pageFiller) nextPicture() (fillJob, bool) {
	var oldest fillJob
	var oldestBuilt time.Time
	for _, addr := range f.catalog.CurrentAddresses(fillPlaceFloor) {
		job := fillJob{key: addr.Item, path: addr.Path()}
		page, saved := f.server.pages.Find(job.key)
		if !saved || !page.Bare && !f.due(page) || f.left(job) {
			continue
		}
		if page.Bare {
			return job, true
		}
		if oldest.key == "" || page.Built.Before(oldestBuilt) {
			oldest, oldestBuilt = job, page.Built
		}
	}
	return oldest, oldest.key != ""
}

// pictureTurn fills in one place's pictures and returns how long to rest. A
// place Wikimedia turns away keeps its turn until the wait it asked for is
// over.
func (f *pageFiller) pictureTurn(ctx context.Context) time.Duration {
	job, ok := f.nextPicture()
	if !ok {
		return fillIdle
	}
	ctx, cancel := context.WithTimeout(ctx, fillTimeout)
	defer cancel()
	_, err := f.server.locator.Picture(ctx, job.key)
	if wait, refused := pictureWait(err); refused {
		f.server.log.Info("place pictures waiting", "path", job.path, "wait", wait.Round(time.Second))
		return wait
	}
	if err == nil {
		page, _ := f.server.pages.Find(job.key)
		err = f.build(ctx, job.key, job.path, page.Bare)
	}
	if f.kept(job, err) {
		if page, _ := f.server.pages.Find(job.key); page.Bare {
			f.failed.Put(job.key, struct{}{})
		}
	}
	return fillPicturePause
}

// pictureWait returns how long a photo lookup's error asks to wait, and false
// when the error is not a refusal.
func pictureWait(err error) (time.Duration, bool) {
	var refused *wikidata.RefusedError
	var busy *throttle.BusyError
	switch {
	case errors.As(err, &refused):
		return max(refused.Wait, fillPicturePause), true
	case errors.As(err, &busy):
		return max(time.Until(busy.Until), fillPicturePause), true
	case errors.Is(err, throttle.ErrBusy):
		return fillPictureBusy, true
	}
	return 0, false
}

// address returns where a job's page lives, empty when the title should have
// no saved page: it has no page of its own on TMDB, has no poster, is too explicit, or has no filming place
// closer than its country.
func (f *pageFiller) address(ctx context.Context, job fillJob) (string, error) {
	if job.path != "" {
		return job.path, nil
	}
	s := f.server
	if _, err := s.tmdb.Learn(ctx, job.key); err != nil {
		return "", fmt.Errorf("%w: find title: %w", ErrPageBuild, err)
	}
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
	if errors.Is(err, tmdb.ErrNotFound) {
		return "", nil
	}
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

// build draws the page at path live, so its answers are stored, and then
// saves it.
func (f *pageFiller) build(ctx context.Context, key, path string, bare bool) error {
	rec := warmGet(ctx, f.routes, path)
	if to := rec.Header().Get("Location"); rec.Code == http.StatusMovedPermanently && to != "" {
		path = to
		rec = warmGet(ctx, f.routes, path)
	}
	if rec.Code != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrPageBuild, rec.Code)
	}
	return f.save(ctx, key, path, bare)
}

// save draws the page at path from stored answers alone and saves it. One with
// answers missing is saved, marked bare, only when bare allows it.
func (f *pageFiller) save(ctx context.Context, key, path string, bare bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPageBuild, err)
	}
	drawn := storedRender(f.routes, req)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: time ran out: %w", ErrPageBuild, err)
	}
	if !drawn.OK || drawn.Code != http.StatusOK {
		return fmt.Errorf("%w: stored page: status %d", ErrPageBuild, drawn.Code)
	}
	if drawn.Missing > 0 && !bare {
		return fmt.Errorf("%w: answers missing", ErrPageBuild)
	}
	return f.server.pages.Put(path, key, drawn.Body.Bytes(), drawn.Missing > 0)
}
