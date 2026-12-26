package web

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// siteURL is the site's public address, which canonical links carry.
	siteURL = "https://cinatlas.com"
	// maxAlsoNamed caps the places a page names as sharing its name.
	maxAlsoNamed = 6
	// describeNames caps the titles or places a page description names.
	describeNames = 3
)

// takesThe matches the place names said with "the" before them, as
// placewatch.js does for countries.
var takesThe = regexp.MustCompile(`^(United |Netherlands$|Philippines$|Bahamas$|Czech Republic$|` +
	`Dominican Republic$|Democratic Republic|Republic of|Gambia$|Maldives$|Comoros$|Central African|` +
	`Isle of )|( Islands| River| Mountains| Desert)$`)

// withThe returns a place's name as a sentence says it: "the Netherlands".
func withThe(name string) string {
	if takesThe.MatchString(name) {
		return "the " + name
	}
	return name
}

// listNames joins names as a sentence does: "A", "A and B", "A, B, and C".
func listNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + ", and " + names[last]
}

// joint returns what goes before the name at index i of count names in a
// sentence, as listNames joins them.
func joint(i, count int) string {
	switch {
	case i == 0:
		return ""
	case count == 2:
		return " and "
	case i == count-1:
		return ", and "
	}
	return ", "
}

// placeDescription is the one line that describes a place page: how many
// titles it lists and the best known of them. A total of zero leaves the
// count out.
func placeDescription(place string, total int, famous []model.Movie) string {
	line := "Movies and series"
	switch {
	case total == 1:
		line = "1 movie or series"
	case total > 1:
		line = model.FormatCount(total) + " movies and series"
	}
	line += " filmed in " + withThe(place)
	var names []string
	for _, m := range famous[:min(len(famous), describeNames)] {
		names = append(names, m.Title)
	}
	if len(names) > 0 {
		line += ", including " + listNames(names)
	}
	return line + "."
}

// titleDescription is the one line that describes a title page: where it was
// filmed, in filmedNames order.
func titleDescription(m *model.Movie) string {
	name := m.Title
	if m.Year > 0 {
		name = fmt.Sprintf("%s (%d)", name, m.Year)
	}
	places := filmedNames(m)
	if len(places) == 0 && m.Animated {
		line := name + " is animated, so it has no filming places."
		var set []string
		for _, l := range m.SetIn {
			set = append(set, l.Name)
		}
		if len(set) > 0 {
			line += " The story is set in " + listNames(firstNames(set)) + "."
		}
		return line
	}
	if len(places) == 0 && slices.ContainsFunc(m.Locations, func(l model.Location) bool { return l.CategoryOnly }) {
		return "Where " + name + " was filmed, by Wikipedia's categories alone."
	}
	if len(places) == 0 && slices.ContainsFunc(m.Locations, func(l model.Location) bool { return l.CountryOnly }) {
		return "Only a country is on record for where " + name + " was filmed."
	}
	if len(places) == 0 {
		return "No filming place is on record yet for " + name + "."
	}
	return "Where " + name + " was filmed: " + listNames(firstNames(places)) + ". With a source for each place."
}

// firstNames returns the first describeNames of places, and how many more
// there are when there are more.
func firstNames(places []string) []string {
	if more := len(places) - describeNames; more == 1 {
		places = append(places[:describeNames:describeNames], "1 more place")
	} else if more > 1 {
		places = append(places[:describeNames:describeNames], fmt.Sprintf("%d more places", more))
	}
	return places
}
