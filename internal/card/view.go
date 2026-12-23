package card

import (
	"image/color"
	"math"
	"slices"
)

const (
	// maxScale is the closest the map comes, in pixels to a degree of
	// latitude, since the land outline is too coarse to look at any closer.
	maxScale = 15
	// pinRoom is the space kept around the pins, in pixels.
	pinRoom = 90
	// arcLift is how far a line bows upward, as a share of its length.
	arcLift = 0.2
	// arcSteps is how many straight pieces draw a line.
	arcSteps = 64
	// arcWidth is a line's thickness in pixels.
	arcWidth = 5
	// pinRadius is a pin's radius in pixels, and manyPinRadius the radius
	// when a card has more than manyPins of them.
	pinRadius, manyPinRadius, manyPins = 13, 9, 6
	// glowSpread is how many times wider than its pin a glow is.
	glowSpread = 3.4
	// meetingPins is how close two pins may sit, in pixels, before only the
	// first is drawn.
	meetingPins = 8
	// centerLat is the middle of the map when a card has no pins.
	centerLat = 25
)

// view places degrees on the picture.
type view struct {
	// lon and lat are the degrees at the middle of the pins' area.
	lon, lat float64
	// x and y are the pixels of that middle.
	x, y float64
	// scaleX and scaleY are pixels to a degree each way.
	scaleX, scaleY float64
}

// frame returns the view that shows every pin of c above the lowest covered
// pixels of the picture.
func frame(c Card, covered float64) view {
	area := math.Max(Height-covered, 2.5*pinRoom)
	v := view{lat: centerLat, x: Width / 2, y: area / 2, scaleX: Width / 360.0, scaleY: Width / 360.0}
	points := slices.Clone(c.Shot)
	if c.Played != nil {
		points = append(points, *c.Played)
	}
	if len(points) == 0 {
		v.y = Height / 2
		return v
	}
	west, east := lonSpan(points)
	south, north := points[0].Lat, points[0].Lat
	for _, p := range points {
		south, north = math.Min(south, p.Lat), math.Max(north, p.Lat)
	}
	v.lon, v.lat = (west+east)/2, (south+north)/2
	// Degrees of longitude narrow toward the poles, and the map with them.
	narrow := math.Max(math.Cos(v.lat*math.Pi/180), 0.4)
	scale := float64(maxScale)
	if tall := north - south; tall > 0 {
		scale = math.Min(scale, (area-1.6*pinRoom)/tall)
	}
	if wide := (east - west) * narrow; wide > 0 {
		scale = math.Min(scale, (Width-2*pinRoom)/wide)
	}
	v.scaleX, v.scaleY = scale*narrow, scale
	// A bowed line needs room above its ends.
	v.y += pinRoom / 4
	return v
}

// lonSpan returns the narrowest stretch of longitude that holds every point.
// East may pass 180 when the stretch crosses the date line.
func lonSpan(points []Point) (west, east float64) {
	lons := make([]float64, len(points))
	for i, p := range points {
		lons[i] = p.Lon
	}
	slices.Sort(lons)
	last := len(lons) - 1
	west, east = lons[0], lons[last]
	gap := lons[0] + 360 - lons[last]
	for i := range last {
		if g := lons[i+1] - lons[i]; g > gap {
			gap, west, east = g, lons[i+1], lons[i]+360
		}
	}
	return west, east
}

// at returns the pixel of a spot, on the side of the world nearest the middle.
func (v view) at(p Point) (x, y float64) {
	east := math.Remainder(p.Lon-v.lon, 360)
	return v.x + east*v.scaleX, v.y - (p.Lat-v.lat)*v.scaleY
}

// drawLand fills the land, repeated on both sides so no view has an edge.
func (v view) drawLand(pen *pen, land []ring) {
	for _, turn := range []float64{-360, 0, 360} {
		for _, r := range land {
			path := make([][2]float64, len(r))
			for i, pt := range r {
				path[i] = [2]float64{
					v.x + (pt[0]-180+turn-v.lon)*v.scaleX,
					v.y - (90-pt[1]-v.lat)*v.scaleY,
				}
			}
			pen.add(path)
		}
	}
	pen.fill(ground)
}

// drawPins draws the lines, then the camera's pins, then the story's.
func (v view) drawPins(pen *pen, c Card) {
	radius := float64(pinRadius)
	if len(c.Shot) > manyPins {
		radius = manyPinRadius
	}
	var placed [][2]float64
	for _, shot := range c.Shot {
		x, y := v.at(shot)
		if slices.ContainsFunc(placed, func(o [2]float64) bool { return math.Hypot(o[0]-x, o[1]-y) < meetingPins }) {
			continue
		}
		placed = append(placed, [2]float64{x, y})
	}
	if c.Played != nil {
		x, y := v.at(*c.Played)
		for _, shot := range placed {
			drawArc(pen, shot[0], shot[1], x, y)
		}
	}
	for _, shot := range placed {
		drawPin(pen, shot[0], shot[1], radius, gold)
	}
	if c.Played != nil {
		x, y := v.at(*c.Played)
		drawPin(pen, x, y, radius, blue)
	}
}

// drawPin draws a glowing dot with a dark rim.
func drawPin(pen *pen, x, y, radius float64, c color.NRGBA) {
	pen.glow(x, y, radius*glowSpread, c)
	pen.add(circle(x, y, radius+3))
	pen.fill(sea)
	pen.add(circle(x, y, radius))
	pen.fill(c)
	pen.add(circle(x, y, radius*0.36))
	pen.fill(paper)
}

// drawArc draws a bowed line whose color turns from the camera's gold to the
// story's blue.
func drawArc(pen *pen, x0, y0, x1, y1 float64) {
	length := math.Hypot(x1-x0, y1-y0)
	if length == 0 {
		return
	}
	midX, midY := (x0+x1)/2, (y0+y1)/2-2*arcLift*length
	at := func(t float64) (float64, float64) {
		u := 1 - t
		return u*u*x0 + 2*u*t*midX + t*t*x1, u*u*y0 + 2*u*t*midY + t*t*y1
	}
	px, py := at(0)
	for i := 1; i <= arcSteps; i++ {
		t := float64(i) / arcSteps
		x, y := at(t)
		pen.add(segment(px, py, x, y, arcWidth))
		pen.fill(blend(gold, blue, t))
		px, py = x, y
	}
}

// blend returns the color t of the way from a to b.
func blend(a, b color.NRGBA, t float64) color.NRGBA {
	mix := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + t*(float64(y)-float64(x)))) }
	return color.NRGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 0xff}
}
