// Package locate merges place facts about a film from every source cinatlas
// knows: Wikidata for structured filming locations and settings, Wikipedia
// section mining for street-level depth, the film's Wikipedia "shot in"
// categories to fill cities the others miss, and production countries as the
// coarse fallback so a film is never left with nothing.
package locate

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/imdb"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

// maxLocations caps the merged filming list.
const maxLocations = 40

// findWorkers bounds concurrent TMDB lookups during place-search enrichment.
const findWorkers = 6

// Located holds the merged place facts for one film.
type Located struct {
	// Filming lists where the film shot, resolved pins first.
	Filming []model.Location
	// SetIn lists where the story takes place.
	SetIn []model.Location
	// StandIns lists the filming places that played a different place in the story.
	StandIns []model.StandIn
	// Partial reports that a Wikipedia source failed, so the places may be
	// missing some that a later lookup would find.
	Partial bool
	// Unconfirmed names the filming places no source confirms the title was
	// shot at rather than only set in. The title's page lists them, and
	// nothing shown unasked counts them.
	Unconfirmed []string
}

// Locator answers merged place facts for an IMDB title id.
type Locator interface {
	Locate(ctx context.Context, imdbID string) (*Located, error)
}

// LocatorFunc adapts a function to the Locator interface.
type LocatorFunc func(ctx context.Context, imdbID string) (*Located, error)

// Locate calls the underlying function.
func (f LocatorFunc) Locate(ctx context.Context, imdbID string) (*Located, error) {
	return f(ctx, imdbID)
}

// Sort orders for place results.
const (
	// SortFame orders by fame, the default.
	SortFame = "fame"
	// SortAZ orders by title.
	SortAZ = "az"
	// SortNew orders newest release first.
	SortNew = "new"
	// SortOld orders oldest release first.
	SortOld = "old"
)

// AtQuery shapes one page of a place lookup.
type AtQuery struct {
	// Offset is how many matches to skip.
	Offset int
	// Limit caps the returned page.
	Limit int
	// Sort picks the ordering, SortFame when empty.
	Sort string
	// Decade keeps only releases in one decade when non-zero, such as 1990.
	Decade int
}

// AtResult is one page of a place lookup plus its facets.
type AtResult struct {
	// Movies is the requested page, enriched through TMDB.
	Movies []model.Movie
	// Total counts every match after filtering.
	Total int
	// Confirmed counts the matches after filtering that a source confirms
	// were shot at the place rather than only set there.
	Confirmed int
	// Decades lists the release decades present across all matches, newest
	// first, for building filters.
	Decades []int
}

// Atlas answers both directions: film to places, and place to films.
type Atlas interface {
	Locator
	At(ctx context.Context, place string, query AtQuery) (*AtResult, error)
	Doubles(ctx context.Context, place string, reverse bool) ([]wikidata.Stand, error)
	Picture(ctx context.Context, place string) (*wikidata.Picture, error)
}

// IMDBFinder resolves an IMDB title id to a movie with images and ids.
type IMDBFinder interface {
	FindByIMDB(ctx context.Context, imdbID string) (*model.Movie, error)
}

// CompanyFinder reports which Wikidata items are companies rather than
// places, such as an effects house a filming section links.
type CompanyFinder interface {
	Companies(ctx context.Context, items []string) (map[string]bool, error)
}

// CompanyFinderFunc adapts a function to the CompanyFinder interface.
type CompanyFinderFunc func(ctx context.Context, items []string) (map[string]bool, error)

// Companies calls the underlying function.
func (f CompanyFinderFunc) Companies(ctx context.Context, items []string) (map[string]bool, error) {
	return f(ctx, items)
}

// Service merges Wikidata, Wikipedia, and TMDB place facts.
type Service struct {
	// resolver answers the structured Wikidata facts.
	resolver wikidata.Resolver
	// places reverse-searches films by place name.
	places wikidata.PlaceSearcher
	// sections mines the Wikipedia filming section.
	sections wikipedia.SectionLocator
	// categories reads the places a film's Wikipedia categories say it shot in.
	categories wikipedia.CategoryLocator
	// companies tells which mined links are companies, not places.
	companies CompanyFinder
	// finder enriches reverse hits with posters and TMDB ids.
	finder IMDBFinder
	// doubles answers which places have stood in for which on screen.
	doubles wikidata.DoublesFinder
}

