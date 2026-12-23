// Package gather builds the stand-in data the site reads. It lists every
// title filmed in one place and set in another, reads each title's article
// for words that say the one place played the other, and leaves out pairs the
// story itself explains. What it finds is for a person to read: only pairs on
// the hand-read list reach the data. Every stage keeps its answers in a work folder, so a
// stopped run picks up where it left off, and an empty folder starts afresh.
package gather

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikidata"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

// TitleFinder returns the title with an IMDB id, its overview and votes
// included, or tmdb.ErrNotFound when TMDB does not know it.
type TitleFinder interface {
	FindTitle(ctx context.Context, imdbID string) (*model.Movie, error)
}

// TitleFinderFunc adapts a function to the TitleFinder interface.
type TitleFinderFunc func(ctx context.Context, imdbID string) (*model.Movie, error)

// FindTitle calls the underlying function.
func (f TitleFinderFunc) FindTitle(ctx context.Context, imdbID string) (*model.Movie, error) {
	return f(ctx, imdbID)
}

// Hand is a stand-in read by hand. It needs no proof and nothing vetoes it.
type Hand struct {
	// IMDBID is the title's IMDB id.
	IMDBID string
	// Shot is the filming place's item id.
	Shot string
	// Story is the item id of the place it played.
	Story string
	// StoryName is the name to show for the story place, empty for its own.
	StoryName string
	// Article links the article that shows it.
	Article string
	// Leads marks a pair that may sum the title up.
	Leads bool
}

// Config says where a run works and what it knows beforehand.
type Config struct {
	// Dir is the work folder.
	Dir string
	// Offline keeps the run to the pairs, places, and articles already in the
	// work folder. Titles are still looked up.
	Offline bool
	// Titles looks titles up on TMDB.
	Titles TitleFinder
	// Hand lists the stand-ins read by hand.
	Hand []Hand
	// Wrong lists titles that were not shot at a place they are recorded at.
	Wrong []wikidata.WrongPair
	// Progress receives a line for every step.
	Progress func(string)
}

// Outcome says what became of a pair whose article matched.
type Outcome string

const (
	// Found marks a pair the reader found and nobody has read yet. It stays
	// out of the data.
	Found Outcome = "found"
	// ByHand marks a pair on the hand-read list, the only kind in the data.
	ByHand Outcome = "hand"
	// InPlot marks a pair left out because the plot names the filming place.
	InPlot Outcome = "plot"
	// InOverview marks a pair left out because the TMDB overview names the
	// filming place.
	InOverview Outcome = "overview"
	// Wider marks a pair left out because the title proves a more specific one.
	Wider Outcome = "wider"
	// NoTitle marks a pair left out because TMDB does not know the title.
	NoTitle Outcome = "no title"
)

// Reading is one matched pair and what became of it, for a person to check.
type Reading struct {
	// IMDBID is the title's IMDB id.
	IMDBID string
	// Article is the title of the article, or its link for a pair read by hand.
	Article string
	// Shot is the filming place's name.
	Shot string
	// Story is the story place's name.
	Story string
	// Outcome is what became of the pair.
	Outcome Outcome
	// Words are the words of the article that match.
	Words string
}

// Result is what a run found.
type Result struct {
	// Data is the stand-in file's content.
	Data standins.Data
	// Readings lists every matched pair, by title.
	Readings []Reading
	// Titles counts the titles that could hold a stand-in.
	Titles int
	// Read counts those whose article was read.
	Read int
}

// gatherer runs the stages.
type gatherer struct {
	Config
	// source sends the requests.
	source *wikibulk.Source
}

// match is one pair on its way through the checks.
type match struct {
	candidate
	// title is the title it belongs to.
	title title
	// words are the article's words that prove it.
	words string
	// outcome is what became of it.
	outcome Outcome
	// link is the article's address.
	link string
}

// Run gathers the stand-ins and returns them with every reading.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	return newGatherer(cfg).run(ctx)
}

// newGatherer returns a gatherer that talks to Wikimedia. It panics without a
// title finder.
func newGatherer(cfg Config) *gatherer {
	if cfg.Titles == nil {
		panic("gather: Run: title finder required")
	}
	if cfg.Progress == nil {
		cfg.Progress = func(string) {}
	}
	return &gatherer{Config: cfg, source: wikibulk.New(cfg.Progress)}
}

// run takes the pairs through every stage.
func (g *gatherer) run(ctx context.Context) (*Result, error) {
	all, err := g.loadPairs(ctx)
	if err != nil {
		return nil, err
	}
	var items []string
	for _, t := range all {
		items = slices.Concat(items, t.shots, t.sets)
	}
	for _, h := range g.Hand {
		items = append(items, h.Shot, h.Story)
	}
	places, err := g.loadPlaces(ctx, items)
	if err != nil {
		return nil, err
	}
	result := &Result{}
	jobs := map[string][]job{}
	for _, t := range all {
		if pairs := places.candidates(t); len(pairs) > 0 {
			result.Titles++
			jobs[t.article] = append(jobs[t.article], job{title: t, pairs: pairs})
		}
	}
	matches, read, err := g.prove(ctx, places, jobs)
	if err != nil {
		return nil, err
	}
	result.Read = read
	matches = g.withHand(matches)
	movies, err := g.lookUp(ctx, places, matches)
	if err != nil {
		return nil, err
	}
	places.markWider(matches)
	if result.Data, err = g.data(ctx, places, matches, movies); err != nil {
		return nil, err
	}
	for _, m := range matches {
		result.Readings = append(result.Readings, Reading{
			IMDBID: m.title.imdbID, Article: m.title.article, Shot: places.name(m.shot),
			Story: places.name(m.story), Outcome: m.outcome, Words: m.words,
		})
	}
	return result, nil
}

