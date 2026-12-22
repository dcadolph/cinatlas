//go:build livecheck

package wikidata

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

func TestLiveRefresh(t *testing.T) {
	dir := os.Getenv("LIVE_DIR")
	b := wikipedia.NewBacking(wikipedia.New(), dir+"/backing.json.gz")
	if err := b.Load(); err != nil {
		t.Fatal(err)
	}
	a := NewAtlas(New(), WithAtlasFile(dir+"/atlas.json.gz"),
		WithWrongPairs([]WrongPair{{"tt0366548", "Q51"}, {"tt0475293", "Q34804"}, {"tt0972534", "Q5083"}}),
		WithBacker(BackerFunc(func(ctx context.Context, claims []SetClaim) ([]SetVerdict, error) {
			in := make([]wikipedia.Claim, len(claims))
			for i, c := range claims {
				in[i] = wikipedia.Claim{Article: c.Article, Wiki: c.Wiki, Place: c.Place, Label: c.Label}
			}
			v, err := b.Backed(ctx, in)
			out := make([]SetVerdict, len(v))
			for i := range v {
				out[i] = SetVerdict{Known: v[i].Known, Backed: v[i].Backed, Named: v[i].Named, Mentioned: v[i].Mentioned}
			}
			return out, err
		})))
	if err := a.Load(); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, cancel := context.WithTimeout(logutil.WithLogger(context.Background(), log), 90*time.Minute)
	defer cancel()
	start := time.Now()
	if err := a.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("refreshed in %v: %d films, %d dropped", time.Since(start), len(a.data.Films), len(a.data.Dropped))
}
