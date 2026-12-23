package wikidata

import (
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// adultFailures is how many lookups in a row may fail before the rest of the
// new titles wait for the next refresh.
const adultFailures = 5

// checkedBIN holds the number in the IMDB id of every title adult.txt was made
// from, adult or not, ascending, four bytes each with the lowest first. A
// title outside it is new and has to be asked about.
//
//go:embed checked.bin
var checkedBIN []byte

// adultTXT lists the IMDB id of every title with a recorded filming place
// that TMDB flags adult, one to a line, less the few it flags by mistake.
// TMDB answers that one title at a time, so the answer is kept here.
//
//go:embed adult.txt
var adultTXT string

// imdbIDPattern matches an IMDB title id.
var imdbIDPattern = regexp.MustCompile(`^tt\d{7,}$`)

// adultTitles returns the embedded list as a set. It panics on a malformed
// line, which only an edit to the file can cause.
var adultTitles = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for line := range strings.Lines(adultTXT) {
		id := strings.TrimSuffix(line, "\n")
		if !imdbIDPattern.MatchString(id) {
			panic(fmt.Sprintf("wikidata: malformed adult title %q", line))
		}
		out[id] = true
	}
	return out
})

// dropAdult removes the adult titles from the copy, so no place lists or
// counts them.
func (d *atlasData) dropAdult() {
	adult := adultTitles()
	d.Films = slices.DeleteFunc(d.Films, func(f atlasFilm) bool { return adult[f.IMDBID] })
}

// wasChecked reports whether a title was among those adult.txt was made from.
func wasChecked(imdbID string) bool {
	id, err := strconv.ParseUint(strings.TrimPrefix(imdbID, "tt"), 10, 32)
	if err != nil {
		return false
	}
	at := func(i int) uint64 { return uint64(binary.LittleEndian.Uint32(checkedBIN[4*i:])) }
	n := len(checkedBIN) / 4
	i := sort.Search(n, func(i int) bool { return at(i) >= id })
	return i < n && at(i) == id
}

// AdultFinder tells whether a title is adult.
type AdultFinder interface {
	// Adult reports whether the title is adult, and whether that is settled
	// or should be asked again at the next refresh.
	Adult(ctx context.Context, imdbID string) (adult, settled bool, err error)
}

// AdultFinderFunc adapts a function to the AdultFinder interface.
type AdultFinderFunc func(ctx context.Context, imdbID string) (adult, settled bool, err error)

// Adult calls the underlying function.
func (f AdultFinderFunc) Adult(ctx context.Context, imdbID string) (adult, settled bool, err error) {
	return f(ctx, imdbID)
}

// WithAdultFinder asks f about every title the built-in list does not cover
// and keeps its settled verdicts in the file at path, or nowhere when path is
// empty. A title f cannot answer for stays out until it can.
func WithAdultFinder(f AdultFinder, path string) AtlasOption {
	return func(a *Atlas) { a.adult, a.adultPath = f, path }
}

// checkNew takes out of data the new titles that are adult and those that
// could not be asked about. An id that is not a title's own cannot be asked
// about and stays.
func (a *Atlas) checkNew(ctx context.Context, data *atlasData) {
	if a.adult == nil {
		return
	}
	log := logutil.FromContext(ctx)
	verdicts, err := loadVerdicts(a.adultPath)
	if err != nil {
		log.Warn("adult verdicts load failed: asking again", "err", err)
	}
	known := len(verdicts)
	var asked, adult, held, failures int
	data.Films = slices.DeleteFunc(data.Films, func(f atlasFilm) bool {
		if !imdbIDPattern.MatchString(f.IMDBID) || wasChecked(f.IMDBID) {
			return false
		}
		verdict, ok := verdicts[f.IMDBID]
		if ok {
			return verdict
		}
		if failures >= adultFailures || ctx.Err() != nil {
			held++
			return true
		}
		asked++
		verdict, settled, err := a.adult.Adult(ctx, f.IMDBID)
		if err != nil {
			log.Debug("adult lookup failed", "imdbId", f.IMDBID, "err", err)
			failures++
			held++
			return true
		}
		failures = 0
		if settled {
			verdicts[f.IMDBID] = verdict
		}
		if verdict {
			adult++
		}
		return verdict
	})
	log.Info("atlas new titles checked", "asked", asked, "adult", adult, "held", held)
	if len(verdicts) == known {
		return
	}
	if err := saveVerdicts(a.adultPath, verdicts); err != nil {
		log.Warn("adult verdicts save failed", "err", err)
	}
}

// loadVerdicts reads the saved verdicts by IMDB id. The map is never nil, and
// a missing file is not an error.
func loadVerdicts(path string) (map[string]bool, error) {
	verdicts := map[string]bool{}
	if path == "" {
		return verdicts, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return verdicts, nil
	}
	if err != nil {
		return verdicts, fmt.Errorf("read adult verdicts: %w", err)
	}
	var saved map[string]bool
	if err := json.Unmarshal(raw, &saved); err != nil {
		return verdicts, fmt.Errorf("decode adult verdicts: %w", err)
	}
	maps.Copy(verdicts, saved)
	return verdicts, nil
}

// saveVerdicts writes the verdicts beside path and renames them into place, so
// a crash mid-write never leaves a broken file. An empty path keeps none.
func saveVerdicts(path string, verdicts map[string]bool) error {
	if path == "" {
		return nil
	}
	raw, err := json.Marshal(verdicts)
	if err != nil {
		return fmt.Errorf("encode adult verdicts: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("save adult verdicts: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("save adult verdicts: %w", err)
	}
	return nil
}
