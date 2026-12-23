// Package gather builds the shot-in data the site reads. It lists English
// Wikipedia's "Films shot in" and "Television shows shot in" categories, finds
// the place each is about through its Wikidata item or the first words of its
// page, or last through the article of exactly its name when that lies inside
// the place of a category above it, and turns the articles inside into titles
// by IMDB id. Every stage keeps its answers in a work folder, so a stopped
// run picks up where it left off, and an empty folder starts afresh.
package gather

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/shotin"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// Config says where a run works.
type Config struct {
	// Dir is the work folder.
	Dir string
	// Progress receives a line for every step.
	Progress func(string)
}

// Row is one category and what became of it, for a person to check.
type Row struct {
	// Category is the category's name.
	Category string
	// Item is the item of its place, empty when none was found.
	Item string
	// Place is the place's name.
	Place string
	// How says how the place was found, or why none was.
	How string
	// Members counts the articles inside.
	Members int
}

// Skipped is one article left out of the data.
type Skipped struct {
	// Page is the article's title.
	Page string
	// Item is its Wikidata item, empty when it has none.
	Item string
	// Why is the reason.
	Why string
}

// Result is what a run found.
type Result struct {
	// Header is the data file's header.
	Header shotin.Header
	// Titles lists the data file's titles, by IMDB id.
	Titles []shotin.Title
	// Categories lists every category, by name.
	Categories []Row
	// Skipped lists every article left out, by title.
	Skipped []Skipped
}

// gatherer runs the stages.
type gatherer struct {
	Config
	// source sends the requests.
	source *wikibulk.Source
}

// Run gathers the shot-in places.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	if cfg.Progress == nil {
		cfg.Progress = func(string) {}
	}
	return (&gatherer{Config: cfg, source: wikibulk.New(cfg.Progress)}).run(ctx)
}

// run takes the categories through every stage.
func (g *gatherer) run(ctx context.Context) (*Result, error) {
	if err := os.MkdirAll(g.Dir, 0o755); err != nil { //nolint:gosec // Public data.
		return nil, fmt.Errorf("%w: %w", ErrWork, err)
	}
	names, err := g.loadList(ctx)
	if err != nil {
		return nil, err
	}
	categories, err := g.loadCategories(ctx, names)
	if err != nil {
		return nil, err
	}
	categories, places, err := g.placeByName(ctx, names, categories)
	if err != nil {
		return nil, err
	}
	var usable []string
	for _, name := range names {
		if item := categories[name].Place; item != "" && unfit(name, categories[name], places[item]) == "" {
			usable = append(usable, name)
		}
	}
	members, err := g.loadMembers(ctx, usable)
	if err != nil {
		return nil, err
	}
	var items []string
	for _, name := range usable {
		for _, m := range members[name] {
			if m.Item != "" {
				items = append(items, m.Item)
			}
		}
	}
	titles, err := g.loadTitles(ctx, items)
	if err != nil {
		return nil, err
	}
	var pages []string
	for _, name := range usable {
		for _, m := range members[name] {
			if m.Item != "" && titles[m.Item].skip() == "" {
				pages = append(pages, m.Page)
			}
		}
	}
	articles, err := g.loadArticles(ctx, pages)
	if err != nil {
		return nil, err
	}
	var spots []string
	for _, name := range usable {
		spots = append(spots, categories[name].Place)
	}
	studios, err := g.loadStudioNames(ctx, spots, places)
	if err != nil {
		return nil, err
	}
	said, err := weigh(usable, categories, places, members, articles, studios)
	if err != nil {
		return nil, err
	}
	result := assemble(usable, categories, places, members, titles, said)
	if err := g.addKinds(ctx, result.Header.Places); err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(slices.Values(names)) {
		c := categories[name]
		row := Row{Category: name, Item: c.Place, Place: places[c.Place].Label, How: c.How, Members: len(members[name])}
		if why := unfit(name, c, places[c.Place]); c.Place != "" && why != "" {
			row.How = why
		}
		result.Categories = append(result.Categories, row)
	}
	return result, nil
}

// entry gathers one title while the data is put together.
type entry struct {
	// title is the title as the file holds it, sources aside.
	title shotin.Title
	// categories lists the title's categories.
	categories []string
	// backed marks the categories an article of the title backs.
	backed map[string]bool
	// renamed marks those of backed an article has only by another name.
	renamed map[string]bool
	// then holds the earlier names of the categories' places.
	then map[string]string
}

