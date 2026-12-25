// Package cmd holds command dispatch, flags, and output for the cinatlas CLI.
package cmd

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/jsonutil"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// usageText is the top-level help shown for help and misuse.
const usageText = `cinatlas - quick movie facts

Usage:
  cinatlas <command> [flags] <subject>

Commands:
  where    Where a movie was filmed
  at       Movies filmed at a place
  doubles  Films shot here and set elsewhere (--played-by to flip it)
  cast     Who is in a movie
  watch    Where a movie is streaming right now
  films    What else a person was in or directed
  who      Identify a person and their notable roles
  fit      Films that fit your family (--profile <payload> or --ceiling <rating>)
  serve    Run the cinatlas website locally (--addr, default 127.0.0.1:8878)
  prompts  Fill the home page prompt pools from live data (--out, default internal/web/prompts.toml)
  standins Rebuild the proven stand-ins the site ships with (--work <folder>)
  shotin   Rebuild the filming places read from Wikipedia's categories (--work <folder>)
  game     Deal the daily game's new films into days (--films, --days)
  version  Print the build version
  help     Show this help

Flags:
  --json              Output JSON instead of human-readable text
  --pretty            Indent JSON output (with --json)
  --refresh           Bypass cached responses and refetch
  --region string     Country for watch availability (default "US")
  --services string   Your streaming services, comma-separated, to tag what you own
  --tv                Treat the subject as a television series (where, cast, watch)
  --log-level string  Stderr log level: debug, info, warn, error (default "info")

Environment:
  CINATLAS_TMDB_KEY   TMDB API key, required for data commands
  CINATLAS_DDTD_KEY   DoesTheDogDie API key, enables fit content checks (serve)
  CINATLAS_JSON       Set to 1 or true to output JSON by default
  CINATLAS_PRETTY     Set to 1 or true to indent JSON output
  CINATLAS_REGION     Default country for watch availability (default "US")
  CINATLAS_SERVICES   Your streaming services, comma-separated
  CINATLAS_LOG_LEVEL  Default stderr log level
  CINATLAS_CACHE_DIR  Response cache directory (default: OS user cache dir)
  CINATLAS_CACHE_TTL  Cache freshness window as a Go duration (default "24h")
  CINATLAS_CACHE_MAX_MB  Cache size cap in megabytes, 0 for no cap (default 512)
`

// options holds flags common to every command.
type options struct {
	// JSON emits machine JSON instead of human-readable text when true.
	JSON bool
	// Pretty indents JSON output when true.
	Pretty bool
	// Refresh bypasses cached responses and refetches when true.
	Refresh bool
	// LogLevel sets stderr verbosity.
	LogLevel string
	// Region is the two-letter country for watch availability.
	Region string
	// Services is the comma-separated list of streaming services the viewer
	// subscribes to, used to tag what they can already watch.
	Services string
	// TV makes title commands look up a television series instead of a film.
	TV bool
}

// newFlagSet returns a flag set preloaded with the common flags and env defaults.
func newFlagSet(name string, opt *options) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.BoolVar(&opt.JSON, "json", envBool("CINATLAS_JSON"), "output JSON instead of text")
	fs.BoolVar(&opt.Pretty, "pretty", envBool("CINATLAS_PRETTY"), "indent JSON output")
	fs.BoolVar(&opt.Refresh, "refresh", false, "bypass cached responses and refetch")
	fs.StringVar(&opt.LogLevel, "log-level", envOr("CINATLAS_LOG_LEVEL", "info"), "stderr log level")
	fs.StringVar(&opt.Region, "region", envOr("CINATLAS_REGION", "US"), "country for watch availability")
	fs.StringVar(&opt.Services, "services", os.Getenv("CINATLAS_SERVICES"), "your streaming services, comma-separated")
	fs.BoolVar(&opt.TV, "tv", false, "treat the subject as a television series")
	return fs
}

// parseArgs reads flags from args, before or after the words of the subject,
// and returns the words. Everything after a bare -- is a word. When ok is
// false the command ends with code: help was asked for, or a flag is wrong.
func parseArgs(fs *flag.FlagSet, opt *options, args []string) (words []string, code int, ok bool) {
	for {
		err := fs.Parse(args)
		if errors.Is(err, flag.ErrHelp) {
			return nil, CodeOK, false
		}
		if err != nil {
			return nil, CodeUsage, false
		}
		rest := fs.Args()
		if at := len(args) - len(rest); at > 0 && args[at-1] == "--" {
			words = append(words, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		words, args = append(words, rest[0]), rest[1:]
	}
	if !logutil.KnownLevel(opt.LogLevel) {
		fmt.Fprintf(os.Stderr, "cinatlas: unknown log level %q: use debug, info, warn, or error\n", opt.LogLevel)
		return nil, CodeUsage, false
	}
	return words, CodeOK, true
}

// knownSort reports whether order is one the listing commands take. Empty is
// fame.
func knownSort(order string) bool {
	return slices.Contains([]string{"", locate.SortFame, locate.SortAZ, locate.SortNew, locate.SortOld}, order)
}

// emit writes v to stdout as JSON and returns the success code.
func emit(v any, pretty bool) int {
	b, err := jsonutil.Marshal(v, pretty)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas: encode output:", err)
		return CodeError
	}
	_, err = fmt.Fprintln(os.Stdout, string(b))
	return outputCode(err)
}

// outputCode reports a failed stdout write on stderr and returns the matching exit code.
func outputCode(err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas: write output:", err)
		return CodeError
	}
	return CodeOK
}

// loadTMDB builds a TMDB client from the environment key, using the given HTTP
// client and watch-availability region. On misconfiguration it names the
// variable to set and returns a config code.
func loadTMDB(h *http.Client, region string) (*tmdb.HTTPClient, int) {
	client, err := tmdb.New(os.Getenv("CINATLAS_TMDB_KEY"),
		tmdb.WithHTTPClient(h), tmdb.WithRegion(region))
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas: set CINATLAS_TMDB_KEY to a TMDB API key from themoviedb.org")
		return nil, CodeConfig
	}
	return client, CodeOK
}

// loadDDTD builds the optional DoesTheDogDie trigger source from the environment
// key, nil when unset or unusable so fit content checks degrade to unverified.
func loadDDTD(opt options, log *slog.Logger) ddd.TriggerSource {
	key := os.Getenv("CINATLAS_DDTD_KEY")
	if key == "" {
		log.Info("CINATLAS_DDTD_KEY not set: fit content checks disabled")
		return nil
	}
	client, err := ddd.New(key, ddd.WithHTTPClient(newTriggerHTTPClient(opt)))
	if err != nil {
		log.Warn("doesthedogdie client init failed: fit content checks disabled", "err", err)
		return nil
	}
	return client
}

// envOr returns the environment value for key, or def when unset.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envBool reports whether the environment value for key parses as true.
func envBool(key string) bool {
	b, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv(key)))
	return b
}
