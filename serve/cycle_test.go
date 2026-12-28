package serve

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
)

func TestTreeEndsOnATreeWithACycle(t *testing.T) {
	loop := &components.VStack{}
	loop.Children = []gooey.Component{loop, &components.Text{}, loop}
	n := Tree(loop, nil)
	if len(n.Children) != 1 {
		t.Fatalf("the stack has %d nodes below it, want only the text", len(n.Children))
	}
}
