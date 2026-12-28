package control

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
)

// An app whose tree holds a cycle runs on, with a LayoutFault. A client that
// looks at it must not take it down.
func TestALiveTreeWithACycleCanBeInspected(t *testing.T) {
	loop := &components.VStack{}
	loop.Children = []gooey.Component{loop, &components.Text{}, loop}
	c := gooey.NewComposer(loop, 20, 5)
	c.Frame()
	if c.LayoutFault() == nil {
		t.Fatal("the composer recorded no fault, so this tree has no cycle")
	}
	target := &components.Text{}
	s := NewService(composerHost{c: c}, &markup.Context{Named: map[string]gooey.Component{"t": target}})

	n, err := s.Tree(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Children) != 3 || n.ChildrenElided != 0 {
		t.Fatalf("the root has %d children and hides %d, want 3 and 0", len(n.Children), n.ChildrenElided)
	}
	for _, i := range []int{0, 2} {
		if ch := n.Children[i]; len(ch.Children) != 0 || ch.ChildrenElided != 3 {
			t.Errorf("the repeat at %d has %d children and hides %d, want 0 and 3", i, len(ch.Children), ch.ChildrenElided)
		}
	}
	if p, _ := findParent(loop, target); p != nil {
		t.Errorf("findParent found %T for a component that is not in the tree", p)
	}
	if p, i := findParent(loop, loop.Children[1]); p != loop || i != 1 {
		t.Errorf("findParent = %T, %d, want the stack, 1", p, i)
	}
}
