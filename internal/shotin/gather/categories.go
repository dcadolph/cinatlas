package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

const (
	// listFile keeps the names of the categories, saved once all are listed.
	listFile = "list.jsonl"
	// categoriesFile keeps the place each category is about.
	categoriesFile = "categories.jsonl"
	// pageBatch is how many pages one request asks about.
	pageBatch = 50
	// listKey is the one key of listFile.
	listKey = "categories"
	// filmingLocation is the item of the idea "filming location", which
	// categories combine with their place.
	filmingLocation = "wd:Q1045481"
)

// prefixes open the names of the categories that record where titles were
// shot.
var prefixes = []string{
	"Films shot in ", "Films shot at ", "Films shot on ",
	"Television shows shot in ", "Television shows shot at ", "Television shows shot on ",
	"Television shows filmed in ", "Television shows filmed at ", "Television shows filmed on ",
}

// How a category's place was found.
const (
	// byLocation marks a place the category's item gives as filming location.
	byLocation = "filming location"
	// byTopic marks a place the category's item combines with filming.
	byTopic = "topic"
	// byLead marks a place the category page's first words link.
	byLead = "lead"
	// byMain marks a place the category page names as its main article.
	byMain = "main article"
	// unplaced marks a category that led to no place.
	unplaced = "no place on its item or linked at the top of its page"
)

// category is what is known of one category.
type category struct {
	// Item is the category's own Wikidata item.
	Item string `json:"item,omitempty"`
	// Place is the item of the place it is about, empty when none was found.
	Place string `json:"place,omitempty"`
	// How says how the place was found, or why none was.
	How string `json:"how"`
}

