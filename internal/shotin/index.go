package shotin

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// sourceBits is how much of a packed source names the category. The bits above
// hold its backing.
const sourceBits = 14

// Hit is one filming place of a title and the category that records it.
type Hit struct {
	// Place is the filming place.
	Place Place
	// Source is the category.
	Source Source
	// Backing says what the title's article makes of it.
	Backing Backing
	// Then is the earlier name the title's article gives the place, empty when
	// it uses today's.
	Then string
}

// Index answers which places a title's categories name. It holds a few bytes
// a title, and is safe for concurrent use.
type Index struct {
	// places lists every place.
	places []Place
	// sources lists every category.
	sources []Source
	// ids lists the titles' IMDB numbers in order.
	ids []uint32
	// starts holds where each title's sources start in at, and one end more.
	starts []uint32
	// at lists the titles' sources, one title after another, each with its
	// backing above sourceBits.
	at []uint16
	// then holds the few earlier names, by title and source.
	then map[thenKey]string
}

// thenKey names one source of one title.
type thenKey struct {
	// id is the title's IMDB number.
	id uint32
	// source indexes the index's sources.
	source uint16
}

// Default returns the index of the data built into the program. The data is
// checked by the tests, so data that does not parse is a developer error.
var Default = sync.OnceValue(func() *Index {
	x, err := NewIndex(Embedded())
	if err != nil {
		panic(err)
	}
	return x
})

// NewIndex reads a data file into an index.
func NewIndex(r io.Reader) (*Index, error) {
	x := &Index{then: map[thenKey]string{}}
	type row struct {
		// id is the title's IMDB number.
		id uint32
		// from and to bound the title's sources in at.
		from, to uint32
	}
	var rows []row
	var at []uint16
	err := Read(r, func(h Header) error {
		if len(h.Sources) > 1<<sourceBits {
			return fmt.Errorf("%w: %d categories are more than an index holds", ErrParse, len(h.Sources))
		}
		x.places, x.sources = h.Places, h.Sources
		return nil
	}, func(t Title) error {
		id, ok := number(t.IMDBID)
		if !ok {
			return fmt.Errorf("%w: %q is not a title id", ErrParse, t.IMDBID)
		}
		from := uint32(len(at)) //nolint:gosec // Far below the limit.
		for i, s := range t.Sources {
			at = append(at, uint16(s)|uint16(t.BackingOf(i))<<sourceBits) //nolint:gosec // Bounded by the checks in Read.
		}
		for i, then := range t.Then {
			x.then[thenKey{id, uint16(t.Sources[i])}] = then //nolint:gosec // Bounded by the checks in Read.
		}
		rows = append(rows, row{id: id, from: from, to: uint32(len(at))}) //nolint:gosec // Far below the limit.
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	x.at = make([]uint16, 0, len(at))
	for i, r := range rows {
		if i > 0 && r.id == rows[i-1].id {
			return nil, fmt.Errorf("%w: title %d is listed twice", ErrParse, r.id)
		}
		x.ids = append(x.ids, r.id)
		x.starts = append(x.starts, uint32(len(x.at))) //nolint:gosec // Far below the limit.
		x.at = append(x.at, at[r.from:r.to]...)
	}
	x.starts = append(x.starts, uint32(len(x.at))) //nolint:gosec // Far below the limit.
	x.ids, x.starts = slices.Clip(x.ids), slices.Clip(x.starts)
	return x, nil
}

// number returns the number in an IMDB title id such as tt0133093.
func number(imdbID string) (uint32, bool) {
	digits, ok := strings.CutPrefix(imdbID, "tt")
	n, err := strconv.ParseUint(digits, 10, 32)
	return uint32(n), ok && err == nil
}

// For returns the places a title's categories name.
func (x *Index) For(imdbID string) []Hit {
	id, ok := number(imdbID)
	if !ok {
		return nil
	}
	n, found := slices.BinarySearch(x.ids, id)
	if !found {
		return nil
	}
	at := x.at[x.starts[n]:x.starts[n+1]]
	out := make([]Hit, len(at))
	for i, s := range at {
		n := s & (1<<sourceBits - 1)
		source := x.sources[n]
		out[i] = Hit{Place: x.places[source.Place], Source: source, Backing: Backing(s >> sourceBits),
			Then: x.then[thenKey{id, n}]}
	}
	return out
}
