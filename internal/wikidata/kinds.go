package wikidata

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// kindsTSV names in one plain word each kind of place Wikidata records for a
// filming spot: item, word, and Wikidata's own name for it. Asking Wikidata
// which kinds fall under which takes nearly its whole time limit, so the
// answer is kept here. A kind that is not listed has no word.
//
//go:embed kinds.tsv
var kindsTSV string

// kindRank orders the words for places that hold other places, the most telling
// first. Every other word is for a single thing, such as a ship.
var kindRank = map[string]int{
	"country": 1, "city": 2, "town": 3, "neighborhood": 4, "island": 5,
	"former municipality": 6, "municipality": 7, "borough": 8, "district": 9, "parish": 10,
	"council area": 11, "county": 12, "department": 13, "prefecture": 14, "canton": 15,
	"province": 16, "state": 17, "territory": 18, "historical region": 19, "region": 20,
	"mountains": 21, "desert": 22, "valley": 23, "forest": 24,
}

// kinds returns the embedded table by item. It panics on a malformed line,
// which only an edit to the file can cause.
var kinds = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(kindsTSV) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) != 3 || !itemIDPattern.MatchString(fields[0]) || fields[1] == "" {
			panic(fmt.Sprintf("wikidata: malformed kind %q", line))
		}
		out[fields[0]] = fields[1]
	}
	return out
})

// kindSlugs returns every word for a kind as an address spells it, the longest
// first, so "historical-region" is tried before "region".
var kindSlugs = sync.OnceValue(func() []string {
	words := map[string]bool{}
	for _, word := range kinds() {
		words[fold.Slug(word)] = true
	}
	return slices.SortedFunc(maps.Keys(words), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})
})

// oneThing reports whether a kind is a single thing, such as a ship or a
// studio, and not a place that holds others. An unknown kind is not.
func oneThing(kind string) bool {
	return kind != "" && kindRank[kind] == 0
}

// betterKind returns the word that says more of a spot recorded as both: a
// city that is also a port is a city. Of two single things the word first in
// the alphabet wins, so the order of an answer never decides.
func betterKind(a, b string) string {
	switch ra, rb := kindRank[a], kindRank[b]; {
	case a == "" || b == "":
		return a + b
	case ra != 0 && rb != 0 && ra > rb, ra == 0 && rb != 0:
		return b
	case ra == 0 && rb == 0 && (a == "building" || b < a && b != "building"):
		return b
	}
	return a
}

// lastKinds returns each spot's kind from the copy in use, for a refresh
// whose own pull of them failed.
func (a *Atlas) lastKinds() map[string]string {
	out := map[string]string{}
	data := a.loaded()
	if data == nil {
		return out
	}
	for _, s := range data.Spots {
		if s.Kind != "" && len(s.Within) > 0 {
			out[s.Within[0]] = s.Kind
		}
	}
	return out
}
