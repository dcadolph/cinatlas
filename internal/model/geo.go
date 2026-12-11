package model

import (
	"math"
	"strconv"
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
	return groupDigits(strconv.FormatFloat(km, 'f', 0, 64)) + " km"
}
