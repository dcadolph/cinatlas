package gather

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"sync"

	"github.com/dcadolph/cinatlas/internal/wikidata"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

// job is one title whose article is to be read for its pairs.
type job struct {
	title
	// pairs are the pairs to look for.
	pairs []candidate
}

// prove reads the article of every job, fetching those the work folder lacks,
// and returns the pairs the articles speak of and how many titles were read.
func (g *gatherer) prove(ctx context.Context, places atlas, jobs map[string][]job) ([]match, int, error) {
	names := make([]string, 0, len(jobs))
	for name := range jobs {
		names = append(names, name)
	}
	sort.Strings(names)
	before, err := g.corpusFiles()
	if err != nil {
		return nil, 0, err
	}
	inside := places.insideNames()
	matches, read, have, err := g.readAll(ctx, places, jobs, inside, before)
	if err != nil {
		return nil, 0, err
	}
	if err := g.fetchArticles(ctx, names, have); err != nil {
		return nil, 0, err
	}
	after, err := g.corpusFiles()
	if err != nil {
		return nil, 0, err
	}
	added := slices.DeleteFunc(after, func(path string) bool { return slices.Contains(before, path) })
	more, readMore, _, err := g.readAll(ctx, places, without(jobs, have), inside, added)
	if err != nil {
		return nil, 0, err
	}
	return append(matches, more...), read + readMore, nil
}

// without returns the jobs whose article have does not hold.
func without(jobs map[string][]job, have map[string]bool) map[string][]job {
	out := map[string][]job{}
	for name, list := range jobs {
		if !have[name] {
			out[name] = list
		}
	}
	return out
}

// readAll reads the articles in files for their jobs, a few files at once,
// and returns the matches, the number of titles whose article had text, and
// the names of the articles held.
func (g *gatherer) readAll(ctx context.Context, places atlas, jobs map[string][]job, inside namesInside,
	files []string) ([]match, int, map[string]bool, error) {
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		matches []match
		read    int
		failed  error
	)
	have := map[string]bool{}
	sem := make(chan struct{}, max(runtime.NumCPU()/2, 1))
	for _, path := range files {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			texts, err := readCorpus(path)
			mu.Lock()
			if err != nil {
				failed = err
			}
			// An article may sit in two files after a rebuilt batch, and only
			// its first copy counts.
			for name := range texts {
				if have[name] {
					delete(texts, name)
				}
				have[name] = true
			}
			mu.Unlock()
			var found []match
			n := 0
			for name, text := range texts {
				if text == "" || len(jobs[name]) == 0 {
					continue
				}
				article := wikipedia.ReadArticle(text)
				for _, j := range jobs[name] {
					n++
					found = append(found, g.readTitle(places, inside, article, j)...)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			matches, read = append(matches, found...), read+n
		}()
	}
	wg.Wait()
	if failed == nil {
		failed = ctx.Err()
	}
	if len(files) > 0 {
		g.Progress(fmt.Sprintf("read the articles of %d titles: %d pairs matched", read, len(matches)))
	}
	return matches, read, have, failed
}

// readTitle returns the pairs of one title its article speaks of.
func (g *gatherer) readTitle(places atlas, inside namesInside, article *wikipedia.Article, j job) []match {
	var out []match
	for _, c := range j.pairs {
		if slices.ContainsFunc(g.Wrong, func(w wikidata.WrongPair) bool {
			return w.IMDBID == j.imdbID && places.within(c.shot, w.Place)
		}) {
			continue
		}
		pair := wikipedia.StandInPair{Shot: places[c.shot].prose(), Story: places[c.story].prose()}
		for _, other := range j.shots {
			if places[other] == nil {
				continue
			}
			pair.StoryShot = pair.StoryShot || places.within(other, c.story)
			if !places.within(other, c.shot) && !places.within(c.shot, other) {
				pair.Rivals = append(pair.Rivals, places[other].prose()...)
			}
		}
		words, ok := article.StandIn(pair)
		if !ok {
			continue
		}
		outcome := Proven
		if article.PlotNames(inside(c.shot, j.shots)...) {
			outcome = InPlot
		}
		out = append(out, match{candidate: c, title: j.title, words: words, outcome: outcome,
			link: wikipedia.ArticleURL(j.article, "")})
	}
	return out
}

// namesInside returns the names that put a story at a filming place: the
// place's own, those of the title's other filming places inside it, and those
// of every known place inside it that no place elsewhere shares. Paris,
// Ontario does not make a story set in Paris a story set in Ontario.
type namesInside func(shot string, shots []string) []string

// insideNames prepares a namesInside over every known place.
func (m atlas) insideNames() namesInside {
	bearers := map[string][]string{}
	prose := make(map[string][]string, len(m))
	for item, p := range m {
		prose[item] = p.prose()
		for _, name := range prose[item] {
			bearers[name] = append(bearers[name], item)
		}
	}
	return func(shot string, shots []string) []string {
		out := slices.Clone(prose[shot])
		for item := range m {
			if item == shot || !m.within(item, shot) {
				continue
			}
			for _, name := range prose[item] {
				if slices.Contains(shots, item) || !slices.ContainsFunc(bearers[name], func(b string) bool {
					return !m.within(b, shot)
				}) {
					out = append(out, name)
				}
			}
		}
		return out
	}
}
