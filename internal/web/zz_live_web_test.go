//go:build livecheck

package web

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/wikidata"
)

func TestLivePins(t *testing.T) {
	dir := os.Getenv("LIVE_DIR")
	a := wikidata.NewAtlas(wikidata.New(), wikidata.WithAtlasFile(dir+"/atlas.json.gz"))
	if err := a.Load(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var b strings.Builder
	for _, spot := range homePool() {
		var films []wikidata.Film
		var err error
		for try := 0; try < 8; try++ {
			if films, err = a.FilmsAt(ctx, spot.Name); err == nil || !strings.Contains(err.Error(), "429") {
				break
			}
			time.Sleep(time.Duration(30*(try+1)) * time.Second)
		}
		if err != nil {
			t.Fatal(err)
		}
		dropped, err := a.DroppedAt(ctx, spot.Name)
		if err != nil {
			t.Fatal(err)
		}
		listed := map[string]bool{}
		for _, f := range films {
			listed[titleKey(f.Title)] = true
		}
		var missing []string
		for _, f := range spot.Films {
			if !listed[titleKey(f)] {
				missing = append(missing, f)
			}
		}
		fmt.Fprintf(&b, "%s\tfilms=%d\tset=%d\tanimated=%d\twrong=%d\tmissing=%s\n", spot.Name, len(films),
			dropped[wikidata.DropSet], dropped[wikidata.DropAnimated], dropped[wikidata.DropWrong],
			strings.Join(missing, "; "))
	}
	if err := os.WriteFile(dir+"/pins.tsv", []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
