package card

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// newTestPainter returns a painter over the site's own land outline.
func newTestPainter(t *testing.T) *Painter {
	t.Helper()
	land, err := os.ReadFile("../web/static/land.svg")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(land)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestDraw checks every kind of card comes out as a whole picture of a size a
// link preview takes. CARD_OUT names a folder to keep them in for a look.
func TestDraw(t *testing.T) {
	t.Parallel()
	painter := newTestPainter(t)
	newYork, vancouver := Point{40.71, -74.01}, Point{49.28, -123.12}
	tests := []struct {
		Name string
		Card Card
	}{{ // Test 0: A proven stand-in.
		Name: "elf", Card: Card{
			Headline: "Elf",
			Detail: []Run{{Text: "On screen: "}, {Text: "New York City", Tone: Story}, {Text: ". Really: "},
				{Text: "Vancouver", Tone: Camera}, {Text: "."}},
			Shot: []Point{vancouver}, Played: &newYork,
		},
	}, { // Test 1: A title with several places.
		Name: "vendetta", Card: Card{
			Headline: "Where was V for Vendetta filmed?",
			Detail:   []Run{{Text: "London, Potsdam, and Berlin", Tone: Camera}},
			Shot:     []Point{{51.5, -0.12}, {52.4, 13.06}, {52.52, 13.4}},
		},
	}, { // Test 2: A place.
		Name: "austin", Card: Card{Headline: "119 films and series shot in Austin, Texas", Shot: []Point{{30.27, -97.74}}},
	}, { // Test 3: The game, which has no pins.
		Name: "game", Card: Card{Headline: "Where was the camera?", Detail: []Run{{Text: "Day 12. Five films, five places."}}},
	}, { // Test 4: A pair on both sides of the date line.
		Name: "pacific", Card: Card{Headline: "Pacific", Shot: []Point{{-36.8, 174.8}}, Played: &Point{34.05, -118.24}},
	}, { // Test 5: A title and a list too long for the picture.
		Name: "long", Card: Card{
			Headline: "Where was Dr. Strangelove or: How I Learned to Stop Worrying and Love the Bomb " +
				"and Then Some More Words Than Any Title Should Have filmed?",
			Detail: []Run{{Text: "Llanfairpwllgwyngyllgogerychwyrndrobwllllantysiliogogogoch, a second place " +
				"with a long name, and a third one that is longer than both, and 17 more places", Tone: Camera}},
			Shot: []Point{{53.2, -4.2}},
		},
	}, { // Test 6: Letters the headline's type lacks, and letters no type has.
		Name: "letters", Card: Card{Headline: "Amélie Kauaʻi Łódź Việt 東京", Shot: []Point{{22.05, -159.5}}},
	}, { // Test 7: Nothing to say.
		Name: "empty",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := painter.Draw(&buf, test.Card); err != nil {
				t.Fatal(err)
			}
			if out := os.Getenv("CARD_OUT"); out != "" {
				if err := os.WriteFile(filepath.Join(out, test.Name+".png"), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if size := buf.Len(); size > 400<<10 {
				t.Errorf("picture is %d bytes, too heavy for a link preview", size)
			}
			img, err := png.Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			if b := img.Bounds(); b.Dx() != Width || b.Dy() != Height {
				t.Errorf("picture is %v, want %d by %d", b, Width, Height)
			}
		})
	}
}

// TestFitKeepsToThePicture checks no line runs past the margin, and that only
// words too long for every size are cut.
func TestFitKeepsToThePicture(t *testing.T) {
	t.Parallel()
	painter := newTestPainter(t)
	tests := []struct {
		Text    string
		WantCut bool
	}{{ // Test 0: Short.
		Text: "Elf",
	}, { // Test 1: Two lines.
		Text: "Where was The Lord of the Rings: The Fellowship of the Ring filmed?",
	}, { // Test 2: One word wider than the picture.
		Text:    "LlanfairpwllgwyngyllgogerychwyrndrobwllllantysiliogogogochLlanfairpwllgwyngyll",
		WantCut: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			set := painter.display.fit([]Run{{Text: test.Text}}, headlineMax, headlineMin, maxHeadlineLines)
			if len(set.lines) > maxHeadlineLines {
				t.Errorf("got %d lines", len(set.lines))
			}
			cut := false
			for _, line := range set.lines {
				var wide float64
				for i, w := range line {
					if i > 0 {
						wide += set.face.width(" ")
					}
					wide += set.face.width(w.text)
					cut = cut || bytes.HasSuffix([]byte(w.text), []byte(ellipsis))
				}
				if wide > textWidth {
					t.Errorf("line is %.0f pixels wide, past %d", wide, textWidth)
				}
			}
			if cut != test.WantCut {
				t.Errorf("cut = %v, want %v", cut, test.WantCut)
			}
		})
	}
}

// TestFrameShowsEveryPin checks all pins land on the picture above the words.
func TestFrameShowsEveryPin(t *testing.T) {
	t.Parallel()
	tests := []struct{ Points []Point }{
		{[]Point{{49.28, -123.12}, {40.71, -74.01}}},            // Test 0: Side by side.
		{[]Point{{64.1, -21.9}, {-54.8, -68.3}}},                // Test 1: Far north and far south.
		{[]Point{{-36.8, 174.8}, {21.3, -157.8}}},               // Test 2: Over the date line.
		{[]Point{{0, -120}, {0, 0}, {0, 120}}},                  // Test 3: All around the world.
		{[]Point{{48.85, 2.35}, {48.86, 2.35}}},                 // Test 4: Close together.
		{[]Point{{78.2, 15.6}, {-77.8, 166.7}, {-33.9, 151.2}}}, // Test 5: Both poles.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			const covered = 300
			v := frame(Card{Shot: test.Points}, covered)
			for _, p := range test.Points {
				x, y := v.at(p)
				if x < 0 || x > Width || y < 0 || y > Height-covered {
					t.Errorf("%v is at %.0f, %.0f, off the open part of the map", p, x, y)
				}
			}
		})
	}
}

