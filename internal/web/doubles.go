package web

import (
	"fmt"
	"net/http"
)

// maxDoublesPairs is how many proven stand-ins, and how many unconfirmed
// pairings, one page shows.
const maxDoublesPairs = 24

// greatFakes is how many stand-ins open the page before a place is named.
const greatFakes = 12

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
		data.Doubles = s.stands.Great(greatFakes)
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
