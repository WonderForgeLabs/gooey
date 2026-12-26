package gooey

import (
	"testing"

	"github.com/WonderForgeLabs/gooey/render"
)

// TestARootsMarginIsApplied is #808: the outermost element's margin used to
// do nothing, on both paint paths, and nothing said so.
//
// The bounds are what the child was given, the text is what is on the
// screen: a root that kept the whole screen and only painted less would
// still hand its children the margin's cells.
func TestARootsMarginIsApplied(t *testing.T) {
	caps := oneShotCaps() // 12x3
	for _, tc := range []struct {
		name   string
		margin Thickness
		bounds Rect
		text   string
	}{
		{"none", Thickness{}, Rect{0, 0, 12, 3}, "cccccccccccc\ncccccccccccc\ncccccccccccc\n"},
		{"each side its own", Thickness{L: 1, T: 0, R: 3, B: 1}, Rect{1, 0, 8, 2}, " cccccccc   \n cccccccc   \n            \n"},
		{"all of the screen", M(9), Rect{9, 9, 0, 0}, "            \n            \n            \n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			build := func() (root, child *oneShotStripe) {
				child = &oneShotStripe{ch: 'c'}
				root = &oneShotStripe{ch: 'r', kids: []Component{child}}
				root.LayoutProps().Margin = tc.margin
				return root, child
			}

			root, child := build()
			one := render.BufferText(Compose(root, caps, nil).Cells)
			if one != tc.text || root.Bounds() != tc.bounds || child.Bounds() != tc.bounds {
				t.Errorf("Compose: root %v, child %v, want %v; screen\n%swant\n%s",
					root.Bounds(), child.Bounds(), tc.bounds, one, tc.text)
			}

			root, child = build()
			c := NewComposer(root, caps.Cols, caps.Rows)
			t.Cleanup(c.Close)
			fr, _ := c.Frame()
			retained := render.BufferText(fr.Cells)
			if retained != tc.text || root.Bounds() != tc.bounds || child.Bounds() != tc.bounds {
				t.Errorf("Composer: root %v, child %v, want %v; screen\n%swant\n%s",
					root.Bounds(), child.Bounds(), tc.bounds, retained, tc.text)
			}
		})
	}
}

// TestARootsMarginIsMeasured: the root is measured in the room it is then
// arranged in, or a root that lays itself out in Measure (a wrapped text)
// does it for a wider line than it gets.
func TestARootsMarginIsMeasured(t *testing.T) {
	p := &measureProbe{}
	p.LayoutProps().Margin = MH(2, 1)
	Compose(p, oneShotCaps(), nil)
	if want := (Size{W: 8, H: 1}); p.got != want {
		t.Errorf("measured in %v, want %v", p.got, want)
	}
}

type measureProbe struct {
	Base
	got Size
}

func (p *measureProbe) Measure(a Size) Size { p.got = a; return a }
func (p *measureProbe) Render(*Frame)       {}

// TestAChangedRootMarginLeavesNoCellsBehind: the cells the root gives up are
// cleared by the bounds sweep, as any component's are.
func TestAChangedRootMarginLeavesNoCellsBehind(t *testing.T) {
	root := &oneShotStripe{ch: 'r'}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()
	root.LayoutProps().Margin = MH(1, 1)
	fr, _ := c.Frame()
	if got, want := render.BufferText(fr.Cells), "            \n rrrrrrrrrr \n            \n"; got != want {
		t.Errorf("after the margin changed:\n%swant\n%s", got, want)
	}
}
