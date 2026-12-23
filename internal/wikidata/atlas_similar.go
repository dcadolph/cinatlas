package wikidata

import (
	"slices"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/fold"
)

const (
	// shortestTypo is the fewest letters a name needs before a near miss of
	// it means anything.
	shortestTypo = 4
	// longName is the letters a name needs before two wrong ones still leave
	// it recognizable.
	longName = 8
)

// Similar returns up to n places with at least atLeast titles whose names are
// a slip or two from a typed one, most filmed first. Only the closest spelling
// counts, so a name one letter off hides those two letters off. A typed name
// with a region, such as "Pittsburg, Pennsylvania", is held against the
// places' names with theirs.
func (a *Atlas) Similar(name string, atLeast, n int) []Address {
	data := a.loaded()
	if data == nil {
		return nil
	}
	return data.addresses.similar(name, atLeast, n)
}

// similar finds the places whose names are close to a typed one.
func (b addressBook) similar(name string, atLeast, n int) []Address {
	typed := fold.Name(name)
	best := allowedTypos(typed)
	if best == 0 {
		return nil
	}
	var at []int32
	// consider keeps the places of one folded name when it is close enough.
	consider := func(label string, places ...int32) {
		allowed := min(best, allowedTypos(label))
		gap := utf8.RuneCountInString(label) - utf8.RuneCountInString(typed)
		if gap > allowed || -gap > allowed {
			return
		}
		away := fold.Distance(typed, label)
		if away > allowed {
			return
		}
		places = slices.DeleteFunc(slices.Clone(places), func(i int32) bool { return b.all[i].Films < atLeast })
		if len(places) == 0 {
			return
		}
		if away < best {
			best, at = away, nil
		}
		at = append(at, places...)
	}
	if _, _, qualified := cutQualifier(name); qualified {
		for i, addr := range b.all {
			consider(fold.Name(addr.Name), int32(i))
		}
	} else {
		for label, places := range b.byLabel {
			consider(label, places...)
		}
	}
	// The address list runs from the most filmed place down.
	slices.Sort(at)
	at = slices.Compact(at)
	out := make([]Address, 0, min(len(at), n))
	for _, i := range at[:min(len(at), n)] {
		out = append(out, b.all[i])
	}
	return out
}

// allowedTypos is how many wrong letters a name of its length can hold and
// still be recognized.
func allowedTypos(name string) int {
	switch n := utf8.RuneCountInString(name); {
	case n < shortestTypo:
		return 0
	case n < longName:
		return 1
	}
	return 2
}
