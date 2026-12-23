// Package card draws the pictures a shared link shows: a dark map with the
// camera's pins in gold, the story's in blue, and a few words over it. It
// draws only its own map and type, never a poster or a still.
package card

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"strings"
)

const (
	// Width is a picture's width in pixels, the size link previews ask for.
	Width = 1200
	// Height is a picture's height in pixels.
	Height = 630
	// Look numbers the design. Raise it when a change to the drawing should
	// replace the pictures already stored.
	Look = 1

	// margin is the space kept clear at the sides and the bottom.
	margin = 64
	// textWidth is the widest a line of words may be.
	textWidth = Width - 2*margin
	// maxHeadlineLines caps the lines a headline wraps to.
	maxHeadlineLines = 2
	// headlineMax and headlineMin bound the headline's size in pixels.
	headlineMax, headlineMin = 124, 60
	// detailMax and detailMin bound the size of the line below it.
	detailMax, detailMin = 40, 26
	// brandSize is the size of the site's name.
	brandSize = 44
)

var (
	// sea is the background.
	sea = color.NRGBA{0x08, 0x0b, 0x16, 0xff}
	// ground is the land.
	ground = color.NRGBA{0x26, 0x31, 0x4f, 0xff}
	// gold marks where the camera was.
	gold = color.NRGBA{0xe8, 0xb1, 0x3c, 0xff}
	// blue marks where the story is set.
	blue = color.NRGBA{0x6c, 0xb4, 0xff, 0xff}
	// paper is the color of the words.
	paper = color.NRGBA{0xf4, 0xef, 0xe2, 0xff}
	// soft is the color of the quieter words.
	soft = color.NRGBA{0xb9, 0xc0, 0xd4, 0xff}
)

// Tone picks the color of a run of words.
type Tone int

const (
	// Plain words are quiet.
	Plain Tone = iota
	// Camera words name where the camera was, in the gold of its pins.
	Camera
	// Story words name where the story is set, in the blue of its pin.
	Story
)

// color returns the tone's color.
func (t Tone) color() color.NRGBA {
	switch t {
	case Camera:
		return gold
	case Story:
		return blue
	default:
		return soft
	}
}

// Run is a stretch of words in one tone.
type Run struct {
	// Text is the words.
	Text string
	// Tone is their color.
	Tone Tone
}

// Point is a spot on the map in decimal degrees.
type Point struct {
	// Lat is the latitude.
	Lat float64
	// Lon is the longitude.
	Lon float64
}

// Card is what one picture says.
type Card struct {
	// Headline is the large line.
	Headline string
	// Detail is the line below it, empty for none.
	Detail []Run
	// Shot lists where the camera was.
	Shot []Point
	// Played is where the story is set, nil to draw no line. Each of Shot is
	// joined to it.
	Played *Point
}

// Painter draws cards. It is safe for concurrent use.
type Painter struct {
	// land lists the outlines of the land.
	land []ring
	// display is the headline's type, which falls back to text's.
	display typeface
	// text is the type of every other line.
	text typeface
}

// New returns a painter that draws the land outlined in landSVG, which is one
// unit to a degree with the date line at the left and the north pole on top.
func New(landSVG []byte) (*Painter, error) {
	land, err := parseLand(landSVG)
	if err != nil {
		return nil, err
	}
	display, text, err := loadTypefaces()
	if err != nil {
		return nil, err
	}
	return &Painter{land: land, display: display, text: text}, nil
}

// Draw writes c to w as a PNG.
func (p *Painter) Draw(w io.Writer, c Card) error {
	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	draw.Draw(img, img.Bounds(), image.NewUniform(sea), image.Point{}, draw.Src)

	headline, detail := p.fit(c)
	view := frame(c, headline.height()+detail.height()+margin)
	pen := newPen(img)
	view.drawLand(pen, p.land)
	shade(img, Height-margin-headline.height()-detail.height())
	view.drawPins(pen, c)

	y := float64(Height - margin)
	y = detail.draw(img, y)
	headline.draw(img, y)
	p.drawBrand(img)

	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(w, img); err != nil {
		return fmt.Errorf("%w: %w", ErrDraw, err)
	}
	return nil
}

// fit sets the card's words at the largest sizes that fit.
func (p *Painter) fit(c Card) (headline, detail block) {
	// The headline's type has only capitals, so a letter borrowed from the
	// other type has to be one too.
	headline = p.display.fit([]Run{{Text: strings.ToUpper(c.Headline)}}, headlineMax, headlineMin, maxHeadlineLines)
	headline.recolor(paper)
	if len(c.Detail) > 0 {
		detail = p.text.fit(c.Detail, detailMax, detailMin, 2)
	}
	return headline, detail
}

// drawBrand writes the site's name in the top left corner.
func (p *Painter) drawBrand(img draw.Image) {
	name := p.display.fit([]Run{{Text: "cin"}, {Text: "•", Tone: Camera}, {Text: "atlas"}}, brandSize, brandSize, 1)
	name.draw(img, margin/2+name.height())
}

// shade darkens the picture toward the bottom so words read over the map.
// It starts above top, where the words begin, and is nearly solid there.
func shade(img *image.RGBA, top float64) {
	const reach = 150
	for y := max(0, int(top-reach)); y < Height; y++ {
		t := math.Min(1, (float64(y)-(top-reach))/reach)
		over := color.NRGBA{sea.R, sea.G, sea.B, uint8(232 * t * t * (3 - 2*t))}
		draw.Draw(img, image.Rect(0, y, Width, y+1), image.NewUniform(over), image.Point{}, draw.Over)
	}
}
