// Package locate merges place facts about a film from every source cinatlas
// knows: Wikidata for structured filming locations and settings, Wikipedia
// section mining for street-level depth, the film's Wikipedia "shot in"
// categories to fill cities the others miss, and production countries as the
// coarse fallback so a film is never left with nothing.
package locate

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/imdb"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/sameplace"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikidata"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

// maxLocations caps the merged filming list.
const maxLocations = 40

// findWorkers bounds concurrent TMDB lookups during place-search enrichment.
const findWorkers = 6

// Located holds the merged place facts for one film.
type Located struct {
	// Item is the title's Wikidata item id, empty when unknown.
	Item string
	// Filming lists where the film shot, resolved pins first.
	Filming []model.Location
	// SetIn lists where the story takes place.
	SetIn []model.Location
	// Partial reports that a Wikipedia source failed, so the places may be
	// missing some that a later lookup would find.
	Partial bool
	// Mixed reports that the title joins live action with animation.
	Mixed bool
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
	// Total counts every match after filtering, for paging.
	Total int
	// Counted is Total without the titles whose articles name other places
	// instead, the number a page gives for the place.
	Counted int
	// CountryOnly lists the matches after filtering whose only record is the
	// country itself, in order, on the first page. No other field counts them.
	CountryOnly []model.Movie
	// Confirmed counts the matches after filtering that nothing leaves in
	// doubt.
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
	// stored answers the places Wikipedia's categories record, from the copy
	// that ships with the program, nil for none.
	stored StoredPlaces
}

// CategorySource is the Source of a place a Wikipedia category records.
const CategorySource = "wikipedia category"

// StoredPlaces returns the places Wikipedia's categories record for an IMDB
// title id, without asking anyone.
type StoredPlaces func(imdbID string) []model.Location

// Option configures a Service.
type Option func(*Service)

// WithStoredPlaces adds the filming places stored answers.
func WithStoredPlaces(stored StoredPlaces) Option {
	return func(s *Service) { s.stored = stored }
}

// New returns a Service. It panics on nil dependencies, which are developer errors.
func New(resolver wikidata.Resolver, places wikidata.PlaceSearcher,
	doubles wikidata.DoublesFinder, sections wikipedia.SectionLocator,
	categories wikipedia.CategoryLocator, companies CompanyFinder, finder IMDBFinder, opts ...Option) *Service {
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
	s := &Service{resolver: resolver, places: places, doubles: doubles,
		sections: sections, categories: categories, companies: companies, finder: finder}
	for _, opt := range opts {
		opt(s)
	}
	return s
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
	markedLast(hits)
	hits, bare := splitCountryOnly(hits)
	if query.Offset == 0 {
		for _, hit := range bare {
			result.CountryOnly = append(result.CountryOnly, model.Movie{Title: hit.Title, Year: hit.Year, IMDBID: hit.IMDBID})
		}
	}
	result.Total = len(hits)
	for _, hit := range hits {
		if !hit.Unconfirmed {
			result.Confirmed++
		}
		if wikidata.Counts(hit.Why) {
			result.Counted++
		}
	}
	if query.Offset < 0 || query.Offset >= result.Total {
		return result, nil
	}
	twins := twinIDs(hits)
	hits = hits[query.Offset:min(result.Total, query.Offset+query.Limit)]

	result.Movies = Enrich(ctx, s.finder, hits)
	for i, hit := range hits {
		result.Movies[i].CategoryURL = s.categoryLink(hit)
		result.Movies[i].Twin = twins[hit.IMDBID]
	}
	return result, nil
}

// twinIDs returns the IMDB ids of the titles that share their name and year
// with another in the whole list, whichever pages the two fall on.
func twinIDs(hits []wikidata.Film) map[string]bool {
	type key struct {
		name string
		year int
	}
	first, twins := map[key]string{}, map[string]bool{}
	for _, hit := range hits {
		if hit.Year == 0 {
			continue
		}
		k := key{name: fold.Name(hit.Title), year: hit.Year}
		if other, ok := first[k]; !ok {
			first[k] = hit.IMDBID
		} else if other != hit.IMDBID {
			twins[other], twins[hit.IMDBID] = true, true
		}
	}
	return twins
}

