package tmdb

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/logutil"
	"github.com/dcadolph/cinatlas/internal/model"
)

// numbersBIN pairs the titles with a recorded filming place with their TMDB
// numbers, eight bytes each: a titleNumber, then the number in the IMDB id,
// both with the lowest byte first. It is in ascending order.
//
//go:embed numbers.bin
var numbersBIN []byte

// numbersEach is how many bytes numbersBIN holds for one title.
const numbersEach = 8

// titleNumber is a TMDB number doubled, plus one for a series. TMDB numbers
// films and series apart, so film 1399 and series 1399 are different titles.
type titleNumber uint32

// numberOf returns the titleNumber of a film or, for model.MediaTV, a series,
// and false for any other medium or a number TMDB cannot have given.
func numberOf(media string, id int) (titleNumber, bool) {
	if id <= 0 || id >= 1<<31 {
		return 0, false
	}
	switch media {
	case "movie":
		return titleNumber(id) * 2, true
	case model.MediaTV:
		return titleNumber(id)*2 + 1, true
	}
	return 0, false
}

// numbers knows the TMDB numbers of titles by IMDB id: the built-in list, and
// those TMDB gave since the start.
type numbers struct {
	// mu guards learned.
	mu sync.RWMutex
	// learned holds the IMDB ids the built-in list does not pair with a number.
	learned map[titleNumber][]string
}

// newNumbers returns a numbers that knows the built-in list.
func newNumbers() *numbers {
	return &numbers{learned: map[titleNumber][]string{}}
}

// listedAt returns the number and the IMDB id of the built-in list's title i.
func listedAt(i int) (titleNumber, uint32) {
	row := numbersBIN[numbersEach*i:]
	return titleNumber(binary.LittleEndian.Uint32(row)), binary.LittleEndian.Uint32(row[4:])
}

// listedTitles returns the IMDB ids the built-in list gives a number.
func listedTitles(number titleNumber) []string {
	n := len(numbersBIN) / numbersEach
	first := sort.Search(n, func(i int) bool { at, _ := listedAt(i); return at >= number })
	var out []string
	for i := first; i < n; i++ {
		at, id := listedAt(i)
		if at != number {
			break
		}
		out = append(out, fmt.Sprintf("tt%07d", id))
	}
	return out
}

// titles returns the IMDB ids with a number.
func (n *numbers) titles(number titleNumber) []string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return append(listedTitles(number), n.learned[number]...)
}

// learn pairs a title with its number. It logs a new pair, so the built-in list
// can take it in, and a number that another title has too.
func (n *numbers) learn(ctx context.Context, imdbID, media string, id int) {
	number, ok := numberOf(media, id)
	if !ok {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	had := append(listedTitles(number), n.learned[number]...)
	if slices.Contains(had, imdbID) {
		return
	}
	n.learned[number] = append(n.learned[number], imdbID)
	log := logutil.FromContext(ctx)
	log.Info("title number learned", "imdbId", imdbID, "media", media, "tmdbId", id)
	if len(had) > 0 {
		log.Warn("titles share a tmdb number", "imdbId", imdbID, "others", had, "media", media, "tmdbId", id)
	}
}

// TitlesNumbered returns the IMDB ids known for the film or, for
// model.MediaTV, the series with a TMDB number. It asks nothing, so a title
// whose number is not known yet is not there.
func (c *HTTPClient) TitlesNumbered(media string, id int) []string {
	number, ok := numberOf(media, id)
	if !ok {
		return nil
	}
	return c.numbers.titles(number)
}

// Unnumbered returns those of the IMDB ids with no known TMDB number, less the
// ones on the built-in list of titles TMDB lacks.
func (c *HTTPClient) Unnumbered(imdbIDs []string) []string {
	known := make(map[uint32]bool, len(numbersBIN)/numbersEach)
	for i := range len(numbersBIN) / numbersEach {
		_, id := listedAt(i)
		known[id] = true
	}
	c.numbers.mu.RLock()
	defer c.numbers.mu.RUnlock()
	learned := map[string]bool{}
	for _, ids := range c.numbers.learned {
		for _, id := range ids {
			learned[id] = true
		}
	}
	var out []string
	for _, imdbID := range imdbIDs {
		id, err := strconv.ParseUint(strings.TrimPrefix(imdbID, "tt"), 10, 32)
		if err == nil && !known[uint32(id)] && !learned[imdbID] && !lackingSet()[imdbID] {
			out = append(out, imdbID)
		}
	}
	return out
}
