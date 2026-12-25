package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/render"
)

// runCast reports the billed cast of a movie.
func runCast(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("cast", &opt)
	words, code, ok := parseArgs(fs, &opt, args)
	if !ok {
		return code
	}
	title := strings.TrimSpace(strings.Join(words, " "))
	if title == "" {
		fmt.Fprintln(os.Stderr, "cinatlas cast:", ErrNoSubject)
		return CodeUsage
	}
	ctx = logutil.WithLogger(ctx, logutil.New(opt.LogLevel))

	client, code := loadTMDB(newHTTPClient(opt), opt.Region)
	if code != CodeOK {
		return code
	}
	movie, code := resolveMovie(ctx, client, title, opt.TV)
	if code != CodeOK {
		return code
	}
	result := castResult(movie)
	if opt.JSON {
		return emit(result, opt.Pretty)
	}
	return outputCode(render.Cast(os.Stdout, result))
}

// castResult is the cast-focused view the cast command prints.
func castResult(m *model.Movie) model.Movie {
	return model.Movie{
		TMDBID:     m.TMDBID,
		IMDBID:     m.IMDBID,
		Media:      m.Media,
		Series:     m.Series,
		Title:      m.Title,
		Year:       m.Year,
		Director:   m.Director,
		DirectorID: m.DirectorID,
		Cast:       m.Cast,
		IMDBURL:    m.IMDBURL,
	}
}
