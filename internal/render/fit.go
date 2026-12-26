package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fitfind"
)

// Fit writes the films that passed every family limit, best fit first, and then
// those that could not be checked against all of them.
func Fit(w io.Writer, found fitfind.Found) error {
	p := newPrinter(w)
	if len(found.Fits)+len(found.Unchecked) == 0 {
		p.println("Nothing passed every constraint. Loosen a ceiling or drop a veto.")
		return p.err
	}
	p.printf("%d films fit everyone (%d excluded):\n", len(found.Fits), found.Excluded)
	writeFits(p, found.Fits)
	if len(found.Unchecked) > 0 {
		p.printf("%d not checked:\n", len(found.Unchecked))
		writeFits(p, found.Unchecked)
	}
	return p.err
}

// writeFits writes one line for each film, and a second for what went unchecked.
func writeFits(p *printer, results []fitfind.Result) {
	for _, r := range results {
		line := "  " + r.Movie.Title
		if r.Movie.Year != 0 {
			line += fmt.Sprintf(" (%d)", r.Movie.Year)
		}
		if r.Movie.Certification != "" {
			line += " [" + r.Movie.Certification + "]"
		}
		if r.SubscriptionHits > 0 {
			line += " ✓ on your services"
		}
		p.println(line)
		if len(r.Unverified) > 0 {
			p.printf("    %s\n", strings.Join(r.Unverified, "; "))
		}
	}
}
