// Package sameplace lists the Wikidata records the site gives as another: one
// place recorded twice, where each line names the source that says the two are
// the same, and private homes, which go to their town. Both are kept by hand.
package sameplace

import (
	"slices"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// Pair is one place that Wikidata records twice.
type Pair struct {
	// Goes is the item id of the record the site leaves out.
	Goes string
	// Stays is the item id of the record that takes its titles.
	Stays string
	// Name is the name of the record that stays.
	Name string
	// Lat is the latitude of the record that stays, in decimal degrees.
	Lat float64
	// Lon is the longitude of the record that stays, in decimal degrees.
	Lon float64
	// Names lists the names of the record that goes, its own label first.
	// Typing one finds the place.
	Names []string
	// Slugs lists the addresses the two records had while they were apart.
	Slugs []string
	// Source links what says the two are one place.
	Source string
}

// pairs is the hand list.
var pairs = []Pair{{
	Goes: "Q24075247", Stays: "Q101546977", Name: "Trilith Studios", Lat: 33.472408, Lon: -84.51321,
	Names:  []string{"Pinewood Atlanta Studios", "Pinewood Atlanta"},
	Slugs:  []string{"pinewood-atlanta-studios-georgia", "trilith-studios-united-states"},
	Source: "https://en.wikipedia.org/wiki/Trilith_Studios",
}, {
	Goes: "Q98057711", Stays: "Q5755426", Name: "Casa del Cine", Lat: 36.85176, Lon: -2.4408,
	Names:  []string{"Cortijo Romero"},
	Slugs:  []string{"cortijo-romero-spain"},
	Source: "https://es.wikipedia.org/wiki/Casa_del_Cine",
}, {
	Goes: "Q18887912", Stays: "Q16683162", Name: "Warner Bros. Studios, Burbank", Lat: 34.148697, Lon: -118.337561,
	Names:  []string{"Warner Brothers Burbank Studios"},
	Slugs:  []string{"warner-brothers-burbank-studios-california", "warner-bros-studios-burbank-california"},
	Source: "https://en.wikipedia.org/wiki/Warner_Bros._Studios_Burbank",
}}

// All returns every pair.
func All() []Pair {
	return slices.Clone(pairs)
}

// Find returns the pair whose record that goes is item, homes included.
func Find(item string) (Pair, bool) {
	for _, list := range [][]Pair{pairs, homes} {
		if at := slices.IndexFunc(list, func(p Pair) bool { return p.Goes == item }); at >= 0 {
			return list[at], true
		}
	}
	return Pair{}, false
}

// Of returns the item id of the record that stays for item, which is item
// itself for a place recorded once that is no home.
func Of(item string) string {
	if p, ok := Find(item); ok {
		return p.Stays
	}
	return item
}

// Named returns the item id of the place whose record that goes has the name,
// or "" for none.
func Named(name string) string {
	key := fold.Name(name)
	for _, p := range pairs {
		if slices.ContainsFunc(p.Names, func(n string) bool { return fold.Name(n) == key }) {
			return p.Stays
		}
	}
	return ""
}
