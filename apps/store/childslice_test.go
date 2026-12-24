package main

import (
	"slices"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
)

// childSink makes the result escape, as it does in the walk's call through an
// interface. Without it the compiler can put a new slice on the stack, and
// the count below is 0 for code that builds one per call.
var childSink []gooey.Component

// The hit walk asks for the children on every motion event, so the answer is
// kept, and it follows a change (#725).
func TestTheChildSliceIsKeptAndFollowsAChange(t *testing.T) {
	one, two := &components.Text{}, &components.Text{}
	w := &Modal{child: one}
	w.ChildComponents()
	if n := testing.AllocsPerRun(100, func() { childSink = w.ChildComponents() }); n != 0 {
		t.Errorf("asking for the children allocated %v times, want 0", n)
	}
	w.child = two
	if got := w.ChildComponents(); !slices.Equal(got, []gooey.Component{two}) {
		t.Errorf("after the child changed: the children are %v", got)
	}
	w.child = nil
	if got := w.ChildComponents(); !slices.Equal(got, []gooey.Component{}) {
		t.Errorf("with no child: the children are %v", got)
	}
}
