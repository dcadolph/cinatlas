// Package game holds the rules of the daily game, "Where was the camera?":
// five films a day, a pin for each, and points by how close the pin lands to
// the place the film was really shot.
package game

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
)

const (
	// Rounds is how many films a day's game has.
	Rounds = 5
	// RoundPoints is the most a round is worth.
	RoundPoints = 1000
	// fullKM is how close a guess must land for every point.
	fullKM = 50
	// fadeKM is how much farther a guess lands for its points to fall to
	// about a third.
	fadeKM = 2000
	// shareAddress is the address shared text ends with.
	shareAddress = "cinatlas.com/play"
)

// Spot is a point on the map with the name a player is shown.
type Spot struct {
	// Name is the place's name.
	Name string `json:"name"`
	// Lat is the latitude in decimal degrees.
	Lat float64 `json:"lat"`
	// Lon is the longitude in decimal degrees.
	Lon float64 `json:"lon"`
}

// KM returns the great-circle distance to other.
func (s Spot) KM(other Spot) float64 {
	return model.DistanceKM(s.Lat, s.Lon, other.Lat, other.Lon)
}

// Points returns what a guess km away from the real place is worth.
func Points(km float64) int {
	if km <= fullKM {
		return RoundPoints
	}
	return int(math.Round(RoundPoints * math.Exp(-(km-fullKM)/fadeKM)))
}

// Nearest returns the real place closest to guess and how far off it is. A
// film with several proven places is scored against that one.
func Nearest(guess Spot, real []Spot) (Spot, float64) {
	best, bestKM := Spot{}, math.Inf(1)
	for _, spot := range real {
		if km := guess.KM(spot); km < bestKM {
			best, bestKM = spot, km
		}
	}
	return best, bestKM
}

// square returns the colored square shared text shows for a round.
func square(points int) string {
	switch {
	case points >= 900:
		return "🟩"
	case points >= 600:
		return "🟨"
	case points >= 300:
		return "🟧"
	default:
		return "🟥"
	}
}

// ShareText returns the text a player sends to a friend after day's game. It
// says how each round went and never names a place.
func ShareText(day int, points []int) string {
	var total int
	var squares strings.Builder
	for _, p := range points {
		total += p
		squares.WriteString(square(p))
	}
	return fmt.Sprintf("Cinatlas %d · %s / %s\n%s\n%s", day,
		thousands(total), thousands(Rounds*RoundPoints), squares.String(), shareAddress)
}

// thousands writes a score below a million with its comma.
func thousands(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("%d,%03d", n/1000, n%1000)
}
