package card

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
)

// ring is one closed outline, in degrees east of the date line and degrees
// south of the north pole.
type ring [][2]float64

var (
	// landPath finds the outline in the land file.
	landPath = regexp.MustCompile(`<path[^>]* d="([^"]+)"`)
	// landStep matches one command letter or number of the outline. Numbers
	// may run together: "-1.-.6" is two.
	landStep = regexp.MustCompile(`[A-Za-z]|-?(?:\d+\.?\d*|\.\d+)`)
)

// parseLand reads the land outline, which uses only a move to a point, lines
// relative to the last point, and a close.
func parseLand(svg []byte) ([]ring, error) {
	found := landPath.FindSubmatch(svg)
	if found == nil {
		return nil, fmt.Errorf("%w: land has no path", ErrAssets)
	}
	var rings []ring
	var command string
	var numbers []float64
	var x, y float64
	for _, token := range landStep.FindAll(bytes.TrimSpace(found[1]), -1) {
		text := string(token)
		switch text {
		case "M", "l", "z":
			command = text
			continue
		}
		n, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: land path has %q", ErrAssets, text)
		}
		if numbers = append(numbers, n); len(numbers) < 2 {
			continue
		}
		switch command {
		case "M":
			x, y = numbers[0], numbers[1]
			rings = append(rings, ring{{x, y}})
		case "l":
			if len(rings) == 0 {
				return nil, fmt.Errorf("%w: land path starts with a line", ErrAssets)
			}
			x, y = x+numbers[0], y+numbers[1]
			rings[len(rings)-1] = append(rings[len(rings)-1], [2]float64{x, y})
		default:
			return nil, fmt.Errorf("%w: land path has points after %q", ErrAssets, command)
		}
		numbers = numbers[:0]
	}
	if len(rings) == 0 || len(numbers) != 0 {
		return nil, fmt.Errorf("%w: land path is cut short", ErrAssets)
	}
	return rings, nil
}
