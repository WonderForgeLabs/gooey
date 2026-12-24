package main

import (
	"slices"
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

// childSink makes the result escape, as it does in the walk's call through an
// interface. Without it the compiler can put a new slice on the stack, and
// the count below is 0 for code that builds one per call.
var childSink []gooey.Component

// The hit walk asks for the children on every motion event, so the answer is
// kept, and it follows a change (#725).
func TestTheChildSliceIsKeptAndFollowsAChange(t *testing.T) {
	a, b := &dockPane{Title: "a"}, &dockPane{Title: "b"}
	w := &dockHost{dock: &dockModel{panes: []*dockPane{a}}}
	w.ChildComponents()
	if n := testing.AllocsPerRun(100, func() { childSink = w.ChildComponents() }); n != 0 {
		t.Errorf("asking for the children allocated %v times, want 0", n)
	}
	w.dock.panes = append(w.dock.panes, b)
	if got := w.ChildComponents(); !slices.Equal(got, []gooey.Component{a, b}) {
		t.Errorf("after a pane was added: the children are %v", got)
	}
	w.dock.panes[0], w.dock.panes[1] = b, a
	if got := w.ChildComponents(); !slices.Equal(got, []gooey.Component{b, a}) {
		t.Errorf("after two panes changed places: the children are %v", got)
	}
}
