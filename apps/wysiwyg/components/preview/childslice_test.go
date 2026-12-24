package preview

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
	w := &Pane{}
	w.Swap(one)
	w.ChildComponents()
	if n := testing.AllocsPerRun(100, func() { childSink = w.ChildComponents() }); n != 0 {
		t.Errorf("asking for the children allocated %v times, want 0", n)
	}
	w.Swap(two)
	if got := w.ChildComponents(); !slices.Equal(got, []gooey.Component{two}) {
		t.Errorf("after a swap: the children are %v", got)
	}
	o := &Overlay{}
	w.BindOverlay(o)
	if got := w.ChildComponents(); !slices.Equal(got, []gooey.Component{two, o}) {
		t.Errorf("with an overlay: the children are %v", got)
	}
}