// markedLast puts the titles only a category records at a place after the
// rest, and of those the ones whose articles name other places last, keeping
// the order within each.
func markedLast(hits []wikidata.Film) {
	rank := map[string]int{wikidata.DropCategory: 1, wikidata.DropElsewhere: 2}
	slices.SortStableFunc(hits, func(a, b wikidata.Film) int { return cmp.Compare(rank[a.Why], rank[b.Why]) })
}

// splitCountryOnly parts the titles whose only record at a country is the
// country itself from the rest, keeping the order within each.
func splitCountryOnly(hits []wikidata.Film) (rest, bare []wikidata.Film) {
	for _, hit := range hits {
		if hit.Why == wikidata.DropCountry {
			bare = append(bare, hit)
			continue
		}
		rest = append(rest, hit)
	}
	return rest, bare
}

// categoryLink returns the category that alone records a hit, or "" when more
// than a category does.
func (s *Service) categoryLink(hit wikidata.Film) string {
	if s.stored == nil || hit.Why != wikidata.DropCategory && hit.Why != wikidata.DropElsewhere {
		return ""
	}
	for _, loc := range s.stored(hit.IMDBID) {
		if loc.Item == hit.Item && loc.CategoryOnly {
			return loc.SourceURL
		}
	}
	return ""
}

// Enrich returns the titles behind hits, in order, with their images and ids
// from finder. A title it does not know keeps the facts of its hit.
func Enrich(ctx context.Context, finder IMDBFinder, hits []wikidata.Film) []model.Movie {
	log := logutil.FromContext(ctx)
	movies := make([]model.Movie, len(hits))
	sem := make(chan struct{}, findWorkers)
	var wg sync.WaitGroup
	for i, hit := range hits {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			movies[i] = hitMovie(hit, false)
			continue
		}
		wg.Add(1)
		go func(at int, hit wikidata.Film) {
			defer wg.Done()
			defer func() { <-sem }()
			movies[at] = enrichHit(ctx, finder, log, hit)
		}(i, hit)
	}
	wg.Wait()
	return movies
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
// Wikidata facts when TMDB does not know the film or could not be asked.
func enrichHit(ctx context.Context, finder IMDBFinder, log *slog.Logger, hit wikidata.Film) model.Movie {
	movie, err := finder.FindByIMDB(ctx, hit.IMDBID)
	if err != nil || movie == nil {
		if err != nil {
			log.Debug("tmdb find failed", "imdbId", hit.IMDBID, "err", err)
		}
		return hitMovie(hit, err == nil || errors.Is(err, tmdb.ErrNotFound))
	}
	if movie.Year == 0 {
		movie.Year = hit.Year
	}
	return *movie
}

// hitMovie returns the title as Wikidata records it. Unlisted says TMDB
// answered that it has none.
func hitMovie(hit wikidata.Film, unlisted bool) model.Movie {
	return model.Movie{
		Title:    hit.Title,
		Year:     hit.Year,
		IMDBID:   hit.IMDBID,
		IMDBURL:  imdb.TitleURL(hit.IMDBID),
		Unlisted: unlisted,
	}
}

// Locate merges every source for one film. Wikipedia is best effort: a
// failure there is logged and never blocks the structured answer. Production
// countries stand in only when no source names a place.
func (s *Service) Locate(ctx context.Context, imdbID string) (*Located, error) {
	facts, err := s.resolver.Resolve(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	merged := onePlace(facts.Filming)
	partial := false
	var stored []model.Location
	if s.stored != nil {
		stored = onePlace(s.stored(imdbID))
	}
	if facts.ArticleTitle != "" {
		log := logutil.FromContext(ctx)
		var filming *wikipedia.Filming
		var shot []model.Location
		var minedErr, shotErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			filming, minedErr = s.sections.FilmingLocations(ctx, facts.ArticleTitle)
		}()
		go func() {
			defer wg.Done()
			shot, shotErr = s.categories.ShotIn(ctx, facts.ArticleTitle)
		}()
		wg.Wait()
		partial = minedErr != nil || shotErr != nil
		if minedErr != nil {
			log.Error("wikipedia mining failed", "article", facts.ArticleTitle, "err", minedErr)
		} else if filming != nil {
			merged = mergeLocations(merged, onePlace(s.dropCompanies(ctx, filming.Places)))
		}
		merged = addStored(merged, stored)
		if shotErr != nil {
			log.Error("wikipedia categories failed", "article", facts.ArticleTitle, "err", shotErr)
		} else {
			merged = addShotIn(merged, shot)
		}
		merged = markArticle(merged, filming)
	} else {
		merged = addStored(merged, stored)
	}
	if len(merged) == 0 {
		merged = facts.Countries
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Resolved && !merged[j].Resolved })
	if len(merged) > maxLocations {
		merged = merged[:maxLocations]
	}
	return &Located{Item: facts.Item, Filming: merged, SetIn: onePlace(facts.SetIn), Partial: partial, Mixed: facts.Mixed}, nil
}

