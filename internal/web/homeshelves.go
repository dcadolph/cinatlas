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
	// surprise holds the day's titles shot somewhere other than where they
	// are set.
	surprise []model.Movie
	// day is the prompt day people and surprise were picked for.
	day string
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
// order, and are picked once per prompt day. A feed that fails keeps its
// shelf as it was.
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
	var surprise []model.Movie
	if !samePeople {
		people = s.shelfPeople(ctx, s.prompts.rotation(now, personSlot))
		surprise = s.shelfTitles(ctx, s.prompts.rotation(now, titleSlot))
	}
	if ctx.Err() != nil {
		return
	}

	s.shelves.mu.Lock()
	if trendingErr == nil {
		s.shelves.trending = trending
	}
	if nowErr == nil {
		s.shelves.nowPlaying = nowPlaying
	}
	if !samePeople && len(people) > 0 {
		s.shelves.people, s.shelves.surprise, s.shelves.day = people, surprise, day
	}
	s.shelves.mu.Unlock()
	s.log.Info("home shelves built", "trending", len(trending), "now_playing", len(nowPlaying),
		"people", len(people), "surprise", len(surprise), "took", time.Since(now).Round(time.Second))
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

// titleFloored reports whether a title's page meets the title floor.
func (s *Server) titleFloored(ctx context.Context, m model.Movie) bool {
	located, ok := s.shelfLocated(ctx, m)
	return ok && titleMeetsFloor(located)
}

// shelfLocated returns the places a title's page shows, pausing after the
// lookup so a build never bursts the sources it reads.
func (s *Server) shelfLocated(ctx context.Context, m model.Movie) (*locate.Located, bool) {
	defer func() {
		select {
		case <-ctx.Done():
		case <-time.After(shelfCheckPause):
		}
	}()
	detail, err := s.tmdb.Movie(ctx, m.TMDBID)
	if err != nil || detail.IMDBID == "" {
		return nil, false
	}
	located, err := s.locateTitle(ctx, detail.IMDBID, detail.Genres)
	return located, err == nil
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
// none when fewer than floorShelfCards qualify.
func (s *Server) shelfTitles(ctx context.Context, entries []promptEntry) []model.Movie {
	var movies []model.Movie
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		found, err := s.tmdb.SearchMovie(ctx, e.query())
		if err != nil || len(found) == 0 {
			continue
		}
		movies = append(movies, found[0])
	}
	return flooredTitles(ctx, movies, s.surpriseConfirmed)
}

// surpriseConfirmed reports whether a title's own article names a filming
// place that played somewhere else. A place only Wikidata records may be the
// story's setting, which looks just like a surprise.
func (s *Server) surpriseConfirmed(ctx context.Context, m model.Movie) bool {
	located, ok := s.shelfLocated(ctx, m)
	return ok && articleSurprise(located)
}

// articleSurprise reports whether located holds a stand-in shot at a place
// the title's article names.
func articleSurprise(located *locate.Located) bool {
	confirmed := locate.ArticleConfirmed(located)
	return confirmed != nil && len(confirmed.StandIns) > 0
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
