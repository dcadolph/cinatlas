package web

import (
	"fmt"

	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// nearbyPlaces caps the richer places a thin place page points to.
	nearbyPlaces = 3
	// nearbyKM is how far away those may be, in kilometers.
	nearbyKM = 150
)

// coverage is the line that says how much of the answer a page has.
type coverage struct {
	// Line is the sentence shown, empty when another line already says it.
	Line string
	// Thin reports a page under its floor.
	Thin bool
}

// placeCoverage says how many titles a place page counts. A decade above zero
// counts only that decade's titles, which say nothing of the whole place.
func placeCoverage(total, decade int) coverage {
	titles := "movies and series"
	if total == 1 {
		titles = "movie or series"
	}
	switch {
	case decade != 0:
		return coverage{Line: fmt.Sprintf("%s %s from the %ds shot here.", model.FormatCount(total), titles, decade)}
	case placeMeetsFloor(total):
		return coverage{Line: model.FormatCount(total) + " " + titles + " shot here."}
	case total == 0:
		return coverage{Thin: true, Line: "No movie or series is confirmed as shot here yet. " +
			"Records come from Wikidata and Wikipedia and are thin for this place."}
	case total == 1:
		return coverage{Thin: true, Line: "Only 1 movie or series has a filming place recorded here so far. " +
			"Records come from Wikidata and Wikipedia and are thin for this place."}
	}
	return coverage{Thin: true, Line: fmt.Sprintf("Only %d movies and series have filming places recorded here so far. "+
		"Records come from Wikidata and Wikipedia and are thin for this place.", total)}
}

// contradictedNote heads the titles listed last at a place, whose articles
// name other places. It is empty when there are none.
func contradictedNote(titles int) string {
	switch titles {
	case 0:
		return ""
	case 1:
		return "Not confirmed: Wikipedia lists this one here, but its article names other places."
	}
	return "Not confirmed: Wikipedia lists these here, but their articles name other places."
}

// titleCoverage says how many filming places a title page lists. It says
// nothing when no place is smaller than a state, since the page then says so
// in place of its list. A drawn title is never thin: a place it does have is
// more than is expected of it.
func titleCoverage(m *model.Movie) coverage {
	places := make([]model.Location, 0, len(m.Locations))
	holds := map[string]bool{}
	for _, l := range m.Locations {
		if l.Source == "country" {
			continue
		}
		places = append(places, l)
		for _, item := range l.Within {
			holds[item] = true
		}
	}
	precise := precisePlaces(places)
	if precise == 0 {
		return coverage{}
	}
	seen := map[string]bool{}
	unsure, marked := 0, 0
	for _, l := range places {
		// A state that holds a listed place is where that place is, not one more.
		if seen[l.Name] || l.Wide && holds[l.Item] {
			continue
		}
		seen[l.Name] = true
		if l.Unconfirmed {
			unsure++
		}
		if l.CategoryOnly {
			marked++
		}
	}
	n := len(seen)
	out := coverage{Thin: precise < floorTitlePlaces && !m.Animated}
	switch {
	case out.Thin && n == 1:
		out.Line = "Only 1 filming place is recorded for this one so far."
	case out.Thin:
		out.Line = fmt.Sprintf("Only %d filming places are recorded for this one so far.", n)
	case n == 1:
		out.Line = "1 filming place on record."
	default:
		out.Line = fmt.Sprintf("%d filming places on record.", n)
	}
	switch {
	case unsure == 0:
	case unsure == n && n == 1:
		out.Line += " It may only be where the story is set."
	case unsure == n:
		out.Line += " They may only be where the story is set."
	default:
		out.Line += fmt.Sprintf(" %d of them may only be where the story is set.", unsure)
	}
	switch {
	case marked == 0:
	case marked == n && n == 1:
		out.Line += " Only a Wikipedia category records it."
	case marked == n:
		out.Line += " Only Wikipedia categories record them."
	case marked == 1:
		out.Line += " Only a Wikipedia category records 1 of them."
	default:
		out.Line += fmt.Sprintf(" Only Wikipedia categories record %d of them.", marked)
	}
	if out.Thin {
		out.Line += " Records come from Wikidata and Wikipedia and are thin for this title."
	}
	return out
}

// standInCoverage says how many confirmed stand-ins a place's page counts.
func standInCoverage(pairs int) coverage {
	switch {
	case pairs == 0:
		return coverage{Thin: true, Line: "No confirmed stand-ins yet. We count one only when a source says so."}
	case standInsMeetFloor(pairs):
		return coverage{Line: model.FormatCount(pairs) + " confirmed stand-ins."}
	case pairs == 1:
		return coverage{Thin: true, Line: "Only 1 confirmed stand-in so far. We count one only when a source says so."}
	}
	return coverage{Thin: true, Line: fmt.Sprintf(
		"Only %d confirmed stand-ins so far. We count one only when a source says so.", pairs)}
}
