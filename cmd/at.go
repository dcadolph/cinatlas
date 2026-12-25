package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/render"
)

// defaultAtLimit is how many films the at command prints unless told otherwise.
const defaultAtLimit = 25

// runAt reports movies filmed at a named place, most famous first.
func runAt(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("at", &opt)
	limit := fs.Int("limit", defaultAtLimit, "max films to print, 0 for all")
	sortOrder := fs.String("sort", "", "order: fame (default), az, new, old")
	decade := fs.Int("decade", 0, "keep one release decade, such as 1990")
	words, code, ok := parseArgs(fs, &opt, args)
	if !ok {
		return code
	}
	if !knownSort(*sortOrder) {
		fmt.Fprintf(os.Stderr, "cinatlas: unknown --sort %q: use fame, az, new, or old\n", *sortOrder)
		return CodeUsage
	}
	place := strings.TrimSpace(strings.Join(words, " "))
	if place == "" {
		fmt.Fprintln(os.Stderr, "cinatlas at:", ErrNoSubject)
		return CodeUsage
	}
	ctx = logutil.WithLogger(ctx, logutil.New(opt.LogLevel))

	httpClient, direct := newHTTPClients(opt)
	client, code := loadTMDB(httpClient, opt.Region)
	if code != CodeOK {
		return code
	}
	want := *limit
	if want <= 0 {
		want = int(^uint(0) >> 1)
	}
	locator, atlas := newLocator(httpClient, direct, client)
	if err := atlas.Load(); err != nil {
		logutil.FromContext(ctx).Warn("atlas load failed", "err", err)
	}
	result, err := locator.At(ctx, place, locate.AtQuery{
		Limit:  want,
		Sort:   *sortOrder,
		Decade: *decade,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas at:", err)
		return CodeError
	}
	if country := len(result.CountryOnly); country > 0 {
		if result.Total == 0 {
			fmt.Fprintf(os.Stderr, "cinatlas: no film names a place in %q, these name only the country\n", place)
			result.Movies, result.Total = result.CountryOnly, country
		} else {
			fmt.Fprintf(os.Stderr, "cinatlas: %d more name only the country\n", country)
		}
	}
	if result.Total == 0 {
		fmt.Fprintf(os.Stderr, "cinatlas: no films with recorded locations at %q\n", place)
		return CodeNotFound
	}
	if opt.JSON {
		return emit(result.Movies, opt.Pretty)
	}
	if err := render.FilmsAt(os.Stdout, place, result.Movies); err != nil {
		return outputCode(err)
	}
	if len(result.Movies) < result.Total {
		fmt.Fprintf(os.Stderr, "cinatlas: showing %d of %d films, use --limit 0 for all\n",
			len(result.Movies), result.Total)
	}
	return CodeOK
}
