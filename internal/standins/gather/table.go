package gather

import (
	"context"
	"fmt"
	"io"
	"net/url"
)

// table runs a query and returns its answer as tab-separated text.
func (g *gatherer) table(ctx context.Context, query string) ([]byte, error) {
	var out []byte
	err := g.source.Post(ctx, g.source.Wikidata, "text/tab-separated-values", url.Values{"query": {query}},
		func(r io.Reader) error {
			var err error
			if out, err = io.ReadAll(r); err != nil {
				return fmt.Errorf("read table: %w", err)
			}
			_, err = parsePairs(out)
			return err
		})
	return out, err
}
