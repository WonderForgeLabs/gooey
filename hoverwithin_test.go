package gooey

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

// hoverBox is a container that writes down what it is told of the pointer.
// It can freeze, and it lays its children out in rows.
type hoverBox struct {
	Base
	name   string
	told   *[]string
	kids   []Component
	frozen *prop.Property[bool]
}

func (b *hoverBox) SetHoverWithin(v bool) {
	how := " out"
	if v {
		how = " in"
	}
	*b.told = append(*b.told, b.name+how)
}
func (b *hoverBox) Frozen() bool                 { return b.frozen != nil && b.frozen.Get() }
func (b *hoverBox) ChildComponents() []Component { return b.kids }
func (b *hoverBox) Measure(avail Size) Size {
	for _, k := range b.kids {
		MeasureChild(k, avail)
	}
	return avail
}
func (b *hoverBox) Arrange(r Rect) {
	b.Base.Arrange(r)
	for i, k := range b.kids {
		ArrangeChild(k, Rect{X: r.X, Y: r.Y + i, W: r.W, H: 1})
	}
}
func (b *hoverBox) Render(*Frame) {}

// TestHoverWithinIsOfTheWholeSubtree: each box on the way up from the pointer
// is told, once, when the pointer enters or leaves its subtree, with no motion
// too: when a box goes away or freezes under the pointer.
func TestHoverWithinIsOfTheWholeSubtree(t *testing.T) {
	var told []string
	frozen := prop.NewSource(false)
	leaf := func() Component { return &label{text: prop.NewSource("xxxx")} }
	a := &hoverBox{name: "a", told: &told, kids: []Component{leaf()}}
	b := &hoverBox{name: "b", told: &told, kids: []Component{leaf()}}
	root := &hoverBox{name: "root", told: &told, kids: []Component{a, b}, frozen: frozen}
	c := NewComposer(root, 8, 4)
	c.Frame()
	step := func(what string, do func(), want string) {
		t.Helper()
		told = nil
		do()
		c.Frame()
		if got := strings.Join(told, ", "); got != want {
			t.Errorf("%s: told %q, want %q", what, got, want)
		}
	}
	move := func(x, y int) func() {
		return func() { c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: x, Y: y}) }
	}
	step("onto the leaf of a", move(1, 0), "a in, root in")
	step("along it", move(2, 0), "")
	step("onto the leaf of b", move(2, 1), "a out, b in")
	step("beside both", move(2, 3), "b out")
	step("back", move(2, 1), "b in")
	step("the whole freezes", func() { frozen.Set(true) }, "b out")
	step("it is thawed, and the pointer moves", func() { frozen.Set(false); c.Frame(); move(3, 1)() }, "b in")
	step("b goes away", func() { root.kids = root.kids[:1]; c.InvalidateStructure() }, "b out")
}
