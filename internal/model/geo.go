package model

import (
	"math"
	"strconv"
	"strings"
)

// earthRadiusKM is the mean radius used for great-circle distance.
const earthRadiusKM = 6371.0

// DistanceKM returns the great-circle distance in kilometers between two
// points given in decimal degrees.
func DistanceKM(aLat, aLon, bLat, bLon float64) float64 {
	rad := math.Pi / 180
	h := 0.5 - math.Cos((bLat-aLat)*rad)/2 +
		math.Cos(aLat*rad)*math.Cos(bLat*rad)*(1-math.Cos((bLon-aLon)*rad))/2
	return 2 * earthRadiusKM * math.Asin(math.Sqrt(h))
}

// FormatKM renders a distance in whole kilometers with thousands separators.
func FormatKM(km float64) string {
	s := strconv.FormatFloat(km, 'f', 0, 64)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String() + " km"
}
