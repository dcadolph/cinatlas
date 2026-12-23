package web

import (
	"slices"

	"github.com/dcadolph/cinatlas/internal/model"
)

// unplacedTitle is one title a person's globe has no pin for.
type unplacedTitle struct {
	// Title is the title's name.
	Title string `json:"title"`
	// Year is the release year, zero when unknown.
	Year int `json:"year,omitempty"`
	// URL is the title's page.
	URL string `json:"url"`
}

// unplacedTitles lists credits by name, leaving out the drawn titles, which
// were shot nowhere.
func unplacedTitles(credits []model.Credit) []unplacedTitle {
	var out []unplacedTitle
	for _, c := range credits {
		if slices.Contains(c.Genres, "Animation") && !documentary(c.Genres) {
			continue
		}
		out = append(out, unplacedTitle{Title: c.Title, Year: c.Year, URL: c.Path()})
	}
	return out
}

// mostlyTV reports whether more than half the credits are series.
func mostlyTV(credits []model.Credit) bool {
	series := 0
	for _, c := range credits {
		if c.Kind == model.MediaTV {
			series++
		}
	}
	return series*2 > len(credits)
}
