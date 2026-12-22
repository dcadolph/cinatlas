package gather

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

const (
	// corpusDir holds the articles, one file a batch.
	corpusDir = "corpus"
	// articleBatch is how many articles one request asks for.
	articleBatch = 20
)

// corpusFiles lists the work folder's article files.
func (g *gatherer) corpusFiles() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(g.Dir, corpusDir, "*.json.gz"))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWork, err)
	}
	return files, nil
}

// readCorpus reads one article file, which maps an article's title to its
// wikitext, empty when there is no such article.
func readCorpus(path string) (map[string]string, error) {
	f, err := os.Open(path) //nolint:gosec // A file of the work folder.
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWork, err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrWork, path, err)
	}
	var texts map[string]string
	if err := json.NewDecoder(z).Decode(&texts); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrWork, path, err)
	}
	return texts, nil
}

// fetchArticles downloads the articles among names that have does not hold.
// Each batch is saved as it lands, so a stopped run loses nothing.
func (g *gatherer) fetchArticles(ctx context.Context, names []string, have map[string]bool) error {
	need := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return have[name] })
	if len(need) == 0 {
		return nil
	}
	if g.Offline {
		g.Progress(fmt.Sprintf("%d articles are not in the work folder yet", len(need)))
		return nil
	}
	if err := os.MkdirAll(filepath.Join(g.Dir, corpusDir), 0o755); err != nil { //nolint:gosec // Public data.
		return fmt.Errorf("%w: %w", ErrWork, err)
	}
	done := 0
	for batch := range slices.Chunk(need, articleBatch) {
		texts, err := g.source.Articles(ctx, batch)
		if err != nil {
			return fmt.Errorf("articles: %w", err)
		}
		if err := g.saveCorpus(batch, texts); err != nil {
			return err
		}
		done += len(batch)
		g.Progress(fmt.Sprintf("articles: %d of %d", done, len(need)))
		if err := g.source.Sleep(ctx, wikibulk.Gap); err != nil {
			return err
		}
	}
	return nil
}

// saveCorpus writes one batch's articles to a file named for the batch.
func (g *gatherer) saveCorpus(batch []string, texts map[string]string) error {
	var b strings.Builder
	z := gzip.NewWriter(&b)
	if err := json.NewEncoder(z).Encode(texts); err != nil {
		return fmt.Errorf("encode articles: %w", err)
	}
	if err := z.Close(); err != nil {
		return fmt.Errorf("compress articles: %w", err)
	}
	sum := sha256.Sum256([]byte(strings.Join(batch, "|")))
	name := "c-" + hex.EncodeToString(sum[:6]) + ".json.gz"
	return saveFile(filepath.Join(g.Dir, corpusDir, name), []byte(b.String()))
}
