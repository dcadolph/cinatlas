package card

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

// pen fills smooth-edged shapes on a picture.
type pen struct {
	// img is the picture.
	img *image.RGBA
	// shapes holds the outlines added since the last fill.
	shapes [][][2]float64
}

// newPen returns a pen for img.
func newPen(img *image.RGBA) *pen {
	return &pen{img: img}
}

// add puts a closed outline, in pixels, in the next fill.
func (p *pen) add(path [][2]float64) {
	if len(path) > 2 {
		p.shapes = append(p.shapes, path)
	}
}

// fill fills the added outlines with c and forgets them. It works only on the
// part of the picture they cover.
func (p *pen) fill(c color.NRGBA) {
	shapes := p.shapes
	p.shapes = nil
	box := image.Rectangle{}
	kept := shapes[:0]
	for _, path := range shapes {
		if b := bounds(path).Intersect(p.img.Bounds()); !b.Empty() {
			box = box.Union(b)
			kept = append(kept, path)
		}
	}
	if box.Empty() {
		return
	}
	left, top := float64(box.Min.X), float64(box.Min.Y)
	r := vector.NewRasterizer(box.Dx(), box.Dy())
	for _, path := range kept {
		for i, pt := range path {
			x, y := float32(pt[0]-left), float32(pt[1]-top)
			if i == 0 {
				r.MoveTo(x, y)
			} else {
				r.LineTo(x, y)
			}
		}
		r.ClosePath()
	}
	r.Draw(p.img, box, image.NewUniform(c), image.Point{})
}

// glow lays a soft round light of c around a point.
func (p *pen) glow(x, y, radius float64, c color.NRGBA) {
	box := image.Rect(int(x-radius), int(y-radius), int(x+radius)+1, int(y+radius)+1).Intersect(p.img.Bounds())
	for py := box.Min.Y; py < box.Max.Y; py++ {
		for px := box.Min.X; px < box.Max.X; px++ {
			near := 1 - math.Hypot(float64(px)-x, float64(py)-y)/radius
			if near <= 0 {
				continue
			}
			light := image.NewUniform(color.NRGBA{c.R, c.G, c.B, uint8(150 * near * near)})
			draw.Draw(p.img, image.Rect(px, py, px+1, py+1), light, image.Point{}, draw.Over)
		}
	}
}

// bounds returns the whole pixels a path touches.
func bounds(path [][2]float64) image.Rectangle {
	minX, minY, maxX, maxY := path[0][0], path[0][1], path[0][0], path[0][1]
	for _, pt := range path {
		minX, maxX = math.Min(minX, pt[0]), math.Max(maxX, pt[0])
		minY, maxY = math.Min(minY, pt[1]), math.Max(maxY, pt[1])
	}
	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX))+1, int(math.Ceil(maxY))+1)
}

// circle returns a round outline.
func circle(x, y, radius float64) [][2]float64 {
	const sides = 48
	path := make([][2]float64, sides)
	for i := range path {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / sides)
		path[i] = [2]float64{x + radius*cos, y + radius*sin}
	}
	return path
}

// segment returns the outline of a straight stroke, run on slightly at both
// ends so strokes in a row leave no seam.
func segment(x0, y0, x1, y1, width float64) [][2]float64 {
	length := math.Hypot(x1-x0, y1-y0)
	if length == 0 {
		return nil
	}
	dx, dy := (x1-x0)/length, (y1-y0)/length
	x0, y0, x1, y1 = x0-dx*0.6, y0-dy*0.6, x1+dx*0.6, y1+dy*0.6
	ox, oy := -dy*width/2, dx*width/2
	return [][2]float64{{x0 + ox, y0 + oy}, {x1 + ox, y1 + oy}, {x1 - ox, y1 - oy}, {x0 - ox, y0 - oy}}
}
