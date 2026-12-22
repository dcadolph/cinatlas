//go:build livecheck

package wikidata

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

var equivQueries = []string{atlasFilmsQuery, atlasFilmLabelsQuery, atlasSpotLabelsQuery, atlasDatesQuery,
	atlasSeriesQuery, atlasAncestryQuery, atlasSettingsQuery, atlasSettingAncestryQuery, atlasArticlesQuery,
	atlasSpotArticlesQuery, atlasAnimatedQuery, atlasNonfictionQuery, atlasOwnArticlesQuery}

func TestLiveRecord(t *testing.T) {
	dir := os.Getenv("RAW_DIR")
	for i, q := range equivQueries {
		form := url.Values{"query": {q}, "format": {"json"}}
		req, _ := http.NewRequest(http.MethodPost, New().endpoint, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/sparql-results+json")
		req.Header.Set("User-Agent", userAgent)
		resp, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("pull %d: %v %v", i, err, resp)
		}
		f, _ := os.Create(fmt.Sprintf("%s/%02d.json", dir, i))
		n, err := io.Copy(f, resp.Body)
		_ = resp.Body.Close()
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("pull %d: %d bytes", i, n)
	}
}

func TestEquivRefresh(t *testing.T) {
	dir := os.Getenv("RAW_DIR")
	out := os.Getenv("OUT_DIR")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q := r.Form.Get("query")
		for i, known := range equivQueries {
			if q == known {
				http.ServeFile(w, r, fmt.Sprintf("%s/%02d.json", dir, i))
				return
			}
		}
		_, _ = w.Write([]byte(`{"results":{"bindings":[]}}`))
	}))
	defer srv.Close()
	claims, _ := os.Create(out + "/claims.txt")
	defer claims.Close()
	a := NewAtlas(New(WithEndpoint(srv.URL)), WithAtlasPullClient(srv.Client()), WithAtlasFile(out+"/atlas.json.gz"),
		WithWrongPairs([]WrongPair{{"tt0366548", "Q51"}, {"tt0475293", "Q34804"}, {"tt0972534", "Q5083"}}),
		WithBacker(BackerFunc(func(_ context.Context, cs []SetClaim) ([]SetVerdict, error) {
			v := make([]SetVerdict, len(cs))
			for i, c := range cs {
				fmt.Fprintf(claims, "%s\t%s\t%s\t%s\n", c.Article, c.Wiki, c.Place, c.Label)
				h := fnv.New32a()
				h.Write([]byte(c.Article + c.Place))
				v[i] = SetVerdict{Known: true, Backed: h.Sum32()%3 == 0}
			}
			return v, nil
		})))
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == "time" {
			return slog.Attr{}
		}
		return a
	}}))
	if err := a.Refresh(logutil.WithLogger(context.Background(), log)); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(out + "/atlas.json.gz")
	zr, _ := gzip.NewReader(f)
	var data map[string]any
	if err := json.NewDecoder(zr).Decode(&data); err != nil {
		t.Fatal(err)
	}
	data["built"] = ""
	b, _ := json.Marshal(data)
	_ = os.WriteFile(out+"/atlas.json", b, 0o644)
}
