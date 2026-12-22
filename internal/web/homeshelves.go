package web

import (
	"cmp"
	"context"
	"hash/fnv"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// shelfRefresh is how often the home shelves are built again. The
	// trending and in-theaters feeds turn over within a day.
	shelfRefresh = time.Hour
	// shelfCheckPause spaces the title checks of one build apart, so a
	// build never bursts the sources it reads.
	shelfCheckPause = 200 * time.Millisecond
	// shelfRegion is the region the in-theaters feed is pinned to.
	shelfRegion = "US"
	// surpriseLead is how many cards the surprise shelf needs to come first
	// on the home page. With fewer it follows the people shelf.
	surpriseLead = 8
	// personSlot and titleSlot index the person and title prompt pools.
	personSlot, titleSlot = 3, 4
)

// homeShelves holds the home page's shelves as the latest build left them.
// The page reads them and never checks a title while a visitor waits.
type homeShelves struct {
	// checked is signaled when a check of the prompt subjects finishes, so
	// the shelves drawn from them need not wait for the next build.
	checked chan struct{}
	// mu guards the fields below.
	mu sync.RWMutex
	// trending holds the trending titles that meet the title floor.
	trending []model.Movie
	// nowPlaying holds the titles in theaters that meet the title floor.
	nowPlaying []model.Movie
	// people holds the day's people whose globes meet the person floor.
	people []model.Person
	// day is the prompt day people were picked for.
	day string
	// surprise holds the day's titles shot somewhere other than where they
	// are set.
	surprise []model.Movie
	// surpriseDay is the prompt day surprise was picked for.
	surpriseDay string
	// surpriseSettled reports that every title surprise was picked from was
	// checked in full, so it stands for the rest of its day.
	surpriseSettled bool
}

// newHomeShelves returns empty shelves.
func newHomeShelves() *homeShelves {
	return &homeShelves{checked: make(chan struct{}, 1)}
}

// subjectsChecked asks for a build now that a subject check has finished. A
// request already waiting covers this one.
func (h *homeShelves) subjectsChecked() {
	select {
	case h.checked <- struct{}{}:
	default:
	}
}

// fill copies the shelves into the page.
func (h *homeShelves) fill(data *pageData) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	data.Trending, data.NowPlaying = h.trending, h.nowPlaying
	data.PopularPeople, data.Surprise = h.people, h.surprise
	data.SurpriseLeads = len(h.surprise) >= surpriseLead
}

// surpriseDue reports whether the surprise shelf should be picked again for
// day: it was picked for another day, or a source failed while it was.
func (h *homeShelves) surpriseDue(day string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.surpriseDay != day || !h.surpriseSettled
}

// setSurprise shows movies as day's surprise shelf. An unsettled pick of the
// same day replaces the shown shelf only when it has at least as many cards,
// so a source failing on a retry never empties a shelf that was full. It
// reports whether movies is now shown.
func (h *homeShelves) setSurprise(day string, movies []model.Movie, settled bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !settled && h.surpriseDay == day && len(movies) < len(h.surprise) {
		return false
	}
	h.surprise, h.surpriseDay, h.surpriseSettled = movies, day, settled
	return true
}

// RunShelves builds the home shelves now, again every shelfRefresh, and
// whenever a subject check finishes, until ctx ends.
func (s *Server) RunShelves(ctx context.Context) {
	for {
		s.buildShelves(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.shelves.checked:
		case <-time.After(shelfRefresh):
		}
	}
}

// buildShelves builds every home shelf. A trending or in-theaters title
// stays only if its page meets the title floor, and a shelf left with fewer
// than floorShelfCards hides. The people and surprise shelves draw from the
// prompt pools' subjects that passed the latest nightly check, in the day's
// order. People are picked once per prompt day. Surprise is picked again on
// each build of the day until a pick checks every title in full, since a
// source refusing the checks would otherwise hide the shelf all day. A feed
// that fails keeps its shelf as it was.
func (s *Server) buildShelves(ctx context.Context) {
	now := time.Now()
	trending, trendingErr := s.tmdb.Trending(ctx)
	if trendingErr != nil {
		s.log.Error("trending fetch failed", "err", trendingErr)
	}
	nowPlaying, nowErr := s.tmdb.NowPlayingIn(ctx, shelfRegion)
	if nowErr != nil {
		s.log.Error("now playing fetch failed", "err", nowErr)
	}
	trending = flooredTitles(ctx, pastReleases(trending, now, len(trending)), s.titleFloored)
	nowPlaying = flooredTitles(ctx, pastReleases(nowPlaying, now, len(nowPlaying)), s.titleFloored)

	day := s.prompts.day(now)
	s.shelves.mu.RLock()
	samePeople := s.shelves.day == day && len(s.shelves.people) > 0
	s.shelves.mu.RUnlock()
	var people []model.Person
	if !samePeople {
		people = s.shelfPeople(ctx, s.prompts.rotation(now, personSlot))
	}
	var surprise []model.Movie
	pickSurprise := s.shelves.surpriseDue(day)
	settled := true
	if pickSurprise {
		surprise, settled = s.shelfTitles(ctx, s.prompts.rotation(now, titleSlot))
	}
	if ctx.Err() != nil {
		return
	}
	if pickSurprise && !s.shelves.setSurprise(day, surprise, settled) {
		s.log.Warn("surprise shelf kept: retry came back short", "cards", len(surprise))
	}

	s.shelves.mu.Lock()
	if trendingErr == nil {
		s.shelves.trending = trending
	}
	if nowErr == nil {
		s.shelves.nowPlaying = nowPlaying
	}
	if !samePeople && len(people) > 0 {
		s.shelves.people, s.shelves.day = people, day
	}
	s.shelves.mu.Unlock()
	s.log.Info("home shelves built", "trending", len(trending), "now_playing", len(nowPlaying),
		"people", len(people), "surprise", len(surprise), "surprise_settled", settled,
		"took", time.Since(now).Round(time.Second))
}

