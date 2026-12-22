package gather

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

// pairsFile holds every title's filming places and settings, as the query
// service answers them.
const pairsFile = "pairs.tsv"

// pairsQuery asks for the filming places and settings of every title with an
// English article. A place that is both stays in, since it played itself.
const pairsQuery = `SELECT ?film ?imdb ?art ?links ?shot ?set WHERE {
  ?film wdt:P915 ?shot ; wdt:P840 ?set ; wdt:P345 ?imdb ; wikibase:sitelinks ?links .
  ?art schema:about ?film ; schema:isPartOf <https://en.wikipedia.org/> .
}`

// pairsColumns is how many columns a row of pairsFile has.
const pairsColumns = 6

// itemURI matches a Wikidata item's address in a table answer.
var itemURI = regexp.MustCompile(`^<http://www\.wikidata\.org/entity/(Q\d+)>$`)

// title is one film or series with every filming place and setting on record.
type title struct {
	// imdbID is the IMDB id.
	imdbID string
	// article is the English article's title.
	article string
	// shots are the filming places' item ids.
	shots []string
	// sets are the settings' item ids.
	sets []string
}

// loadPairs returns the titles from the work folder's pairs, asking for them
// first when the folder has none.
func (g *gatherer) loadPairs(ctx context.Context) ([]title, error) {
	path := filepath.Join(g.Dir, pairsFile)
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
	case !os.IsNotExist(err) || g.Offline:
		return nil, fmt.Errorf("%w: %w", ErrWork, err)
	default:
		g.Progress("asking for every title's filming places and settings")
		if raw, err = g.table(ctx, pairsQuery); err != nil {
			return nil, fmt.Errorf("pairs: %w", err)
		}
		if err := saveFile(path, raw); err != nil {
			return nil, err
		}
	}
	return parsePairs(raw)
}

// parsePairs reads a pairs table into titles, ordered by IMDB id. A table cut
// short, which the query service ends with an error message, is refused.
func parsePairs(raw []byte) ([]title, error) {
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "?film\t") {
		return nil, fmt.Errorf("%w: %s has no header", ErrWork, pairsFile)
	}
	byID := map[string]*title{}
	for i, line := range lines[1:] {
		f := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
		if len(f) != pairsColumns {
			return nil, fmt.Errorf("%w: %s line %d has %d columns", ErrWork, pairsFile, i+2, len(f))
		}
		imdbID := strings.Trim(f[1], `"`)
		_, page, ok := strings.Cut(strings.Trim(f[2], "<>"), "/wiki/")
		article, err := url.PathUnescape(page)
		if !ok || err != nil || !strings.HasPrefix(imdbID, "tt") {
			continue
		}
		t := byID[imdbID]
		if t == nil {
			t = &title{imdbID: imdbID, article: strings.ReplaceAll(article, "_", " ")}
			byID[imdbID] = t
		}
		if m := itemURI.FindStringSubmatch(f[4]); m != nil && !slices.Contains(t.shots, m[1]) {
			t.shots = append(t.shots, m[1])
		}
		if m := itemURI.FindStringSubmatch(f[5]); m != nil && !slices.Contains(t.sets, m[1]) {
			t.sets = append(t.sets, m[1])
		}
	}
	out := make([]title, 0, len(byID))
	for _, t := range byID {
		sort.Strings(t.shots)
		sort.Strings(t.sets)
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].imdbID < out[j].imdbID })
	return out, nil
}

// saveFile writes a work file whole or not at all.
func saveFile(path string, raw []byte) error {
	if err := wikibulk.WriteFile(path, raw); err != nil {
		return fmt.Errorf("%w: %w", ErrWork, err)
	}
	return nil
}
