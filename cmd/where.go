package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/render"
	"github.com/dcadolph/cinatlas/internal/standins"
)

// runWhere reports where a movie was filmed and where its story is set.
func runWhere(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("where", &opt)
	words, code, ok := parseArgs(fs, &opt, args)
	if !ok {
		return code
	}
	title := strings.TrimSpace(strings.Join(words, " "))
	if title == "" {
		fmt.Fprintln(os.Stderr, "cinatlas where:", ErrNoSubject)
		return CodeUsage
	}
	log := logutil.New(opt.LogLevel)
	ctx = logutil.WithLogger(ctx, log)

	httpClient, direct := newHTTPClients(opt)
	client, code := loadTMDB(httpClient, opt.Region)
	if code != CodeOK {
		return code
	}
	movie, code := resolveMovie(ctx, client, title, opt.TV)
	if code != CodeOK {
		return code
	}
	locator, _ := newLocator(httpClient, direct, client)
	if movie.IMDBID == "" {
		log.Warn("no imdb id for title, cannot resolve locations", "title", movie.Title)
	} else if located, err := locator.Locate(ctx, movie.IMDBID); err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas where: location lookup failed:", err)
		return CodeError
	} else {
		movie.Locations = located.Filming
		movie.SetIn = located.SetIn
	}
	standins.Default().Attach(movie)
	result := whereResult(movie)
	if opt.JSON {
		return emit(result, opt.Pretty)
	}
	return outputCode(render.Where(os.Stdout, result))
}

// whereResult is the location-focused view the where command prints.
func whereResult(m *model.Movie) model.Movie {
	return model.Movie{
		TMDBID:           m.TMDBID,
		IMDBID:           m.IMDBID,
		Media:            m.Media,
		Series:           m.Series,
		Title:            m.Title,
		Year:             m.Year,
		Locations:        m.Locations,
		SetIn:            m.SetIn,
		StandIns:         m.StandIns,
		IMDBURL:          m.IMDBURL,
		IMDBLocationsURL: m.IMDBLocationsURL,
	}
}
