package gooey_test

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// cellSized reads the cell's height while it paints, as a component that
// draws pixels does.
type cellSized struct {
	components.Text
	saw []int
}

func (c *cellSized) Render(f *gooey.Frame) {
	c.saw = append(c.saw, f.CellH)
	c.Text.Render(f)
}

// Capabilities that change under a composition that has painted repaint it:
// nothing else tells a clean component that its cell is another size. The
// same ones again, or a new size in cells alone, repaint nothing.
func TestSetCapsAfterAFrameRepaints(t *testing.T) {
	w := &cellSized{Text: components.Text{Content: components.Str("x")}}
	c := gooey.NewComposer(w, 10, 2)
	asked := 0
	c.OnInvalidate(func() { asked++ })
	caps := term.Caps{Color: render.TrueColor, CellW: 10, CellH: 20, Cols: 10, Rows: 2}
	c.SetCaps(caps)
	c.Frame()
	asked = 0

	c.SetCaps(caps)
	caps.Cols = 99
	c.SetCaps(caps)
	if _, painted := c.Frame(); painted != 0 || asked != 0 {
		t.Fatalf("the same capabilities painted %d components and asked for %d frames, want none", painted, asked)
	}

	caps.CellH = 27
	c.SetCaps(caps)
	if asked == 0 {
		t.Error("a new cell size asked for no frame")
	}
	c.Frame()
	if n := len(w.saw); n != 2 || w.saw[n-1] != 27 {
		t.Errorf("the component painted for cells %v high, want 20 and then 27", w.saw)
	}
}