// TestLonSpan checks the narrowest stretch is found across the date line.
func TestLonSpan(t *testing.T) {
	t.Parallel()
	west, east := lonSpan([]Point{{0, -157}, {0, 174}, {0, -118}})
	if west != 174 || math.Abs(east-242) > 1e-9 {
		t.Errorf("got %v to %v, want 174 to 242", west, east)
	}
}

// TestParseLand checks numbers that run together, and what is refused.
func TestParseLand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Path      string
		WantRings []ring
		Want      error
	}{{ // Test 0: Two rings with joined numbers.
		Path:      "M10 20l-1.-.6 2.5 1zM5 5l1 1z",
		WantRings: []ring{{{10, 20}, {9, 19.4}, {11.5, 20.4}}, {{5, 5}, {6, 6}}},
	}, { // Test 1: A curve.
		Path: "M10 20c1 1 2 2 3 3z", Want: ErrAssets,
	}, { // Test 2: Half a point.
		Path: "M10 20l1", Want: ErrAssets,
	}, { // Test 3: No path.
		Path: "", Want: ErrAssets,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rings, err := parseLand([]byte(`<svg><path fill="#000" d="` + test.Path + `"/></svg>`))
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantRings, rings, cmp.Comparer(func(a, b float64) bool {
				return math.Abs(a-b) < 1e-9
			})); diff != "" {
				t.Errorf("rings mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// BenchmarkDraw measures one picture.
func BenchmarkDraw(b *testing.B) {
	land, err := os.ReadFile("../web/static/land.svg")
	if err != nil {
		b.Fatal(err)
	}
	p, err := New(land)
	if err != nil {
		b.Fatal(err)
	}
	c := Card{Headline: "Where was V for Vendetta filmed?", Shot: []Point{{51.5, -0.12}, {52.4, 13.06}}}
	b.ReportAllocs()
	for b.Loop() {
		if err := p.Draw(&bytes.Buffer{}, c); err != nil {
			b.Fatal(err)
		}
	}
}
