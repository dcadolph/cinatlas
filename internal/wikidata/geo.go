package wikidata

import "github.com/dcadolph/cinatlas/internal/model"

// haversine returns the great-circle distance in kilometers between two WKT
// point literals, or zero when either fails to parse. It answers how far a
// production traveled from the place it filmed to the place it claims to be.
func haversine(a, b string) float64 {
	aLat, aLon, ok := parsePoint(a)
	if !ok {
		return 0
	}
	bLat, bLon, ok := parsePoint(b)
	if !ok {
		return 0
	}
	return model.DistanceKM(aLat, aLon, bLat, bLon)
}