// New returns a Service. It panics on nil dependencies, which are developer errors.
func New(resolver wikidata.Resolver, places wikidata.PlaceSearcher,
	doubles wikidata.DoublesFinder, sections wikipedia.SectionLocator,
	categories wikipedia.CategoryLocator, companies CompanyFinder, finder IMDBFinder) *Service {
	if resolver == nil {
		panic("locate.New: wikidata resolver required")
	}
	if places == nil {
		panic("locate.New: wikidata place searcher required")
	}
	if doubles == nil {
		panic("locate.New: wikidata doubles finder required")
	}
	if sections == nil {
		panic("locate.New: wikipedia section locator required")
	}
	if categories == nil {
		panic("locate.New: wikipedia category locator required")
	}
	if companies == nil {
		panic("locate.New: company finder required")
	}
	if finder == nil {
		panic("locate.New: imdb finder required")
	}
	return &Service{resolver: resolver, places: places, doubles: doubles,
		sections: sections, categories: categories, companies: companies, finder: finder}
}

// Doubles reports the places the named place has stood in for on screen, or
// with reverse set, the places that have stood in for it. It passes straight
// through to Wikidata, which already holds both sides of the comparison.
func (s *Service) Doubles(ctx context.Context, place string, reverse bool) ([]wikidata.Stand, error) {
	return s.doubles.Doubles(ctx, place, reverse)
}

// At returns one page of movies filmed at the named place, plus totals and
// decade facets. Only the requested page is enriched through TMDB, so deep
// pages stay as cheap as the first.
func (s *Service) At(ctx context.Context, place string, query AtQuery) (*AtResult, error) {
	hits, err := s.places.FilmsAt(ctx, place)
	if err != nil {
		return nil, err
	}
	result := &AtResult{Decades: decades(hits)}
	if query.Decade != 0 {
		kept := hits[:0]
		for _, hit := range hits {
			if hit.Year >= query.Decade && hit.Year < query.Decade+10 {
				kept = append(kept, hit)
			}
		}
		hits = kept
	}
	sortHits(hits, query.Sort)
	result.Total = len(hits)
	for _, hit := range hits {
		if !hit.Unconfirmed {
			result.Confirmed++
		}
	}
	if query.Offset >= result.Total {
		return result, nil
	}
	hits = hits[query.Offset:min(result.Total, query.Offset+query.Limit)]

	log := logutil.FromContext(ctx)
	movies := make([]model.Movie, len(hits))
	sem := make(chan struct{}, findWorkers)
	var wg sync.WaitGroup
	for i, hit := range hits {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		wg.Add(1)
		go func(at int, hit wikidata.Film) {
			defer wg.Done()
			defer func() { <-sem }()
			movies[at] = enrichHit(ctx, s.finder, log, hit)
		}(i, hit)
	}
	wg.Wait()
	result.Movies = movies
	return result, nil
}

// Picture returns a photo for the named place when the place source can find
// one, or nil.
func (s *Service) Picture(ctx context.Context, place string) (*wikidata.Picture, error) {
	pictures, ok := s.places.(wikidata.PlacePicturer)
	if !ok {
		return nil, nil
	}
	return pictures.Picture(ctx, place)
}

// sortHits orders hits in place. Fame keeps the source order; unknown years
// always sink to the end of date sorts.
func sortHits(hits []wikidata.Film, order string) {
	switch order {
	case SortAZ:
		sort.SliceStable(hits, func(i, j int) bool {
			return strings.ToLower(hits[i].Title) < strings.ToLower(hits[j].Title)
		})
	case SortNew:
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].Year > hits[j].Year })
	case SortOld:
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].Year == 0 || hits[j].Year == 0 {
				return hits[j].Year == 0 && hits[i].Year != 0
			}
			return hits[i].Year < hits[j].Year
		})
	}
}

