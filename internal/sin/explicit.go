package sin

import (
	"slices"

	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// explicitCertifications are the US certifications that make a title
// explicit on their own.
var explicitCertifications = []string{"NC-17", "X"}

// Explicit reports whether a title is too explicit for the general pages:
// TMDB flags it adult, it is rated NC-17 or X, or its heat clears the room's
// opening shelf or a heat shelf. Theme shelves, which admit on theme alone,
// and vote floors play no part, so a love story or an affair drama never
// counts by its theme. id is the title's TMDB id, for the hand list.
func Explicit(id int, themes tmdb.Themes) bool {
	if themes.Adult || slices.Contains(explicitCertifications, themes.Certification) {
		return true
	}
	h := heat(themes.Keywords)
	listed, ok := overrides[id]
	score := h.score + listed.Points
	if score >= roomMinScore && (h.strong() || ok) {
		return true
	}
	for _, c := range chips {
		if !c.heatShelf() || score < c.MinScore {
			continue
		}
		if slices.ContainsFunc(c.Terms, func(term string) bool { return slices.Contains(themes.Keywords, term) }) {
			return true
		}
	}
	return false
}

// heatShelf reports whether the chip keeps films by heat. A theme shelf keeps
// on theme alone, and a certification shelf keeps by rating, which Explicit
// reads directly.
func (c Chip) heatShelf() bool {
	return c.MinScore > 0 && c.CertificationGTE == ""
}
