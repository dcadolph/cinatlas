package gather

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

const (
	// articlesFile keeps the text of each article.
	articlesFile = "articles.jsonl"
	// articleBatch is how many articles one request asks for.
	articleBatch = 50
	// openingLen is how much of an article is read to tell what it is about.
	openingLen = 400
)

var (
	// severalPage matches the name of an article about more than one title.
	severalPage = regexp.MustCompile(`(?i)^lists? of |\((film series|franchise|disambiguation)\)$`)
	// severalLead matches an opening that calls its subject a run of films, and
	// captures the words before that.
	severalLead = regexp.MustCompile(`(?i)\b(?:is|was|are|were) an? ((?:[\w-]+ ){0,6}?)(?:film|movie) (?:series|trilogy|franchise)\b`)
	// oneTitle matches words that make the run only something the subject
	// belongs to, as in "a 1999 film in the Halloween film series".
	oneTitle = regexp.MustCompile(`(?i)\b(film|movie|in|of|from|the)\b`)
)

// article is what is kept of one article.
type article struct {
	// Text is the article's plain text without the parts that retell the
	// story, compressed. It is empty when the article is gone.
	Text []byte `json:"t,omitempty"`
}

// loadArticles returns the articles of every page in pages.
func (g *gatherer) loadArticles(ctx context.Context, pages []string) (map[string]article, error) {
	return load(ctx, g, articlesFile, "articles", articleBatch, pages, g.askArticles)
}

// askArticles reads one batch of articles.
func (g *gatherer) askArticles(ctx context.Context, batch []string) (map[string]article, error) {
	texts, err := g.source.Articles(ctx, batch)
	if err != nil {
		return nil, err
	}
	out := make(map[string]article, len(batch))
	for _, page := range batch {
		packed, err := pack(wikipedia.ShootText(texts[page]))
		if err != nil {
			return nil, err
		}
		out[page] = article{Text: packed}
	}
	return out, nil
}

// pack compresses a text. An empty one stays empty.
func pack(text string) ([]byte, error) {
	if text == "" {
		return nil, nil
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := io.WriteString(z, text); err != nil {
		return nil, fmt.Errorf("%w: pack: %w", ErrWork, err)
	}
	if err := z.Close(); err != nil {
		return nil, fmt.Errorf("%w: pack: %w", ErrWork, err)
	}
	return b.Bytes(), nil
}

// text returns the article's text.
func (a article) text() (string, error) {
	if len(a.Text) == 0 {
		return "", nil
	}
	z, err := gzip.NewReader(bytes.NewReader(a.Text))
	if err != nil {
		return "", fmt.Errorf("%w: unpack: %w", ErrWork, err)
	}
	raw, err := io.ReadAll(z)
	if err != nil {
		return "", fmt.Errorf("%w: unpack: %w", ErrWork, err)
	}
	return string(raw), nil
}

// several reports whether an article is a list, a disambiguation page, or
// about a run of films, none of which is one title.
func several(page, text string) bool {
	if severalPage.MatchString(page) {
		return true
	}
	opening := text[:min(len(text), openingLen)]
	if strings.Contains(opening, " may refer to") {
		return true
	}
	lead := severalLead.FindStringSubmatch(opening)
	return lead != nil && !oneTitle.MatchString(lead[1])
}

// evidence is what the articles in the categories say.
type evidence struct {
	// several marks the pages that are not about one title.
	several map[string]bool
	// backed marks each page and category whose text agrees the title was shot
	// at the category's place.
	backed map[[2]string]bool
	// renamed marks those of backed whose text has the place only by another of
	// its names.
	renamed map[[2]string]bool
	// then holds the earlier name a page shows for those of renamed that have
	// one.
	then map[[2]string]string
}

// weigh reads every article once against the categories it is in. studios holds
// the other names of the places that are studios.
func weigh(names []string, categories map[string]category, places map[string]place,
	members map[string][]member, articles map[string]article, studios map[string][]string) (evidence, error) {
	out := evidence{several: map[string]bool{}, backed: map[[2]string]bool{},
		renamed: map[[2]string]bool{}, then: map[[2]string]string{}}
	in := map[string][]string{}
	for _, name := range names {
		for _, m := range members[name] {
			if _, ok := articles[m.Page]; ok && !slices.Contains(in[m.Page], name) {
				in[m.Page] = append(in[m.Page], name)
			}
		}
	}
	for page, inside := range in {
		text, err := articles[page].text()
		if err != nil {
			return evidence{}, fmt.Errorf("article %q: %w", page, err)
		}
		if several(page, text) {
			out.several[page] = true
			continue
		}
		for _, name := range inside {
			item := categories[name].Place
			key, label := [2]string{page, name}, places[item].Label
			if wikipedia.CategoryBacked(text, name, label) {
				out.backed[key] = true
				continue
			}
			if used := usedNames(text, studios[item]); len(used) > 0 {
				out.backed[key], out.renamed[key] = true, true
				if then := thenName(used, label); then != "" {
					out.then[key] = then
				}
			}
		}
	}
	return out, nil
}
