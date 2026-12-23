package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

const (
	// parentsFile keeps the categories each unplaced category is filed under.
	parentsFile = "parents.jsonl"
	// articlesByName keeps the article a place's exact name leads to.
	articlesByName = "articles-by-name.jsonl"
	// rivalsFile keeps the other places of a name in one country, with those
	// that hold the place or lie in it.
	rivalsFile = "rivals.jsonl"
	// rivalBatch is how many names one query asks about.
	rivalBatch = 25
	// settledClasses are the classes a place of the same name counts by:
	// settlements and the areas a country is divided into.
	settledClasses = "wd:Q486972 wd:Q56061"
	// keySep parts the fields of a rival's key. No title holds it.
	keySep = "|"
)

// How a category's place was found by its name, or why it was not.
const (
	// byName opens the note on a place found by its article's exact title. The
	// name of the parent category that proves it follows.
	byName = "exact title, inside "
	// placedByHand opens the note on a place found by reading. Why follows.
	placedByHand = "placed by hand: "
	// noArticle marks a name no article with an item has.
	noArticle = "no place on its item or page, and no article has its name"
	// severalArticles marks a name Wikipedia lists several articles under.
	severalArticles = "its name can mean several articles"
	// noParent marks a place that lies in no parent category's place.
	noParent = "article of its name is not inside a parent category's place"
	// sharedName marks a place found under another name, which another place in
	// the country has too.
	sharedName = "redirect, and another place in the country has its name"
)

// byHand places the categories whose exact name leads to the wrong place, as
// reading them showed.
var byHand = map[string]category{
	"Films shot in Epirus": {Place: "Q180484",
		How: placedByHand + "filed under Greece alone, where the article is on a region Albania shares"},
	"Films shot in Lamphun": {Place: "Q240540",
		How: placedByHand + "filed under the province, where the article is on its main town"},
}

// grouping matches the name of a category that only sorts others, as "Films
// shot in Spain by city" does.
var grouping = regexp.MustCompile(` by [a-z ]+$`)

// namesake is the article a name leads to.
type namesake struct {
	// Title is the article's own title, empty when there is no article.
	Title string `json:"title,omitempty"`
	// Item is its Wikidata item, empty when it has none.
	Item string `json:"item,omitempty"`
	// Several reports a page that only lists the articles the name can mean.
	Several bool `json:"several,omitempty"`
}

// askNamesakes asks which article each title in one batch leads to. One that
// leads only to a part of an article leads to none.
func (g *gatherer) askNamesakes(ctx context.Context, batch []string) (map[string]namesake, error) {
	pages, err := g.source.Leads(ctx, batch)
	if err != nil {
		return nil, err
	}
	out := make(map[string]namesake, len(batch))
	for _, title := range batch {
		out[title] = namesake{}
		if p := pages[title]; !p.Section {
			out[title] = namesake{Title: p.Title, Item: p.Item, Several: p.Several}
		}
	}
	return out, nil
}

// titled reports whether title is the article's own, not a redirect to it. The
// whole title counts, with any note that tells it from others. Only a leading
// "the", underscores and the case of the first letter do not.
func (n namesake) titled(title string) bool {
	plain := func(s string) string {
		s = strings.ReplaceAll(s, "_", " ")
		if len(s) > 4 && strings.EqualFold(s[:4], "the ") {
			s = s[4:]
		}
		first, size := utf8.DecodeRuneInString(s)
		return string(unicode.ToUpper(first)) + s[size:]
	}
	return n.Title != "" && plain(n.Title) == plain(title)
}

