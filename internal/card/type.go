package card

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// The site's own type. Both families are under the SIL Open Font License,
// kept beside them.
var (
	//go:embed fonts/BebasNeue-Regular.ttf
	bebasNeue []byte
	//go:embed fonts/SpaceGrotesk-Medium.ttf
	spaceMedium []byte
	//go:embed fonts/SpaceGrotesk-Bold.ttf
	spaceBold []byte
)

// ellipsis ends a line that was cut short.
const ellipsis = "…"

// typeface sets words in the first of its fonts that has each letter.
type typeface struct {
	// fonts lists the fonts, the preferred one first.
	fonts []*opentype.Font
	// leading is the height of a line as a share of the size.
	leading float64
}

// loadTypefaces reads the fonts built into the program.
func loadTypefaces() (display, text typeface, err error) {
	var fonts [3]*opentype.Font
	for i, raw := range [][]byte{bebasNeue, spaceMedium, spaceBold} {
		if fonts[i], err = opentype.Parse(raw); err != nil {
			return display, text, fmt.Errorf("%w: font: %w", ErrAssets, err)
		}
	}
	display = typeface{fonts: []*opentype.Font{fonts[0], fonts[2]}, leading: 0.92}
	text = typeface{fonts: []*opentype.Font{fonts[1]}, leading: 1.3}
	return display, text, nil
}

// sized is a typeface at one size. It is not safe for concurrent use.
type sized struct {
	// faces holds the fonts at the size, in the typeface's order.
	faces []font.Face
	// fonts holds the fonts themselves, which say what letters they have.
	fonts []*opentype.Font
	// buf is scratch space for the fonts.
	buf sfnt.Buffer
	// line is the height of a line in pixels.
	line float64
}

// at returns the typeface at a size in pixels.
func (t typeface) at(size float64) *sized {
	s := &sized{fonts: t.fonts, line: size * t.leading}
	for _, f := range t.fonts {
		// NewFace fails for no font that parsed, and Parse ran at startup.
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			panic(err)
		}
		s.faces = append(s.faces, face)
	}
	return s
}

// faceFor returns the face that has a letter, nil when none does.
func (s *sized) faceFor(r rune) font.Face {
	for i, f := range s.fonts {
		if at, err := f.GlyphIndex(&s.buf, r); err == nil && at != 0 {
			return s.faces[i]
		}
	}
	return nil
}

// readable returns text with each letter no font has replaced by its plain
// form, or left out when it has none.
func (s *sized) readable(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case s.faceFor(r) != nil:
			b.WriteRune(r)
		default:
			for _, plain := range fold.Name(string(r)) {
				if s.faceFor(plain) != nil {
					b.WriteRune(plain)
				}
			}
		}
	}
	return b.String()
}

// glyphs calls visit with each letter, its face, and where it starts, and
// returns the width of them all.
func (s *sized) glyphs(text string, visit func(r rune, face font.Face, x fixed.Int26_6)) fixed.Int26_6 {
	var x fixed.Int26_6
	var last rune
	var lastFace font.Face
	for _, r := range text {
		face := s.faceFor(r)
		if face == nil {
			continue
		}
		if face == lastFace {
			x += face.Kern(last, r)
		}
		if visit != nil {
			visit(r, face, x)
		}
		if advance, ok := face.GlyphAdvance(r); ok {
			x += advance
		}
		last, lastFace = r, face
	}
	return x
}

// width returns how wide text is in pixels.
func (s *sized) width(text string) float64 {
	return float64(s.glyphs(text, nil)) / 64
}

// word is one word of a line with its color.
type word struct {
	// text is the word.
	text string
	// ink is its color.
	ink color.NRGBA
	// glued reports that no space stands between it and the word before.
	glued bool
}

// block is words set on lines at one size.
type block struct {
	// face is the typeface at that size, nil for an empty block.
	face *sized
	// lines lists the words of each line.
	lines [][]word
}

// height returns the block's height in pixels.
func (b block) height() float64 {
	if b.face == nil {
		return 0
	}
	return b.face.line * float64(len(b.lines))
}

// recolor gives every word one color.
func (b block) recolor(c color.NRGBA) {
	for _, line := range b.lines {
		for i := range line {
			line[i].ink = c
		}
	}
}

// draw writes the block with its last line's foot at bottom, and returns
// where its first line starts.
func (b block) draw(img draw.Image, bottom float64) float64 {
	top := bottom - b.height()
	for i, line := range b.lines {
		// Letters stand a little above the foot of their line.
		base := top + b.face.line*(float64(i)+0.82)
		x := float64(margin)
		for j, w := range line {
			if j > 0 && !w.glued {
				x += b.face.width(" ")
			}
			dot := fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(base * 64)}
			ink := image.NewUniform(w.ink)
			b.face.glyphs(w.text, func(r rune, face font.Face, at fixed.Int26_6) {
				box, mask, from, _, ok := face.Glyph(fixed.Point26_6{X: dot.X + at, Y: dot.Y}, r)
				if ok {
					draw.DrawMask(img, box, ink, image.Point{}, mask, from, draw.Over)
				}
			})
			x += b.face.width(w.text)
		}
	}
	return top
}

// fit sets runs at the largest size from most down to least that takes no
// more than maxLines lines. Words that fit at no size are cut short.
func (t typeface) fit(runs []Run, most, least float64, maxLines int) block {
	const step = 4
	for size := most; ; size -= step {
		size = max(size, least)
		face := t.at(size)
		lines, whole := face.wrap(face.words(runs), maxLines)
		if whole || size == least {
			return block{face: face, lines: lines}
		}
	}
}

// words splits runs at their spaces.
func (s *sized) words(runs []Run) []word {
	var out []word
	spaced := true
	for _, run := range runs {
		text := s.readable(run.Text)
		for i, part := range strings.Fields(text) {
			glued := i == 0 && !spaced && !strings.HasPrefix(text, " ")
			out = append(out, word{text: part, ink: run.Tone.color(), glued: glued})
		}
		spaced = strings.HasSuffix(text, " ")
	}
	return out
}

// wrap breaks words into at most maxLines lines. It reports false when they
// did not all fit, and the last line then ends in an ellipsis.
func (s *sized) wrap(words []word, maxLines int) ([][]word, bool) {
	space := s.width(" ")
	var lines [][]word
	var line []word
	var used float64
	for i, w := range words {
		wide := s.width(w.text)
		gap := space
		if w.glued || len(line) == 0 {
			gap = 0
		}
		if used+gap+wide <= textWidth {
			line, used = append(line, w), used+gap+wide
			continue
		}
		if len(line) > 0 && len(lines)+1 < maxLines && wide <= textWidth {
			lines = append(lines, line)
			line, used = []word{w}, wide
			continue
		}
		return append(lines, s.cut(append(line, words[i]))), false
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	return lines, true
}

// cut shortens a line that is too wide until it fits with an ellipsis.
func (s *sized) cut(line []word) []word {
	for len(line) > 0 {
		last := &line[len(line)-1]
		var used float64
		for i, w := range line {
			if i > 0 && !w.glued {
				used += s.width(" ")
			}
			used += s.width(w.text)
		}
		if used+s.width(ellipsis) <= textWidth {
			last.text = strings.TrimRight(last.text, ".,:;") + ellipsis
			return line
		}
		letters := []rune(last.text)
		if len(letters) <= 1 {
			line = line[:len(line)-1]
			continue
		}
		last.text = string(letters[:len(letters)-1])
	}
	return line
}
