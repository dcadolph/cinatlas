// Package render writes human-readable views of cinatlas results to a writer.
package render

import (
	"io"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

// Cast writes a title, its director or a series' creators, and the billed cast.
func Cast(w io.Writer, m model.Movie) error {
	p := newPrinter(w)
	writeTitle(p, m)
	if m.Series != nil && len(m.Series.Creators) > 0 {
		p.printf("Created by %s\n", strings.Join(m.Series.Creators, ", "))
	}
	if m.Director != "" {
		p.printf("Directed by %s\n", m.Director)
	}
	if len(m.Cast) > 0 {
		p.println("Cast:")
		for _, c := range m.Cast {
			if c.Character != "" {
				p.printf("  %s as %s\n", c.Name, c.Character)
			} else {
				p.printf("  %s\n", c.Name)
			}
		}
	}
	writeIMDB(p, m.IMDBURL)
	return p.err
}

// Watch writes where a movie streams now in its region, grouped by whether
// access is included in a subscription or costs extra.
func Watch(w io.Writer, m model.Movie) error {
	p := newPrinter(w)
	writeTitle(p, m)
	region := m.WatchRegion
	if region == "" {
		region = "your region"
	}
	if m.WatchUnknown {
		p.printf("Streaming info for %s is unavailable right now. Try again in a minute.\n", region)
		writeIMDB(p, m.IMDBURL)
		return p.err
	}
	if len(m.Availability) == 0 {
		p.printf("Not streaming in %s right now.\n", region)
		if m.WatchURL != "" {
			p.printf("Check watch options: %s\n", m.WatchURL)
		}
		writeIMDB(p, m.IMDBURL)
		return p.err
	}
	p.printf("Streaming in %s:\n", region)
	writeAvailability(p, "Included", m.Availability, true)
	writeAvailability(p, "Rent or buy", m.Availability, false)
	if m.WatchURL != "" {
		p.printf("All watch options: %s\n", m.WatchURL)
	}
	writeIMDB(p, m.IMDBURL)
	return p.err
}

// writeAvailability writes a heading and the availability entries matching the
// included filter, marking services the viewer owns. It writes nothing when no
// entry matches.
func writeAvailability(p *printer, heading string, av []model.Availability, included bool) {
	var lines []model.Availability
	for _, a := range av {
		if a.Included() == included {
			lines = append(lines, a)
		}
	}
	if len(lines) == 0 {
		return
	}
	p.printf("%s:\n", heading)
	for _, a := range lines {
		mark := ""
		if a.Owned {
			mark = " ✓ you have this"
		}
		p.printf("  %s (%s)%s\n", a.Provider, a.KindLabel(), mark)
	}
}

// Where writes a movie's filming locations and settings with map links.
func Where(w io.Writer, m model.Movie) error {
	p := newPrinter(w)
	writeTitle(p, m)
	if len(m.Locations) == 0 {
		p.println("No filming locations found.")
		if m.IMDBLocationsURL != "" {
			p.printf("Check IMDB: %s\n", m.IMDBLocationsURL)
		}
	} else {
		p.println("Filmed in:")
		for _, loc := range m.Locations {
			label := loc.Name
			if loc.Source != "" {
				label += " [" + loc.Source + "]"
			}
			if loc.MapsURL != "" {
				p.printf("  %s  %s\n", label, loc.MapsURL)
			} else {
				p.printf("  %s\n", label)
			}
		}
	}
	if len(m.SetIn) > 0 {
		p.println("Set in:")
		for _, loc := range m.SetIn {
			p.printf("  %s\n", loc.Name)
		}
	}
	if len(m.StandIns) > 0 {
		p.println("Set in one place, filmed in another:")
		for _, s := range m.StandIns {
			if len(s.Nearby) > 0 {
				p.printf("  Set in %s, filmed in %s, %s from %s\n", s.Story(), s.Shot.Name, model.FormatKM(s.KM), s.Played.Name)
				continue
			}
			p.printf("  Set in %s, filmed in %s, %s away\n", s.Played.Name, s.Shot.Name, model.FormatKM(s.KM))
		}
	}
	writeIMDB(p, m.IMDBURL)
	return p.err
}

// FilmsAt writes the movies filmed at a place, newest first.
func FilmsAt(w io.Writer, place string, movies []model.Movie) error {
	p := newPrinter(w)
	p.printf("Filmed at %s:\n", place)
	for _, m := range movies {
		year := "----"
		if m.Year > 0 {
			year = strconv.Itoa(m.Year)
		}
		if m.IMDBURL != "" {
			p.printf("  %s  %s  %s\n", year, m.Title, m.IMDBURL)
		} else {
			p.printf("  %s  %s\n", year, m.Title)
		}
	}
	return p.err
}

// Person writes a person's name, notable department, and filmography.
func Person(w io.Writer, person model.Person) error {
	p := newPrinter(w)
	if person.KnownFor != "" {
		p.printf("%s (%s)\n", person.Name, person.KnownFor)
	} else {
		p.println(person.Name)
	}
	for _, c := range person.Credits {
		year := "----"
		if c.Year > 0 {
			year = strconv.Itoa(c.Year)
		}
		if role := creditRole(c); role != "" {
			p.printf("  %s  %s (%s)\n", year, c.Title, role)
		} else {
			p.printf("  %s  %s\n", year, c.Title)
		}
	}
	writeIMDB(p, person.IMDBURL)
	return p.err
}

// creditRole returns the crew job when present, otherwise the played character.
func creditRole(c model.Credit) string {
	if c.Job != "" {
		return c.Job
	}
	return c.Character
}

// writeTitle writes a title with its year, or a series with its run of years,
// when known.
func writeTitle(p *printer, m model.Movie) {
	if span := m.YearSpan(); span != "" {
		p.printf("%s (%s)\n", m.Title, span)
	} else {
		p.println(m.Title)
	}
}

// writeIMDB writes an IMDB link line when a link is present.
func writeIMDB(p *printer, url string) {
	if url != "" {
		p.printf("IMDB: %s\n", url)
	}
}
