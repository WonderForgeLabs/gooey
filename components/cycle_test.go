package components

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

// The searches run on live trees, and a live tree can hold a cycle: the app
// runs on, with a LayoutFault.
func TestTheSearchesEndOnATreeWithACycle(t *testing.T) {
	in, out, hidden := &Text{}, &Text{}, &Text{}
	loop, dark := &VStack{}, &VStack{Children: []gooey.Component{hidden}}
	dark.LayoutProps().Visibility = gooey.Hidden
	loop.Children = []gooey.Component{loop, in, dark, loop}

	if !inTree(loop, in) || !inTree(loop, hidden) || inTree(loop, out) || inTree(loop, nil) || inTree(nil, in) {
		t.Error("inTree is wrong about what is below the root")
	}
	if !visiblyReachable(loop, in) || visiblyReachable(loop, hidden) || visiblyReachable(loop, out) {
		t.Error("visiblyReachable is wrong about what can be seen")
	}
	if hasFocusStop(loop) {
		t.Error("hasFocusStop found one, and there is none")
	}
	if l := findAdornmentLayer(loop); l != nil {
		t.Error("findAdornmentLayer found one, and there is none")
	}
	first, last := &AdornmentLayer{}, &AdornmentLayer{}
	loop.Children = append(loop.Children, first, &Button{}, last)
	if !hasFocusStop(loop) {
		t.Error("hasFocusStop did not find the button")
	}
	if findAdornmentLayer(loop) != last {
		t.Error("findAdornmentLayer must answer the last layer")
	}
}