// placeByName gives the categories in names without a place the one whose
// article has exactly the name they use, when it lies inside the place of a
// category they are filed under. It works from the top down, since a category
// placed this way can prove the ones below it. Another place of the name that
// holds it, or lies in it, is the same place by another measure and counts for
// nothing. It returns the categories with
// those places noted, and what is known of every place.
func (g *gatherer) placeByName(ctx context.Context, names []string,
	categories map[string]category) (map[string]category, map[string]place, error) {
	categories = maps.Clone(categories)
	for _, name := range names {
		if c, ok := byHand[name]; ok {
			c.Item = categories[name].Item
			categories[name] = c
		}
	}
	parents, err := g.loadAncestors(ctx, names, categories)
	if err != nil {
		return nil, nil, err
	}
	var open, titles []string
	for _, name := range slices.Sorted(maps.Keys(parents)) {
		if categories[name].Place == "" && !grouping.MatchString(name) {
			open = append(open, name)
			titles = append(titles, articleName(name))
		}
	}
	named, err := load(ctx, g, articlesByName, "articles by name", pageBatch, titles, g.askNamesakes)
	if err != nil {
		return nil, nil, err
	}
	var items []string
	for _, c := range categories {
		if c.Place != "" {
			items = append(items, c.Place)
		}
	}
	for _, title := range titles {
		if a := named[title]; itemID.MatchString(a.Item) && !a.Several {
			items = append(items, a.Item)
		}
	}
	places, err := g.loadPlaces(ctx, items)
	if err != nil {
		return nil, nil, err
	}
	for placed := true; placed; {
		placed = false
		fits, keys := map[string]fit{}, []string{}
		for _, name := range open {
			f := fitOf(name, named[articleName(name)], categories, places, parents)
			fits[name] = f
			if f.rival != "" {
				keys = append(keys, f.rival)
			}
		}
		rivals, err := load(ctx, g, rivalsFile, "names shared", rivalBatch, keys, g.askRivals)
		if err != nil {
			return nil, nil, err
		}
		others, err := g.loadPlaces(ctx, slices.Concat(slices.Collect(maps.Values(rivals))...))
		if err != nil {
			return nil, nil, err
		}
		maps.Copy(places, others)
		open = slices.DeleteFunc(open, func(name string) bool {
			f, c := fits[name], categories[name]
			if f.rival != "" && slices.ContainsFunc(rivals[f.rival], func(other string) bool {
				return !slices.Contains(places[f.item].Within, other) && !slices.Contains(places[other].Within, f.item)
			}) {
				f = fit{how: sharedName}
			}
			c.Place, c.How = f.item, f.how
			categories[name] = c
			placed = placed || f.item != ""
			return f.item != ""
		})
	}
	return categories, places, nil
}

// fit is what a category's exact name leads to.
type fit struct {
	// item is the place, empty when there is none to trust.
	item string
	// how says what proves the place, or why there is none.
	how string
	// rival is the key to look up other places of the name by, set when a
	// redirect led to the place and only a whole country proves it.
	rival string
}

// fitOf weighs the article the name of the category's place leads to against
// the places of the categories above it.
func fitOf(name string, found namesake, categories map[string]category, places map[string]place, parents map[string][]string) fit {
	item := found.Item
	if found.Several {
		return fit{how: severalArticles}
	}
	if !itemID.MatchString(item) {
		return fit{how: noArticle}
	}
	if why := unfit(name, category{Place: item}, places[item]); why != "" {
		return fit{how: why}
	}
	out := fit{how: noParent}
	for _, parent := range above(name, categories, parents) {
		outer := categories[parent].Place
		if unfit(parent, categories[parent], places[outer]) != "" || !holds(outer, item, places) {
			continue
		}
		if !places[outer].country() {
			return fit{item: item, how: byName + parent}
		}
		if out.item == "" {
			out = fit{item: item, how: byName + parent}
			if !found.titled(articleName(name)) {
				out.rival = strings.Join([]string{item, outer, bareName(name, places[outer].Label)}, keySep)
			}
		}
	}
	return out
}

// above returns the placed categories name is filed under, sorted. One that
// only sorts others stands for the ones above it.
func above(name string, categories map[string]category, parents map[string][]string) []string {
	var out []string
	seen := map[string]bool{name: true}
	next := slices.Clone(parents[name])
	for len(next) > 0 {
		parent := next[0]
		next = next[1:]
		if seen[parent] {
			continue
		}
		seen[parent] = true
		switch {
		case categories[parent].Place != "":
			out = append(out, parent)
		case grouping.MatchString(parent):
			next = append(next, parents[parent]...)
		}
	}
	slices.Sort(out)
	return out
}

// articleName returns the title an article on the category's place would have.
func articleName(name string) string {
	place := placeName(name)
	if rest, ok := strings.CutPrefix(place, "the "); ok {
		return rest
	}
	return place
}

// bareName returns the category's place without words that tell it from no
// other place in the country: the country itself, and a note in brackets.
func bareName(name, country string) string {
	bare, _, _ := strings.Cut(articleName(name), " (")
	return strings.TrimSuffix(bare, ", "+country)
}