// withHand returns the matches with the hand-read pairs in place of the same
// ones found by reading, ordered by title and places.
func (g *gatherer) withHand(matches []match) []match {
	for _, h := range g.Hand {
		var words string
		matches = slices.DeleteFunc(matches, func(m match) bool {
			same := m.title.imdbID == h.IMDBID && m.shot == h.Shot && m.story == h.Story
			if same {
				words = m.words
			}
			return same
		})
		matches = append(matches, match{
			candidate: candidate{shot: h.Shot, story: h.Story}, outcome: ByHand, link: h.Article, words: words,
			title: title{imdbID: h.IMDBID, article: h.Article},
		})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.title.imdbID != b.title.imdbID {
			return a.title.imdbID < b.title.imdbID
		}
		if a.shot != b.shot {
			return a.shot < b.shot
		}
		return a.story < b.story
	})
	return matches
}

// lookUp finds the title of every match still standing, and turns away the
// matches whose overview names the filming place.
func (g *gatherer) lookUp(ctx context.Context, places atlas, matches []match) (map[string]*model.Movie, error) {
	movies := map[string]*model.Movie{}
	inside := places.insideNames()
	for i := range matches {
		m := &matches[i]
		if m.outcome != Found && m.outcome != ByHand {
			continue
		}
		id := m.title.imdbID
		movie, asked := movies[id]
		if !asked {
			var err error
			movie, err = g.Titles.FindTitle(ctx, id)
			if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
				return nil, fmt.Errorf("title %s: %w", id, err)
			}
			if err != nil {
				movie = nil
			}
			movies[id] = movie
			if movie != nil {
				g.Progress(fmt.Sprintf("title %s: %s", id, movie.Title))
			}
		}
		switch {
		case movie == nil:
			m.outcome = NoTitle
		case m.outcome == Found && wikipedia.NamesPlace(movie.Overview, inside(m.shot, m.title.shots)...):
			m.outcome = InOverview
		}
	}
	return movies, nil
}

// markWider turns away each match whose title proves a pair at least as
// specific on both sides.
func (m atlas) markWider(matches []match) {
	stands := func(o Outcome) bool { return o == Found || o == ByHand }
	for i := range matches {
		a := &matches[i]
		if a.outcome != Found {
			continue
		}
		if slices.ContainsFunc(matches, func(b match) bool {
			return b.title.imdbID == a.title.imdbID && b.candidate != a.candidate && stands(b.outcome) &&
				m.within(b.shot, a.shot) && m.within(b.story, a.story)
		}) {
			a.outcome = Wider
		}
	}
}

// name returns a place's name, or its item id when it has none.
func (m atlas) name(item string) string {
	if p := m[item]; p != nil && p.Label != "" {
		return p.Label
	}
	return item
}

// data turns the standing matches into the stand-in file's content, with
// every place they name and every place that holds one.
func (g *gatherer) data(ctx context.Context, places atlas, matches []match,
	movies map[string]*model.Movie) (standins.Data, error) {
	var data standins.Data
	var named, holders []string
	for _, m := range matches {
		if m.outcome != ByHand {
			continue
		}
		for _, item := range []string{m.shot, m.story} {
			if !places.usable(item) {
				return data, fmt.Errorf("%w: %s has no name or coordinates for place %s", ErrWork, placesFile, item)
			}
			named = append(named, item)
			for _, h := range places[item].Anc {
				holders = append(holders, h[0])
			}
		}
		movie, hand := movies[m.title.imdbID], g.hand(m)
		data.Entries = append(data.Entries, standins.Entry{
			IMDBID: m.title.imdbID, Media: movie.Media, TMDBID: movie.TMDBID, Title: movie.Title, Year: movie.Year,
			Votes: movie.Votes, Poster: movie.PosterURL, Shot: m.shot, Story: m.story, Article: m.link,
			Leads: hand.Leads, StoryName: hand.StoryName,
		})
	}
	if err := g.addPlaces(ctx, places, holders); err != nil {
		return data, err
	}
	keep := slices.Concat(named, holders)
	sort.Strings(keep)
	keep = slices.DeleteFunc(slices.Compact(keep), func(item string) bool {
		return places[item] == nil || places[item].Label == ""
	})
	for _, item := range keep {
		data.Places = append(data.Places, places[item].entry(item, keep))
	}
	return data, nil
}

// hand returns the hand-read list's line for m, empty when it has none.
func (g *gatherer) hand(m match) Hand {
	i := slices.IndexFunc(g.Hand, func(h Hand) bool {
		return h.IMDBID == m.title.imdbID && h.Shot == m.shot && h.Story == m.story
	})
	if i < 0 {
		return Hand{}
	}
	return g.Hand[i]
}

// entry returns the place as the stand-in file holds it, with the holders the
// file knows, which keep lists in order.
func (p *place) entry(item string, keep []string) standins.Place {
	out := standins.Place{Item: item, Name: cmp.Or(plainNames[item], p.Label)}
	out.Lat, out.Lon, _ = p.point()
	for _, name := range append([]string{p.Label, p.Title}, p.Names...) {
		if name != "" && name != out.Name && !slices.Contains(out.Aliases, name) {
			out.Aliases = append(out.Aliases, name)
		}
	}
	sort.Strings(out.Aliases)
	for _, h := range p.Anc {
		if _, known := slices.BinarySearch(keep, h[0]); known && h[0] != item && !slices.Contains(out.Within, h[0]) {
			out.Within = append(out.Within, h[0])
		}
	}
	sort.Strings(out.Within)
	return out
}
