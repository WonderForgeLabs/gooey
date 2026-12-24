package components

import (
	"slices"
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

// TestALiveHostCostsNothingPerMotionEvent is the arm the root package
// cannot write: gooey.TestTheHitWalkAllocatesNothing measures the walk
// against fixtures of its own, and the two hosts are only reachable from
// here. HitTest runs on every uncaptured motion report, one per cell the
// pointer crosses, and calls ChildComponents of each container it is over.
// Both hosts used to build a fresh slice there (#513).
func TestALiveHostCostsNothingPerMotionEvent(t *testing.T) {
	t.Run("toast", func(t *testing.T) {
		host, page, content := toastPage(20, 5)
		c := gooey.NewComposer(page, 20, 5)
		t.Cleanup(c.Close)
		c.Frame()
		m := gooey.NewFocusManager(page)

		if hit := m.HitTest(0, 0); hit != gooey.Component(content) {
			t.Fatalf("HitTest(0,0) = %T before any toast; want the content under the "+
				"host, so the counts below are a walk that descended through it", hit)
		}
		if n := testing.AllocsPerRun(100, func() { m.HitTest(0, 0) }); n != 0 {
			t.Errorf("an empty ToastHost cost %v allocations per HitTest, want 0", n)
		}

		host.Show("saved")
		c.Frame()
		if n := testing.AllocsPerRun(100, func() { m.HitTest(0, 0) }); n != 0 {
			t.Errorf("a ToastHost with one live toast cost %v allocations per HitTest, want 0", n)
		}
	})

	t.Run("adornment", func(t *testing.T) {
		_, _, marker, _, page := formPage(30)
		c := gooey.NewComposer(page, 30, 4)
		t.Cleanup(c.Close)
		c.Frame()
		if !marker.IsShown() {
			t.Fatal("the form's marker is not shown, so the layer is empty and the " +
				"count below is measuring the empty case the toast arm already covers")
		}
		m := gooey.NewFocusManager(page)
		if n := testing.AllocsPerRun(100, func() { m.HitTest(0, 0) }); n != 0 {
			t.Errorf("an AdornmentLayer holding one marker cost %v allocations per HitTest, want 0", n)
		}
	})
}

// TestAHostsChildrenFollowEveryChange pins the other half of keeping the
// slice: each way in and out drops it, and the one a caller already holds
// stays whole, because a walk can be inside it when a toast goes.
func TestAHostsChildrenFollowEveryChange(t *testing.T) {
	check := func(when string, host gooey.Container, want ...gooey.Component) {
		t.Helper()
		if got := host.ChildComponents(); !slices.Equal(got, want) {
			t.Errorf("%s: the children are %v, want %v", when, got, want)
		}
	}

	host := &ToastHost{MaxVisible: 2}
	a := host.ShowFor("a", -1)
	check("one shown", host, a)
	b := host.ShowFor("b", -1)
	check("two shown", host, a, b)
	held := host.ChildComponents()
	c := host.ShowFor("c", -1)
	check("a third pushed the oldest out", host, b, c)
	host.Dismiss(b)
	check("one dismissed", host, c)
	if !slices.Equal(held, []gooey.Component{a, b}) {
		t.Errorf("the slice handed out earlier became %v", held)
	}

	stays, leaves := &nilAnchored{}, &nilAnchored{}
	layer := &AdornmentLayer{}
	layer.Add(stays)
	check("one added", layer, stays)
	layer.Add(leaves)
	check("two added", layer, stays, leaves)
	layer.Remove(leaves)
	check("one removed", layer, stays)
	layer.Arrange(gooey.Rect{W: 10, H: 5})
	layer.ArrangeLate()
	check("the layer dropped the one without an anchor", layer)
}

// TestASingleChildContainerKeepsItsSlice is the same cost for the containers
// that are on most pages (#725), and the same two promises: the answer follows
// Child, and a slice handed out earlier stays as it was.
func TestASingleChildContainerKeepsItsSlice(t *testing.T) {
	one, two := &Text{Content: Str("one")}, &Text{Content: Str("two")}
	border, frozen := &Border{Child: one}, &Frozen{Child: one}
	seg := &Segmented{Options: Strs([]string{"a"}), Child: one}
	for _, tc := range []struct {
		name string
		w    gooey.Container
		set  func(gooey.Component)
	}{
		{"Border", border, func(c gooey.Component) { border.Child = c }},
		{"Frozen", frozen, func(c gooey.Component) { frozen.Child = c }},
		{"Segmented", seg, func(c gooey.Component) { seg.Child = c }},
	} {
		held := tc.w.ChildComponents()
		if n := testing.AllocsPerRun(100, func() { tc.w.ChildComponents() }); n != 0 {
			t.Errorf("%s: asking for the children allocated %v times, want 0", tc.name, n)
		}
		tc.set(two)
		if got := tc.w.ChildComponents(); !slices.Equal(got, []gooey.Component{two}) {
			t.Errorf("%s: after Child changed the children are %v, want the new one", tc.name, got)
		}
		if !slices.Equal(held, []gooey.Component{one}) {
			t.Errorf("%s: the slice handed out earlier became %v", tc.name, held)
		}
	}
	seg.Child = nil
	if got := seg.ChildComponents(); len(got) != 0 {
		t.Errorf("a Segmented with no Child has the children %v", got)
	}
}
