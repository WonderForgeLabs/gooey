package gooey

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/graphics"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/term"
)

// swapPlacer is a leaf that shows one of its images, all in one place.
type swapPlacer struct {
	Base
	imgs []image.Image
	pick *prop.Property[int]
}

func (p *swapPlacer) Measure(Size) Size { return Size{W: 4, H: 2} }
func (p *swapPlacer) Render(f *Frame) {
	f.Place(graphics.Placement{Img: p.imgs[p.pick.Get()], Cols: 4, Rows: 2})
}

func halfFilled(c color.Color, w int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	draw.Draw(img, image.Rect(0, 0, w, 40), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

// A sixel picture leaves its see-through pixels as the terminal had them.
// Where the picture it replaces drew there, that picture would stay on the
// screen, so the cells are written first. An opaque one covers the old one
// by itself and costs no cells.
func TestAPictureWithHolesDoesNotShowTheOneItReplaces(t *testing.T) {
	red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	leaf := &swapPlacer{imgs: []image.Image{halfFilled(red, 40), halfFilled(blue, 40), halfFilled(blue, 20)}, pick: prop.NewSource(0)}
	c := NewComposer(leaf, 20, 4)
	c.SetCaps(term.Caps{CellW: 10, CellH: 20})
	c.SetGraphics(graphics.Sixel{})
	flush := func(pick int) string {
		t.Helper()
		leaf.pick.Set(pick)
		c.Frame()
		var out bytes.Buffer
		if err := c.Flush(&out); err != nil {
			t.Fatal(err)
		}
		before, _, ok := strings.Cut(out.String(), "\x1bP")
		if !ok {
			t.Fatalf("image %d: no picture was sent: %q", pick, out.String())
		}
		return before
	}
	flush(0)
	if cells := flush(1); strings.Contains(cells, " ") {
		t.Errorf("an opaque picture in the old one's place needs no cells, got %q", cells)
	}
	if cells := flush(2); strings.Count(cells, " ") < 4*2 {
		t.Errorf("the cells under a picture with holes were not written before it: %q", cells)
	}
}

// The cells written for the upper picture erase the lower one too, so that
// one is sent again, and it must come first: the last one sent is on top.
func TestAPictureSentAgainStaysUnderTheOneAboveIt(t *testing.T) {
	red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	lower := &swapPlacer{imgs: []image.Image{halfFilled(red, 40)}, pick: prop.NewSource(0)}
	upper := &swapPlacer{imgs: []image.Image{halfFilled(blue, 40), halfFilled(blue, 20)}, pick: prop.NewSource(0)}
	c := NewComposer(&twoKids{kids: []Component{lower, upper}}, 20, 4)
	c.SetCaps(term.Caps{CellW: 10, CellH: 20})
	c.SetGraphics(graphics.Sixel{})
	c.Frame()
	if err := c.Flush(&bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	upper.pick.Set(1)
	c.Frame()
	ops, kept := c.placementOps()
	c.flusher.Encode(nil, c.frame.Cells, c.frame.Caps.Color)
	ops = c.refresh(ops, kept)
	if len(ops) != 2 || ops[0].kind != placeRefresh || ops[1].kind != placeReplace {
		t.Errorf("want the lower picture again and then the new upper one, got %+v", ops)
	}
}