// loadList returns the names of every shot-in category that holds a page.
func (g *gatherer) loadList(ctx context.Context) ([]string, error) {
	saved, err := openJournal[[]string](g.Dir, listFile)
	if err != nil {
		return nil, err
	}
	if names, ok := saved.have[listKey]; ok {
		return names, nil
	}
	var names []string
	for _, prefix := range prefixes {
		params := url.Values{"list": {"allcategories"}, "acprefix": {prefix}, "aclimit": {"500"}, "acprop": {"size"}}
		err := g.source.Query(ctx, params, func(raw json.RawMessage) error {
			var part struct {
				Categories []struct {
					Category string `json:"category"`
					Pages    int    `json:"pages"`
				} `json:"allcategories"`
			}
			if err := json.Unmarshal(raw, &part); err != nil {
				return fmt.Errorf("decode categories: %w", err)
			}
			for _, c := range part.Categories {
				if c.Pages > 0 {
					names = append(names, c.Category)
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("list categories: %w", err)
		}
		g.Progress(fmt.Sprintf("categories listed: %d, up to %q", len(names), prefix))
		if err := g.source.Sleep(ctx, wikibulk.Gap); err != nil {
			return nil, err
		}
	}
	return names, saved.add(map[string][]string{listKey: names})
}

// loadCategories returns the place of every category in names.
func (g *gatherer) loadCategories(ctx context.Context, names []string) (map[string]category, error) {
	saved, err := openJournal[category](g.Dir, categoriesFile)
	if err != nil {
		return nil, err
	}
	need := saved.lacks(names)
	done := 0
	for batch := range slices.Chunk(need, pageBatch) {
		got, err := g.askCategories(ctx, batch)
		if err != nil {
			return nil, fmt.Errorf("category places: %w", err)
		}
		if err := saved.add(got); err != nil {
			return nil, err
		}
		done += len(batch)
		g.Progress(fmt.Sprintf("category places: %d of %d", done, len(need)))
		if err := g.source.Sleep(ctx, wikibulk.Gap); err != nil {
			return nil, err
		}
	}
	return saved.have, nil
}

// askCategories finds the places of one batch: the one filming location the
// category's item names, else the one place it combines with filming, else the
// place the top of its page links.
func (g *gatherer) askCategories(ctx context.Context, batch []string) (map[string]category, error) {
	titles := make([]string, len(batch))
	for i, name := range batch {
		titles[i] = "Category:" + name
	}
	pages, err := g.source.Pages(ctx, titles)
	if err != nil {
		return nil, err
	}
	var items []string
	for _, p := range pages {
		if itemID.MatchString(p.Item) {
			items = append(items, p.Item)
		}
	}
	locations, topics := map[string][]string{}, map[string][]string{}
	if len(items) > 0 {
		rows, err := g.source.Rows(ctx, `SELECT DISTINCT ?x ?l ?t WHERE { VALUES ?x { `+entities(items)+` }
  { ?x p:P4224/pq:P915 ?l } UNION { ?x wdt:P971 ?t . ?t wdt:P625 [] FILTER(?t != `+filmingLocation+`) } }`)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			x := wikibulk.ItemID(row["x"])
			if row["l"] != "" {
				locations[x] = append(locations[x], wikibulk.ItemID(row["l"]))
			}
			if row["t"] != "" {
				topics[x] = append(topics[x], wikibulk.ItemID(row["t"]))
			}
		}
	}
	out := make(map[string]category, len(batch))
	leads := map[string][]lead{}
	for i, name := range batch {
		p := pages[titles[i]]
		c := category{Item: p.Item}
		switch {
		case len(locations[p.Item]) == 1:
			c.Place, c.How = locations[p.Item][0], byLocation
		case len(topics[p.Item]) == 1:
			c.Place, c.How = topics[p.Item][0], byTopic
		default:
			c.How = unplaced
			leads[name] = leadsOf(name, p.Text)
		}
		out[name] = c
	}
	return out, g.followLeads(ctx, leads, out)
}

// lead is an article that may be about a category's place.
type lead struct {
	// Title is the article's title.
	Title string
	// How says where the title came from.
	How string
}

// leadsOf returns the articles that may be about the place of the category
// name, whose page reads text, the surest first. A link to something other
// than the place the category is named for is left out.
func leadsOf(name, text string) []lead {
	var out []lead
	for _, l := range []lead{{leadPlace(text), byLead}, {mainArticle(text), byMain}} {
		if l.Title != "" && sharesWord(name, l.Title) {
			out = append(out, l)
		}
	}
	return out
}

// followLeads resolves the leads of each category to items and notes the first
// that has one in out.
func (g *gatherer) followLeads(ctx context.Context, leads map[string][]lead, out map[string]category) error {
	var titles []string
	for _, found := range leads {
		for _, l := range found {
			titles = append(titles, l.Title)
		}
	}
	slices.Sort(titles)
	items := map[string]string{}
	for batch := range slices.Chunk(slices.Compact(titles), pageBatch) {
		if err := g.source.Sleep(ctx, wikibulk.Gap); err != nil {
			return err
		}
		got, err := g.source.Items(ctx, batch)
		if err != nil {
			return err
		}
		maps.Copy(items, got)
	}
	for name, found := range leads {
		c := out[name]
		for _, l := range found {
			if itemID.MatchString(items[l.Title]) {
				c.Place, c.How = items[l.Title], l.How
				break
			}
		}
		out[name] = c
	}
	return nil
}

var (
	// template matches a template with none inside it.
	template = regexp.MustCompile(`\{\{[^{}]*\}\}`)
	// explanation matches the template that holds a category's first words.
	explanation = regexp.MustCompile(`(?i)^\{\{\s*(?:category|cat) explanation\s*\|`)
	// mainTemplate matches the template that names a category's main article.
	mainTemplate = regexp.MustCompile(`(?i)\{\{\s*(?:cat(?:egory)?[ _]?main|main(?: article)?)\s*\|([^{}|]+)[^{}]*\}\}`)
	// placeLink matches the first link a sentence puts a shoot at.
	placeLink = regexp.MustCompile(`(?is)\b(?:in|at|on)\b[^\[\]]{0,80}\[\[([^\]|#:]+)(?:#[^\]|]*)?(?:\|[^\]]*)?\]\]`)
	// comment matches a hidden note.
	comment = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// leadPlace returns the title of the first page a category page links as the
// place of the shoot, or "" when there is none.
func leadPlace(text string) string {
	text = comment.ReplaceAllString(text, "")
	for template.MatchString(text) {
		text = template.ReplaceAllStringFunc(text, func(t string) string {
			if open := explanation.FindString(t); open != "" {
				return strings.TrimSuffix(t[len(open):], "}}")
			}
			return ""
		})
	}
	m := placeLink.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(m[1], "_", " "))
}

// mainArticle returns the title of the article a category page names as its
// main one, or "" when it names none.
func mainArticle(text string) string {
	m := mainTemplate.FindStringSubmatch(comment.ReplaceAllString(text, ""))
	if m == nil {
		return ""
	}
	title, _, _ := strings.Cut(strings.Trim(m[1], "[] \n"), "#")
	return strings.Join(strings.Fields(strings.ReplaceAll(title, "_", " ")), " ")
}

// sharesWord reports whether a category's place and a page's title have a
// word of their own in common.
func sharesWord(name, title string) bool {
	words := strings.Fields(fold.Name(placeName(name)))
	return slices.ContainsFunc(strings.Fields(fold.Name(title)), func(w string) bool {
		return w != "the" && w != "of" && slices.Contains(words, w)
	})
}

// placeName returns the part of a category's name after its prefix.
func placeName(name string) string {
	for _, prefix := range prefixes {
		if place, ok := strings.CutPrefix(name, prefix); ok {
			return place
		}
	}
	return name
}

// itemID matches a Wikidata item id.
var itemID = regexp.MustCompile(`^Q[1-9][0-9]*$`)

// entities returns items as SPARQL names them.
func entities(items []string) string {
	return "wd:" + strings.Join(items, " wd:")
}
