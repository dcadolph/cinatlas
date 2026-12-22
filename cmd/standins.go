package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/standins/gather"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/web"
)

const (
	// defaultStandInsFile is where the stand-in data lives, from the repo root.
	defaultStandInsFile = "internal/standins/standins.json"
	// reviewFile names the list of matched sentences in the work folder.
	reviewFile = "review.tsv"
)

// runStandIns rebuilds the stand-in data from Wikidata, Wikipedia, and TMDB,
// reporting progress on stderr and the counts on stdout.
func runStandIns(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("standins", &opt)
	work := fs.String("work", "", "folder that keeps each stage's answers")
	out := fs.String("out", defaultStandInsFile, "data file to write")
	offline := fs.Bool("offline", false, "read only the articles already in the work folder")
	if err := fs.Parse(args); err != nil {
		return CodeUsage
	}
	if *work == "" {
		fmt.Fprintln(os.Stderr, "cinatlas standins: name a work folder with --work")
		return CodeUsage
	}
	ctx = logutil.WithLogger(ctx, logutil.New(opt.LogLevel))
	client, code := loadTMDB(newHTTPClient(opt), opt.Region)
	if code != CodeOK {
		return code
	}
	result, err := gather.Run(ctx, gather.Config{
		Dir: *work, Offline: *offline, Titles: titleFinder(client), Hand: web.ProvenStandIns(), Wrong: web.WrongPairs(),
		Progress: func(line string) { fmt.Fprintln(os.Stderr, line) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas standins:", err)
		return CodeError
	}
	raw, err := standins.Encode(result.Data)
	if err == nil {
		_, err = standins.Parse(raw)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(*work, reviewFile), reviewTable(result.Readings), 0o644) //nolint:gosec // Public data.
	}
	if err == nil {
		err = os.WriteFile(*out, raw, 0o644) //nolint:gosec // A source file in the repo.
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas standins:", err)
		return CodeError
	}
	counts := map[gather.Outcome]int{}
	for _, r := range result.Readings {
		counts[r.Outcome]++
	}
	_, err = fmt.Fprintf(os.Stdout, "titles that could hold a stand-in: %d\narticles read: %d\npairs in the data: %d\n"+
		"  proven by an article: %d\n  read by hand: %d\nleft out, the plot goes there: %d\n"+
		"left out, the synopsis goes there: %d\nleft out, a more specific pair is proven: %d\n"+
		"left out, not on TMDB: %d\n", result.Titles, result.Read, len(result.Data.Entries), counts[gather.Proven],
		counts[gather.ByHand], counts[gather.InPlot], counts[gather.InOverview], counts[gather.Wider],
		counts[gather.NoTitle])
	return outputCode(err)
}

// titleFinder looks a title up by IMDB id and reads its details, which carry
// the overview and votes a series' search hit lacks.
func titleFinder(client *tmdb.HTTPClient) gather.TitleFinder {
	return gather.TitleFinderFunc(func(ctx context.Context, imdbID string) (*model.Movie, error) {
		hit, err := client.FindByIMDB(ctx, imdbID)
		if err != nil {
			return nil, err
		}
		if hit.Media == model.MediaTV {
			return client.Show(ctx, hit.TMDBID)
		}
		return client.Movie(ctx, hit.TMDBID)
	})
}

// reviewTable lists the readings as tab-separated text, one a line.
func reviewTable(readings []gather.Reading) []byte {
	var b strings.Builder
	b.WriteString("outcome\timdb\tarticle\tfilmed\tplayed\twords\n")
	for _, r := range readings {
		b.WriteString(strings.Join([]string{
			string(r.Outcome), r.IMDBID, r.Article, r.Shot, r.Story, r.Words}, "\t") + "\n")
	}
	return []byte(b.String())
}
