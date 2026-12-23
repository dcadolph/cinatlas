package web

import (
	"fmt"
	"net/http"

	"github.com/dcadolph/cinatlas/internal/standins"
)

// maxDoublesPairs is how many proven stand-ins, and how many unconfirmed
// pairings, one page shows.
const maxDoublesPairs = 24

// greatFakes is how many stand-ins open the page before a place is named.
const greatFakes = 12

// fake is one of the great stand-ins, and which of its two places have a
// stand-ins page worth opening.
type fake struct {
	standins.Double
	// ShotLinked reports that enough is proven of what the filming place played.
	ShotLinked bool
	// StoryLinked reports that enough is proven of what played the story's place.
	StoryLinked bool
}

// fakes returns the stand-ins that open the page.
func (s *Server) fakes() []fake {
	great := s.stands.Great(greatFakes)
	out := make([]fake, len(great))
	for i, d := range great {
		out[i] = fake{Double: d,
			ShotLinked:  standInsMeetFloor(s.stands.Count(d.Shot.Name, false)),
			StoryLinked: standInsMeetFloor(s.stands.Count(d.Story.Name, true)),
		}
	}
	return out
}

// handleDoubles answers the stand-ins page: what a named place has pretended
// to be, or with reverse set, what has pretended to be it. The proven pairs
// come from the built-in data. The pairings Wikidata records and no article
// confirms follow, folded away, and a failure to read them never costs the
// proven ones.
func (s *Server) handleDoubles(w http.ResponseWriter, r *http.Request) {
	query := placeName(r.URL.Query().Get("q"))
	reverse := r.URL.Query().Get("reverse") != ""
	data := pageData{Query: query, Reverse: reverse}
	if query == "" {
		data.Fakes = s.fakes()
		s.render(w, http.StatusOK, "doubles.html", data)
		return
	}
	doubles := s.stands.Doubles(query, reverse)
	stands, err := s.locator.Doubles(r.Context(), query, reverse)
	if err != nil {
		s.log.Error("doubles lookup failed", "place", query, "reverse", reverse, "err", err)
		if len(doubles) == 0 {
			data.Error = "That lookup did not come back. Try again, or try a smaller place."
			s.render(w, http.StatusBadGateway, "doubles.html", data)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
	}
	stands = s.stands.Unproven(stands, query, reverse)
	if len(doubles) == 0 && len(stands) == 0 {
		data.Error = fmt.Sprintf("No recorded stand-ins for %q. This needs a film to record "+
			"both where it shot and where it is set, which is thin outside film hubs.", query)
		s.render(w, http.StatusNotFound, "doubles.html", data)
		return
	}
	data.PlaceName = query
	data.Coverage = standInCoverage(s.stands.Count(query, reverse))
	data.Doubles = doubles[:min(len(doubles), maxDoublesPairs)]
	data.Stands = stands[:min(len(stands), maxDoublesPairs)]
	s.render(w, http.StatusOK, "doubles.html", data)
}