// markArticle returns locs, each with where the filming section first puts the
// shoot there, or as backed by two sources when it only speaks of it.
func markArticle(locs []model.Location, filming *wikipedia.Filming) []model.Location {
	out := slices.Clone(locs)
	for i, l := range out {
		if l.Article == 0 {
			out[i].Article = filming.At(l.Name, l.Also)
			// Its own article is no second source for a category it is in.
			out[i].Seconded = l.Seconded || l.Source != CategorySource && filming.Speaks(l.Name, l.Also)
		}
	}
	return out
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

// addStored folds the places Wikipedia's categories record into the known
// places. One already listed gets a link to its category as well, and the rest
// join as addShotIn has it.
func addStored(known, stored []model.Location) []model.Location {
	if len(stored) == 0 {
		return known
	}
	known = slices.Clone(known)
	// A place in doubt must not keep out one near it that is not.
	stored = slices.Clone(stored)
	slices.SortStableFunc(stored, func(a, b model.Location) int {
		return cmp.Compare(btoi(a.CategoryOnly), btoi(b.CategoryOnly))
	})
	var fresh []model.Location
	for _, loc := range stored {
		at := slices.IndexFunc(known, func(k model.Location) bool {
			return k.Item != "" && k.Item == loc.Item || locationKey(k.Name) == locationKey(loc.Name)
		})
		switch {
		case at < 0:
			fresh = append(fresh, loc)
		case known[at].Resolved:
			known[at].CategoryURL, known[at].Also = loc.SourceURL, loc.Also
			// A category its article does not back adds nothing.
			known[at].Seconded = known[at].Seconded || !loc.CategoryOnly
			if loc.Also != "" {
				// The article may link the place by the other name.
				known[at].Name = loc.Name
			}
		default:
			loc.Article, loc.Seconded = known[at].Article, !loc.CategoryOnly
			known[at] = loc
		}
	}
	return addShotIn(known, fresh)
}

// onePlace returns locs with each second record of one place given as the
// record that stays, and listed once. A private home is given as its town, and
// a street address nobody has checked as the town it ends in, or not at all.
func onePlace(locs []model.Location) []model.Location {
	out := make([]model.Location, 0, len(locs))
	for _, loc := range locs {
		if p, ok := sameplace.Find(loc.Item); ok {
			stays := model.ResolvedLocation(p.Name, loc.Source, p.Lat, p.Lon)
			stays.Article, stays.Seconded = loc.Article, loc.Seconded
			stays.Item, stays.SourceURL, stays.CategoryURL, stays.CategoryOnly = p.Stays, loc.SourceURL, loc.CategoryURL, loc.CategoryOnly
			loc = stays
		} else if sameplace.HomeAddress(loc.Item, loc.Name) || sameplace.HomeAddress(loc.Item, loc.Also) {
			name := sameplace.Around(loc.Name)
			if name == "" {
				continue
			}
			around := model.UnresolvedLocation(name, loc.Source)
			around.Article, around.Seconded = loc.Article, loc.Seconded
			around.SourceURL, around.CategoryURL, around.CategoryOnly = loc.SourceURL, loc.CategoryURL, loc.CategoryOnly
			loc = around
			if slices.ContainsFunc(out, func(o model.Location) bool { return locationKey(o.Name) == locationKey(name) }) {
				continue
			}
		}
		at := slices.IndexFunc(out, func(o model.Location) bool { return o.Item != "" && o.Item == loc.Item })
		switch {
		case at < 0:
			out = append(out, loc)
		case out[at].CategoryOnly && !loc.CategoryOnly:
			out[at] = loc
		}
	}
	return out
}

// btoi returns one for true and zero for false.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// addShotIn folds the places a film's categories say it shot in into the
// known places. Categories name whole cities, states, and countries, so they
// only fill gaps: a city joins when no known place lies within shotInNearKM
// of it, and a wide place joins only while no known place is a spot. A spot only a
// category records keeps out no wide place with better grounds. A name
// already known is never added twice, and loses its doubt when shot names it
// without one. One another source gave is then recorded by two.
func addShotIn(known, shot []model.Location) []model.Location {
	names := make(map[string]bool, len(known)+len(shot))
	sure := make(map[string]bool, len(shot))
	for _, loc := range shot {
		sure[locationKey(loc.Name)] = sure[locationKey(loc.Name)] || !loc.CategoryOnly
	}
	known = slices.Clone(known)
	for i, loc := range known {
		names[locationKey(loc.Name)] = true
		known[i].CategoryOnly = loc.CategoryOnly && !sure[locationKey(loc.Name)]
		if sure[locationKey(loc.Name)] && loc.Source != CategorySource {
			known[i].Seconded = true
		}
	}
	for _, loc := range shot {
		if loc.Wide || names[locationKey(loc.Name)] || nearKnown(known, loc) {
			continue
		}
		names[locationKey(loc.Name)] = true
		known = append(known, loc)
	}
	spot, sureSpot := hasSpot(known)
	for _, loc := range shot {
		if !loc.Wide || names[locationKey(loc.Name)] || sureSpot || spot && loc.CategoryOnly {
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
// county, and whether more than a category records one that is.
func hasSpot(locs []model.Location) (spot, sure bool) {
	for _, loc := range locs {
		if loc.Resolved && !loc.Wide {
			spot = true
			sure = sure || !loc.CategoryOnly
		}
	}
	return spot, sure
}

// mergeLocations folds mined places into the base list. A mined place with
// the same name or Wikidata item upgrades an unresolved base entry with
// coordinates; new places append after the base list.
func mergeLocations(base, mined []model.Location) []model.Location {
	index := make(map[string]int, len(base))
	items := make(map[string]int, len(base))
	note := func(i int, loc model.Location) {
		index[locationKey(loc.Name)] = i
		if loc.Item != "" {
			items[loc.Item] = i
		}
	}
	for i, loc := range base {
		note(i, loc)
	}
	for _, loc := range mined {
		at, ok := index[locationKey(loc.Name)]
		if !ok {
			at, ok = items[loc.Item]
		}
		if ok {
			if !base[at].Resolved && loc.Resolved {
				base[at] = loc
			}
			base[at].Article = loc.Article
			continue
		}
		note(len(base), loc)
		base = append(base, loc)
	}
	return base
}

// locationKey normalizes a place name for dedupe.
func locationKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// ArticleConfirmed returns located with only the filming places the title's
// Wikipedia article confirms. An animated title keeps those: a real place its article names was shot.
func ArticleConfirmed(located *Located) *Located {
	if located == nil {
		return nil
	}
	out := *located
	out.Filming = nil
	for _, loc := range located.Filming {
		if loc.Source == "wikipedia" {
			out.Filming = append(out.Filming, loc)
		}
	}
	return &out
}

// MarkCountryOnly returns a copy of located with Wikidata's filming places
// among items marked as nothing but a country, and wide, so no map pins one
// Wikidata does not class as a country, such as Hong Kong. It returns located
// itself when none is.
func MarkCountryOnly(located *Located, items []string) *Located {
	bare := func(l model.Location) bool {
		return l.Source == "wikidata" && l.Item != "" && slices.Contains(items, l.Item)
	}
	if located == nil || !slices.ContainsFunc(located.Filming, bare) {
		return located
	}
	out := *located
	out.Filming = slices.Clone(located.Filming)
	for i, l := range out.Filming {
		if bare(l) {
			out.Filming[i].CountryOnly, out.Filming[i].Wide = true, true
		}
	}
	return &out
}

// Confirmed returns a copy of located without its unconfirmed filming places
// or those only a category or a bare country record gives, for what the site
// shows unasked. It returns located itself when it has none.
func Confirmed(located *Located) *Located {
	marked := func(l model.Location) bool { return l.CategoryOnly || l.CountryOnly }
	if located != nil && slices.ContainsFunc(located.Filming, marked) {
		out := *located
		out.Filming = slices.DeleteFunc(slices.Clone(located.Filming), marked)
		located = &out
	}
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
// left out taken away, matched by name.
// A place left out as only the story's setting moves to the settings when
// they do not already name it. It returns located itself when nothing is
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
		if reason == wikidata.DropSet && !set[key] {
			set[key] = true
			out.SetIn = append(out.SetIn, loc)
		}
	}
	return &out
}
