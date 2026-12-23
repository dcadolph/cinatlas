package wikidata

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
)

// divisionsTSV lists every country, and the states, provinces, and
// territories people name a town by: item, name, for a division the country
// it is part of, and the continent, which a division gives only when it is not
// its country's. It is fixed so that a place's address never moves when a
// source answers differently.
//
//go:embed divisions.tsv
var divisionsTSV string

// division is one country, or one division of a country.
type division struct {
	// name is the everyday name.
	name string
	// country is the item of the country a division is part of, empty for a
	// country.
	country string
	// continent is the continent's name, empty for a division on its
	// country's.
	continent string
}

// divisions returns the embedded table by item. It panics on a malformed
// line, which only an edit to the file can cause.
var divisions = sync.OnceValue(func() map[string]division {
	out := map[string]division{}
	for line := range strings.Lines(divisionsTSV) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(fields) != 4 || !itemIDPattern.MatchString(fields[0]) || fields[1] == "" {
			panic(fmt.Sprintf("wikidata: malformed division %q", line))
		}
		out[fields[0]] = division{name: fields[1], country: fields[2], continent: fields[3]}
	}
	return out
})

// IsCountry reports whether a place is a country, by its Wikidata item, or by
// its name when the item is unknown.
func IsCountry(item, name string) bool {
	if item == "" {
		return isCountry(name)
	}
	d, ok := divisions()[item]
	return ok && d.country == ""
}

// regionOf names the state or country people place a spot in, given the
// places it lies within: "Texas" for Austin, "France" for Paris. It is empty
// when the spot is in none of them or straddles two.
func regionOf(within []string) string {
	var state, country string
	states, countries := 0, 0
	for _, item := range within {
		d, ok := divisions()[item]
		switch {
		case !ok:
		case d.country != "":
			state = d.name
			states++
		default:
			country = d.name
			countries++
		}
	}
	switch {
	case states == 1:
		return state
	case states == 0 && countries == 1:
		return country
	}
	return ""
}

// countryOf returns the item of the country a place is in and the name of its
// continent, given the places it lies within, itself included. Both are empty
// when the place is in no country or straddles two.
func countryOf(within []string) (country, continent string) {
	for _, item := range within {
		d, ok := divisions()[item]
		if !ok {
			continue
		}
		in := d.country
		if in == "" {
			in = item
		}
		if country != "" && country != in {
			return "", ""
		}
		country = in
		if d.country != "" && d.continent != "" {
			continent = d.continent
		}
	}
	if continent == "" {
		continent = divisions()[country].continent
	}
	return country, continent
}