// decades lists the release decades present, newest first.
func decades(hits []wikidata.Film) []int {
	seen := map[int]bool{}
	for _, hit := range hits {
		if hit.Year > 0 {
			seen[hit.Year/10*10] = true
		}
	}
	out := make([]int, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// enrichHit upgrades one reverse hit through TMDB, falling back to the
// Wikidata facts when TMDB does not know the film.
func enrichHit(ctx context.Context, finder IMDBFinder, log *slog.Logger, hit wikidata.Film) model.Movie {
	movie, err := finder.FindByIMDB(ctx, hit.IMDBID)
	if err != nil || movie == nil {
		if err != nil {
			log.Debug("tmdb find failed", "imdbId", hit.IMDBID, "err", err)
		}
		return model.Movie{
			Title:   hit.Title,
			Year:    hit.Year,
			IMDBID:  hit.IMDBID,
			IMDBURL: imdb.TitleURL(hit.IMDBID),
		}
	}
	if movie.Year == 0 {
		movie.Year = hit.Year
	}
	return *movie
}

// Locate merges every source for one film. Wikipedia is best effort: a
// failure there is logged and never blocks the structured answer. Production
// countries stand in only when no source names a place.
func (s *Service) Locate(ctx context.Context, imdbID string) (*Located, error) {
	facts, err := s.resolver.Resolve(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	merged := facts.Filming
	partial := false
	if facts.ArticleTitle != "" {
		log := logutil.FromContext(ctx)
		var mined, shot []model.Location
		var minedErr, shotErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			mined, minedErr = s.sections.FilmingLocations(ctx, facts.ArticleTitle)
		}()
		go func() {
			defer wg.Done()
			shot, shotErr = s.categories.ShotIn(ctx, facts.ArticleTitle)
		}()
		wg.Wait()
		partial = minedErr != nil || shotErr != nil
		if minedErr != nil {
			log.Error("wikipedia mining failed", "article", facts.ArticleTitle, "err", minedErr)
		} else {
			merged = mergeLocations(merged, s.dropCompanies(ctx, mined))
		}
		if shotErr != nil {
			log.Error("wikipedia categories failed", "article", facts.ArticleTitle, "err", shotErr)
		} else {
			merged = addShotIn(merged, shot)
		}
	}
	if len(merged) == 0 {
		merged = facts.Countries
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Resolved && !merged[j].Resolved })
	if len(merged) > maxLocations {
		merged = merged[:maxLocations]
	}
	return &Located{Filming: merged, SetIn: facts.SetIn, StandIns: facts.StandIns, Partial: partial}, nil
}

// dropCompanies removes the mined links Wikidata records as companies, such
// as an effects house named in a filming section, or as people, police
// forces, or football clubs. When the check fails the
// links are kept, since most mined links are places.
func (s *Service) dropCompanies(ctx context.Context, mined []model.Location) []model.Location {
	items := make([]string, 0, len(mined))
	for _, loc := range mined {
		if loc.Item != "" {
			items = append(items, loc.Item)
		}
	}
	if len(items) == 0 {
		return mined
	}
	companies, err := s.companies.Companies(ctx, items)
	if err != nil {
		logutil.FromContext(ctx).Error("company check failed", "err", err)
		return mined
	}
	kept := make([]model.Location, 0, len(mined))
	for _, loc := range mined {
		if !companies[loc.Item] {
			kept = append(kept, loc)
		}
	}
	return kept
}

// shotInNearKM is how close a known place must be for a category's place to
// add nothing, so a film pinned at Griffith Observatory gets no second pin in
// the middle of Los Angeles.
const shotInNearKM = 40

// addShotIn folds the places a film's categories say it shot in into the
// known places. Categories name whole cities, states, and countries, so they
// only fill gaps: a city joins when no known place lies within shotInNearKM
// of it, and a wide place joins only while no known place is a spot. A name
// already known is never added twice.
func addShotIn(known, shot []model.Location) []model.Location {
	names := make(map[string]bool, len(known)+len(shot))
	for _, loc := range known {
		names[locationKey(loc.Name)] = true
	}
	for _, loc := range shot {
		if loc.Wide || names[locationKey(loc.Name)] || nearKnown(known, loc) {
			continue
		}
		names[locationKey(loc.Name)] = true
		known = append(known, loc)
	}
	if hasSpot(known) {
		return known
	}
	for _, loc := range shot {
		if !loc.Wide || names[locationKey(loc.Name)] {
			continue
		}
		names[locationKey(loc.Name)] = true
		known = append(known, loc)
	}
	return known
}

// nearKnown reports whether a resolved known place lies within shotInNearKM
// of loc.
func nearKnown(known []model.Location, loc model.Location) bool {
	for _, k := range known {
		if k.Resolved && model.DistanceKM(k.Latitude, k.Longitude, loc.Latitude, loc.Longitude) <= shotInNearKM {
			return true
		}
	}
	return false
}

// hasSpot reports whether any place in locs is resolved and smaller than a
// county.
func hasSpot(locs []model.Location) bool {
	for _, loc := range locs {
		if loc.Resolved && !loc.Wide {
			return true
		}
	}
	return false
}

// mergeLocations folds mined places into the base list. A mined place with
// the same name upgrades an unresolved base entry with coordinates; new names
// append after the base list.
func mergeLocations(base, mined []model.Location) []model.Location {
	index := make(map[string]int, len(base))
	for i, loc := range base {
		index[locationKey(loc.Name)] = i
	}
	for _, loc := range mined {
		key := locationKey(loc.Name)
		if at, ok := index[key]; ok {
			if !base[at].Resolved && loc.Resolved {
				base[at] = loc
			}
			continue
		}
		index[key] = len(base)
		base = append(base, loc)
	}
	return base
}

// locationKey normalizes a place name for dedupe.
func locationKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// ArticleConfirmed returns located with only the filming places the title's
// Wikipedia article confirms, and the stand-ins shot at one of them. An
// animated title keeps those: a real place its article names was shot.
func ArticleConfirmed(located *Located) *Located {
	if located == nil {
		return nil
	}
	out := *located
	out.Filming = nil
	kept := map[string]bool{}
	for _, loc := range located.Filming {
		if loc.Source == "wikipedia" {
			out.Filming = append(out.Filming, loc)
			kept[locationKey(loc.Name)] = true
		}
	}
	out.StandIns = nil
	for _, st := range located.StandIns {
		if kept[locationKey(st.Shot.Name)] {
			out.StandIns = append(out.StandIns, st)
		}
	}
	return &out
}

// Stand-in evidence ranks, best first, for the order a title page lists its
// stand-ins in.
const (
	// standInArticle is a stand-in shot at a confirmed place the title's
	// article names.
	standInArticle = iota
	// standInRecorded is a stand-in shot at a confirmed place only another
	// source records.
	standInRecorded
	// standInUnsure is a stand-in shot at an unconfirmed place.
	standInUnsure
)

// standInRank returns a function giving each of located's stand-ins its
// evidence rank.
func standInRank(located *Located) func(model.StandIn) int {
	article := map[string]bool{}
	for _, loc := range located.Filming {
		if loc.Source == "wikipedia" {
			article[locationKey(loc.Name)] = true
		}
	}
	unsure := make(map[string]bool, len(located.Unconfirmed))
	for _, name := range located.Unconfirmed {
		unsure[locationKey(name)] = true
	}
	return func(st model.StandIn) int {
		key := locationKey(st.Shot.Name)
		switch {
		case unsure[key]:
			return standInUnsure
		case article[key]:
			return standInArticle
		default:
			return standInRecorded
		}
	}
}

// EvidenceFirst returns a copy of located with its stand-ins ordered by
// evidence: those shot at a confirmed place the title's article names, then
// those shot at another confirmed place, then those shot at an unconfirmed
// one. Each group keeps its order. A title page leads with the first, so it
// is the pair a link to the page implies.
func EvidenceFirst(located *Located) *Located {
	if located == nil || len(located.StandIns) < 2 {
		return located
	}
	rank := standInRank(located)
	out := *located
	out.StandIns = slices.Clone(located.StandIns)
	slices.SortStableFunc(out.StandIns, func(a, b model.StandIn) int {
		return cmp.Compare(rank(a), rank(b))
	})
	return &out
}

// ArticleLed reports whether the stand-in located's title page leads with
// was shot at a confirmed place the title's article names.
func ArticleLed(located *Located) bool {
	led := EvidenceFirst(located)
	if led == nil || len(led.StandIns) == 0 {
		return false
	}
	return standInRank(led)(led.StandIns[0]) == standInArticle
}

// Confirmed returns a copy of located without its unconfirmed filming places
// and any stand-in shot at one, for what the site shows unasked. It returns
// located itself when none is unconfirmed.
func Confirmed(located *Located) *Located {
	if located == nil || len(located.Unconfirmed) == 0 {
		return located
	}
	drops := make([]wikidata.Dropped, len(located.Unconfirmed))
	for i, name := range located.Unconfirmed {
		drops[i] = wikidata.Dropped{Label: name, Why: wikidata.DropSet}
	}
	out := WithoutDropped(located, drops)
	out.Unconfirmed = nil
	return out
}

// WithoutDropped returns a copy of located with the filming places the atlas
// left out taken away, matched by name, along with any stand-in shot at one.
// A place left out as only the story's setting, or as a setting its article
// says was shot elsewhere, moves to the settings when they do not already
// name it. It returns located itself when nothing is
// dropped.
func WithoutDropped(located *Located, drops []wikidata.Dropped) *Located {
	if located == nil || len(drops) == 0 {
		return located
	}
	why := make(map[string]string, len(drops))
	for _, d := range drops {
		why[locationKey(d.Label)] = d.Why
	}
	out := *located
	out.Filming = nil
	out.SetIn = append([]model.Location(nil), located.SetIn...)
	set := make(map[string]bool, len(located.SetIn))
	for _, loc := range located.SetIn {
		set[locationKey(loc.Name)] = true
	}
	for _, loc := range located.Filming {
		key := locationKey(loc.Name)
		reason, ok := why[key]
		if !ok {
			out.Filming = append(out.Filming, loc)
			continue
		}
		if (reason == wikidata.DropSet || reason == wikidata.DropContrast) && !set[key] {
			set[key] = true
			out.SetIn = append(out.SetIn, loc)
		}
	}
	out.StandIns = nil
	for _, st := range located.StandIns {
		if _, ok := why[locationKey(st.Shot.Name)]; !ok {
			out.StandIns = append(out.StandIns, st)
		}
	}
	return &out
}