// loadAncestors returns the shot-in categories that each category in names
// without a place is filed under, and theirs in turn while they have none. The
// places of those not yet known are added to categories.
func (g *gatherer) loadAncestors(ctx context.Context, names []string,
	categories map[string]category) (map[string][]string, error) {
	out := map[string][]string{}
	next := slices.Clone(names)
	for {
		next = slices.DeleteFunc(next, func(name string) bool {
			_, seen := out[name]
			return seen || categories[name].Place != ""
		})
		if len(next) == 0 {
			return out, nil
		}
		parents, err := load(ctx, g, parentsFile, "parent categories", pageBatch, next, g.askParents)
		if err != nil {
			return nil, err
		}
		var up []string
		for _, name := range next {
			out[name] = parents[name]
			up = append(up, parents[name]...)
		}
		known, err := g.loadCategories(ctx, up)
		if err != nil {
			return nil, err
		}
		for _, name := range up {
			if _, ok := categories[name]; !ok {
				categories[name] = known[name]
			}
		}
		next = up
	}
}

// askParents asks which shot-in categories one batch is filed under.
func (g *gatherer) askParents(ctx context.Context, batch []string) (map[string][]string, error) {
	titles := make([]string, len(batch))
	out := make(map[string][]string, len(batch))
	for i, name := range batch {
		titles[i] = "Category:" + name
		out[name] = nil
	}
	params := url.Values{"prop": {"categories"}, "cllimit": {"500"}, "titles": {strings.Join(titles, "|")}}
	err := g.source.Query(ctx, params, func(raw json.RawMessage) error {
		var part struct {
			Pages []struct {
				Title      string `json:"title"`
				Categories []struct {
					Title string `json:"title"`
				} `json:"categories"`
			} `json:"pages"`
		}
		if err := json.Unmarshal(raw, &part); err != nil {
			return fmt.Errorf("decode parent categories: %w", err)
		}
		for _, p := range part.Pages {
			name := strings.TrimPrefix(p.Title, "Category:")
			for _, c := range p.Categories {
				if parent := strings.TrimPrefix(c.Title, "Category:"); placeName(parent) != parent {
					out[name] = append(out[name], parent)
				}
			}
		}
		return nil
	})
	return out, err
}

// askRivals asks for the other settlements and divisions of each name in its
// country. It finds everything of the name first and asks the class of only
// those, since Wikidata runs out of time when one query does both.
func (g *gatherer) askRivals(ctx context.Context, batch []string) (map[string][]string, error) {
	out := make(map[string][]string, len(batch))
	var values strings.Builder
	for i, key := range batch {
		out[key] = nil
		f := strings.SplitN(key, keySep, 3)
		for _, lang := range []string{"en", "mul"} {
			fmt.Fprintf(&values, "(\"%d\" wd:%s wd:%s %q@%s) ", i, f[0], f[1], f[2], lang)
		}
	}
	// The hint keeps the order written, from the names to what bears them.
	rows, err := g.source.Rows(ctx, `SELECT DISTINCT ?k ?y WHERE { hint:Query hint:optimizer "None" .
  VALUES (?k ?x ?c ?n) { `+values.String()+`}
  { ?y rdfs:label ?n } UNION { ?y skos:altLabel ?n } ?y wdt:P17 ?c . ?y wdt:P625 ?at . FILTER(?y != ?x) }`)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	var found []string
	for _, row := range rows {
		found = append(found, wikibulk.ItemID(row["y"]))
	}
	slices.Sort(found)
	settled, err := g.source.Rows(ctx, `SELECT DISTINCT ?y WHERE { VALUES ?y { `+entities(slices.Compact(found))+` }
  VALUES ?s { `+settledClasses+` } ?y wdt:P31/wdt:P279* ?s }`)
	if err != nil {
		return nil, err
	}
	counts := map[string]bool{}
	for _, row := range settled {
		counts[wikibulk.ItemID(row["y"])] = true
	}
	for _, row := range rows {
		item := wikibulk.ItemID(row["y"])
		if !counts[item] {
			continue
		}
		i, err := strconv.Atoi(row["k"])
		if err != nil || i < 0 || i >= len(batch) {
			return nil, fmt.Errorf("read shared names: no name numbered %q", row["k"])
		}
		out[batch[i]] = append(out[batch[i]], item)
	}
	return out, nil
}
