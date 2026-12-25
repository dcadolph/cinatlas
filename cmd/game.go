package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dcadolph/cinatlas/internal/game"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/sin"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
)

const (
	// defaultFilmsFile is where the game's film pool lives, from the repo
	// root.
	defaultFilmsFile = "internal/game/films.json"
	// defaultDaysFile is where the days already dealt live.
	defaultDaysFile = "internal/game/days.json"
)

// runGame deals the films of the pool that no day has yet into new days and
// adds them to the days file. The days already there never change, and replays
// that people may have played are written down before the new days. It deals
// nothing while the pool holds a film too explicit for the general pages.
func runGame(ctx context.Context, args []string) int {
	var opt options
	fs := newFlagSet("game", &opt)
	filmsFile := fs.String("films", defaultFilmsFile, "film pool to deal from")
	daysFile := fs.String("days", defaultDaysFile, "days file to extend")
	_, code, ok := parseArgs(fs, &opt, args)
	if !ok {
		return code
	}
	ctx = logutil.WithLogger(ctx, logutil.New(opt.LogLevel))
	client, code := loadTMDB(newHTTPClient(opt), opt.Region)
	if code != CodeOK {
		return code
	}
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, "cinatlas game:", err)
		return CodeError
	}
	raw, err := os.ReadFile(*filmsFile)
	if err != nil {
		return fail(err)
	}
	films, err := game.ParseFilms(raw)
	if err != nil {
		return fail(err)
	}
	if raw, err = os.ReadFile(*daysFile); err != nil {
		return fail(err)
	}
	days, err := game.ParseDays(raw)
	if err != nil {
		return fail(err)
	}
	var explicit []string
	for i, film := range films {
		fmt.Fprintf(os.Stderr, "checking %d of %d: %s\n", i+1, len(films), film.Title)
		if film.Media != "" {
			continue
		}
		themes, err := client.MovieThemes(ctx, film.TMDBID)
		if err != nil {
			return fail(fmt.Errorf("%s: %w", film.Title, err))
		}
		if sin.Explicit(film.TMDBID, themes) {
			explicit = append(explicit, film.Title)
		}
	}
	if len(explicit) > 0 {
		return fail(fmt.Errorf("too explicit for the game: %s", strings.Join(explicit, ", ")))
	}
	longer, err := game.Extend(films, days, game.Newest(time.Now()))
	if err != nil {
		return fail(err)
	}
	if err := wikibulk.WriteFile(*daysFile, encodeDays(longer)); err != nil {
		return fail(err)
	}
	_, err = fmt.Fprintf(os.Stdout, "films in the pool: %d\ndays before: %d\ndays now: %d\n",
		len(films), len(days), len(longer))
	return outputCode(err)
}

// encodeDays writes the days as JSON, one day a line.
func encodeDays(days []game.Day) []byte {
	var b bytes.Buffer
	b.WriteString("[")
	for i, day := range days {
		if i > 0 {
			b.WriteString(",")
		}
		line, _ := json.Marshal(day) //nolint:errchkjson // A list of strings always encodes.
		b.WriteString("\n" + string(line))
	}
	b.WriteString("\n]\n")
	return b.Bytes()
}