// flooredTitles keeps, in order, the titles meets passes, up to maxShelf.
// It keeps none when fewer than floorShelfCards pass.
func flooredTitles(ctx context.Context, movies []model.Movie, meets func(context.Context, model.Movie) bool) []model.Movie {
	var kept []model.Movie
	for _, m := range movies {
		if len(kept) == maxShelf || ctx.Err() != nil {
			break
		}
		if meets(ctx, m) {
			kept = append(kept, m)
		}
	}
	if len(kept) < floorShelfCards {
		return nil
	}
	return kept
}

// titleFloored reports whether a title's page meets the title floor and the
// title is fit for the general pages. A title whose explicit check fails sits
// out, so a source outage never lets one through.
func (s *Server) titleFloored(ctx context.Context, m model.Movie) bool {
	explicit, err := s.explicitTitle(ctx, m.TMDBID, m.IMDBID)
	if err != nil {
		s.log.Warn("shelf title explicit check failed", "title", m.Title, "err", err)
		return false
	}
	if explicit {
		s.log.Info("shelf title explicit", "title", m.Title)
		return false
	}
	located, _ := s.shelfLocated(ctx, m)
	return located != nil && titleMeetsFloor(located)
}

// shelfLocated returns the confirmed places a title's page shows, or nil
// when it has none to show, pausing after the lookup so a build never bursts the sources
// it reads. settled is false when a source failed, so the answer may change
// on a later try.
func (s *Server) shelfLocated(ctx context.Context, m model.Movie) (located *locate.Located, settled bool) {
	defer func() {
		select {
		case <-ctx.Done():
		case <-time.After(shelfCheckPause):
		}
	}()
	detail, err := s.tmdb.Movie(ctx, m.TMDBID)
	if err != nil {
		return nil, false
	}
	if detail.IMDBID == "" {
		return nil, true
	}
	located, err = s.locateTitle(ctx, detail.IMDBID, detail.Genres)
	if err != nil {
		return nil, false
	}
	return locate.Confirmed(located), !located.Partial
}

// shelfPeople resolves each subject to its person, as the globe prompt
// does, up to maxShelf.
func (s *Server) shelfPeople(ctx context.Context, entries []promptEntry) []model.Person {
	var people []model.Person
	for _, e := range entries {
		if len(people) == maxShelf || ctx.Err() != nil {
			break
		}
		found, err := s.tmdb.SearchPerson(ctx, e.query())
		if err != nil || len(found) == 0 {
			continue
		}
		person := found[0]
		person.Name = e.Name
		people = append(people, person)
	}
	return people
}

// shelfTitles resolves each subject to its title, as the title prompt does,
// and keeps those whose article confirms a surprise, up to maxShelf. It keeps
// none when fewer than floorShelfCards qualify. A place only Wikidata records
// may be the story's setting, which looks just like a surprise, so only the
// title's own article counts. It logs how many titles had stand-ins and
// which led with an article's place. settled is false when there were no
// subjects to check yet or a source failed on any title checked.
func (s *Server) shelfTitles(ctx context.Context, entries []promptEntry) (movies []model.Movie, settled bool) {
	settled = len(entries) > 0
	var found []model.Movie
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		results, err := s.tmdb.SearchMovie(ctx, e.query())
		if err != nil {
			settled = false
			continue
		}
		if len(results) > 0 {
			found = append(found, results[0])
		}
	}
	var checked, standIns int
	var led []string
	confirmed := func(ctx context.Context, m model.Movie) bool {
		checked++
		located, ok := s.shelfLocated(ctx, m)
		settled = settled && ok
		if located == nil {
			return false
		}
		if len(located.StandIns) > 0 {
			standIns++
		}
		if !articleSurprise(located) {
			return false
		}
		led = append(led, m.Title)
		return true
	}
	movies = flooredTitles(ctx, found, confirmed)
	s.log.Info("surprise titles checked", "subjects", len(entries), "found", len(found),
		"checked", checked, "with_stand_ins", standIns, "article_led", len(led), "led", led)
	return movies, settled
}

// articleSurprise reports whether the stand-in a title page leads with, the
// pair a shelf card linking there implies, was shot at a confirmed place the
// title's article names.
func articleSurprise(located *locate.Located) bool {
	return locate.ArticleLed(located)
}

// rotation returns the slot's subjects that passed the latest check, in the
// order a hash of now's day, the slot, and the name gives: the seed the
// daily prompt pick uses. Before the first check it returns nothing.
func (b *promptBoard) rotation(now time.Time, slot int) []promptEntry {
	day := b.day(now)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.passed == nil {
		return nil
	}
	type ranked struct {
		entry promptEntry
		rank  uint64
	}
	var out []ranked
	for _, e := range b.pools[slot] {
		if !b.passed[slot][e.Name] {
			continue
		}
		h := fnv.New64a()
		h.Write([]byte(day + "|" + strconv.Itoa(slot) + "|" + e.Name))
		out = append(out, ranked{entry: e, rank: h.Sum64()})
	}
	slices.SortFunc(out, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	entries := make([]promptEntry, len(out))
	for i, r := range out {
		entries[i] = r.entry
	}
	return entries
}