// assemble joins the stages into the data. Two articles with one IMDB id are
// one title. A title keeps only its most specific places: a place that holds
// another of its places is left out, unless the articles back only the larger.
func assemble(names []string, categories map[string]category, places map[string]place,
	members map[string][]member, titles map[string]title, said evidence) *Result {
	result := &Result{}
	entries := map[string]*entry{}
	skipped := map[string]Skipped{}
	for _, name := range names {
		for _, m := range members[name] {
			why := "no Wikidata item"
			if m.Item != "" {
				why = titles[m.Item].skip()
			}
			if why == "" && said.several[m.Page] {
				why = "more than one title"
			}
			if why != "" {
				skipped[m.Page] = Skipped{Page: m.Page, Item: m.Item, Why: why}
				continue
			}
			t := titles[m.Item]
			e := entries[t.IMDBID]
			if e == nil {
				e = &entry{title: shotin.Title{IMDBID: t.IMDBID}, backed: map[string]bool{},
					renamed: map[string]bool{}, then: map[string]string{}}
				entries[t.IMDBID] = e
			}
			if e.title.Name == "" || t.Links > e.title.Links {
				e.title.Name, e.title.Links, e.title.Year = cmp.Or(t.Label, plainPage(m.Page)), t.Links, t.year()
			}
			if !slices.Contains(e.categories, name) {
				e.categories = append(e.categories, name)
			}
			if said.backed[[2]string{m.Page, name}] {
				e.backed[name] = true
			}
			if said.renamed[[2]string{m.Page, name}] {
				e.renamed[name] = true
			}
			if then := said.then[[2]string{m.Page, name}]; then != "" {
				e.then[name] = then
			}
		}
	}
	result.Skipped = slices.SortedFunc(maps.Values(skipped), func(a, b Skipped) int { return cmp.Compare(a.Page, b.Page) })

	used := map[string]bool{}
	for _, e := range entries {
		e.categories = specific(e.categories, e.backed, categories, places)
		for _, name := range e.categories {
			used[name] = true
		}
	}
	result.Header, result.Titles = number(slices.Sorted(maps.Keys(used)), categories, places), nil
	at := make(map[string]int32, len(used))
	for i, s := range result.Header.Sources {
		at[s.Category] = int32(i) //nolint:gosec // Far below the limit.
	}
	for _, id := range slices.Sorted(maps.Keys(entries)) {
		e := entries[id]
		// Sources are numbered in order of name, so this order is theirs too.
		slices.Sort(e.categories)
		backings := backingsOf(e.categories, e.backed, e.renamed, categories, places)
		for _, name := range e.categories {
			if then := e.then[name]; then != "" {
				if e.title.Then == nil {
					e.title.Then = map[int]string{}
				}
				e.title.Then[len(e.title.Sources)] = then
			}
			e.title.Sources = append(e.title.Sources, at[name])
		}
		if slices.ContainsFunc(backings, func(b shotin.Backing) bool { return b != shotin.Backed }) {
			e.title.Backing = backings
		}
		result.Titles = append(result.Titles, e.title)
	}
	return result
}

// number lists the categories and their places as the data file's header.
func number(names []string, categories map[string]category, places map[string]place) shotin.Header {
	h := shotin.Header{Built: time.Now().UTC().Truncate(time.Second)}
	at := map[string]int32{}
	for _, name := range names {
		item := categories[name].Place
		i, ok := at[item]
		if !ok {
			i = int32(len(h.Places)) //nolint:gosec // Far below the limit.
			at[item] = i
			p := places[item]
			lat, lon, _ := wikidata.ParsePoint(p.Coord)
			h.Places = append(h.Places, shotin.Place{
				Item: item, Name: p.Label, Lat: lat, Lon: lon, Wide: p.wide(), Within: p.Within})
		}
		h.Sources = append(h.Sources, shotin.Source{Place: i, Category: name})
	}
	return h
}

// holds reports whether one place lies around another.
func holds(outer, inner string, places map[string]place) bool {
	return outer != inner && slices.Contains(places[inner].Within, outer) &&
		!slices.Contains(places[outer].Within, inner)
}

// backingsOf returns what a title's articles make of each of its categories.
// One they do not back is elsewhere when they back another place that neither
// holds it nor lies inside it. One of renamed settles only its own place, since
// a studio says nothing against the places a title was shot at on location.
func backingsOf(names []string, backed, renamed map[string]bool, categories map[string]category,
	places map[string]place) []shotin.Backing {
	out := make([]shotin.Backing, len(names))
	for i, name := range names {
		if backed[name] {
			continue
		}
		out[i] = shotin.Silent
		here := categories[name].Place
		if slices.ContainsFunc(names, func(other string) bool {
			there := categories[other].Place
			return backed[other] && !renamed[other] && there != here && !holds(there, here, places) && !holds(here, there, places)
		}) {
			out[i] = shotin.Elsewhere
		}
	}
	return out
}

// specific returns the categories whose place holds none of the others'. A
// backed one stays when only unbacked ones lie inside it.
func specific(names []string, backed map[string]bool, categories map[string]category, places map[string]place) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return slices.ContainsFunc(names, func(other string) bool {
			return (backed[other] || !backed[name]) &&
				holds(categories[name].Place, categories[other].Place, places)
		})
	})
}

// plainPage returns an article's title without the words in brackets that
// tell it from others of the same name.
func plainPage(page string) string {
	name, _, _ := strings.Cut(page, " (")
	return name
}
