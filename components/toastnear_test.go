package components

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
)

// The tests for pinned toasts (#642): Near(target) places one toast
// against a component instead of in the corner stack, follows it, and
// falls back to the stack while the target cannot be pinned to.

// nearPage is a 30x8 page with one button at (4, top) to pin to, and a
// host in the default top-right corner.
func nearPage(top int) (*ToastHost, *Button, *Canvas, *gooey.Composer) {
	return nearPageOrdered(top, false)
}

// nearPageOrdered is nearPage with the host declared before the target
// when hostFirst is set. Layout walks children in document order, so
// that host arranges before the target does (see Near).
func nearPageOrdered(top int, hostFirst bool) (*ToastHost, *Button, *Canvas, *gooey.Composer) {
	host := &ToastHost{}
	target := &Button{Content: Str("Copy")} // "[ Copy ]", 8 wide
	l := gooey.LayoutOf(target)
	l.Left, l.Top = 4, top
	page := &Canvas{Children: []gooey.Component{target, host}}
	if hostFirst {
		page.Children = []gooey.Component{host, target}
	}
	c := gooey.NewComposer(page, 30, 8)
	c.Frame()
	return host, target, page, c
}

func TestANearToastSitsBelowItsTarget(t *testing.T) {
	host, target, _, c := nearPage(2)
	toast := host.ShowFor("copied", -1, Near(target))
	_, painted := c.Frame()
	tb := target.Bounds()
	want := gooey.Rect{X: tb.X, Y: tb.Y + tb.H, W: 8, H: 1}
	if got := toast.Bounds(); got != want {
		t.Fatalf("pinned toast at %+v, want %+v (below the target, left-aligned)", got, want)
	}
	// Pinning costs what a corner toast costs: the toast is the one new
	// paint node, and the target it reads does not repaint.
	if painted != 1 {
		t.Fatalf("showing a pinned toast painted %d components, want 1 (the toast)", painted)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("an idle frame with a pinned toast up painted %d components, want 0", painted)
	}
}

func TestANearToastFlipsAboveWhenThereIsNoRoomBelow(t *testing.T) {
	host, target, _, c := nearPage(7) // the last row
	toast := host.ShowFor("copied", -1, Near(target))
	c.Frame()
	tb := target.Bounds()
	if got := toast.Bounds(); got.Y != tb.Y-1 || got.X != tb.X {
		t.Fatalf("pinned toast at %+v, want the row above the target at %+v", got, tb)
	}
}

// A pinned toast takes no slot in the corner stack: a corner toast shown
// after it is still on the corner's first row.
func TestANearToastLeavesTheCornerStackAlone(t *testing.T) {
	host, target, _, c := nearPage(2)
	host.ShowFor("copied", -1, Near(target))
	corner := host.ShowFor("hi", -1)
	c.Frame()
	if got := corner.Bounds(); got != (gooey.Rect{X: 26, Y: 0, W: 4, H: 1}) {
		t.Fatalf("corner toast at %+v, want the top-right corner's first row", got)
	}
}

func TestANearToastFollowsItsTarget(t *testing.T) {
	host, target, _, c := nearPage(2)
	toast := host.ShowFor("copied", -1, Near(target))
	c.Frame()
	gooey.LayoutOf(target).Left, gooey.LayoutOf(target).Top = 10, 4
	c.InvalidateStructure()
	_, painted := c.Frame()
	tb := target.Bounds()
	if got := toast.Bounds(); got.X != tb.X || got.Y != tb.Y+tb.H {
		t.Fatalf("after the target moved to %+v the toast is at %+v; it must follow", tb, got)
	}
	// The move repaints exactly the two components that moved, and the
	// frame after it is clean: following is not a per-frame cost.
	if painted != 2 {
		t.Fatalf("moving the target painted %d components, want 2 (the target and its toast)", painted)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("the frame after the move painted %d components, want 0", painted)
	}
}

// Hidden, the target cannot be pinned to, so the toast joins the corner
// stack; visible again, it pins again.
func TestANearToastFallsBackToTheCornerWhileItsTargetIsHidden(t *testing.T) {
	host, target, _, c := nearPage(2)
	toast := host.ShowFor("copied", -1, Near(target))
	c.Frame()
	gooey.LayoutOf(target).Visibility = gooey.Collapsed
	c.InvalidateStructure()
	c.Frame()
	if got := toast.Bounds(); got != (gooey.Rect{X: 22, Y: 0, W: 8, H: 1}) {
		t.Fatalf("with its target hidden the toast is at %+v, want the top-right corner", got)
	}
	gooey.LayoutOf(target).Visibility = gooey.Visible
	c.InvalidateStructure()
	c.Frame()
	tb := target.Bounds()
	if got := toast.Bounds(); got.Y != tb.Y+tb.H {
		t.Fatalf("with its target back the toast is at %+v; it must pin again below %+v", got, tb)
	}
}

func TestANearToastFallsBackToTheCornerWhenItsTargetLeavesTheTree(t *testing.T) {
	host, target, page, c := nearPage(2)
	toast := host.ShowFor("copied", -1, Near(target))
	c.Frame()
	page.Children = []gooey.Component{host}
	c.InvalidateStructure()
	c.Frame()
	if got := toast.Bounds(); got != (gooey.Rect{X: 22, Y: 0, W: 8, H: 1}) {
		t.Fatalf("with its target gone the toast is at %+v, want the top-right corner", got)
	}
}

// Two toasts pinned to one target do not overlap: the second goes
// beyond the first.
func TestToastsPinnedToOneTargetDoNotOverlap(t *testing.T) {
	host, target, _, c := nearPage(2)
	a := host.ShowFor("one", -1, Near(target))
	b := host.ShowFor("two", -1, Near(target))
	c.Frame()
	ab, bb := a.Bounds(), b.Bounds()
	if ab.Y == bb.Y {
		t.Fatalf("both pinned toasts are on row %d", ab.Y)
	}
	tb := target.Bounds()
	if ab.Y != tb.Y+tb.H || bb.Y != ab.Y+ab.H {
		t.Fatalf("pinned toasts at rows %d and %d, want %d and %d", ab.Y, bb.Y, tb.Y+tb.H, tb.Y+tb.H+1)
	}
}

// Near(nil) is the corner, so a caller with an optional target needs no
// branch.
func TestNearNilIsTheCorner(t *testing.T) {
	host, _, _, c := nearPage(2)
	toast := host.ShowFor("hi", -1, Near(nil))
	c.Frame()
	if got := toast.Bounds(); got != (gooey.Rect{X: 26, Y: 0, W: 4, H: 1}) {
		t.Fatalf("Near(nil) toast at %+v, want the corner", got)
	}
}

// A pinned toast is never clipped. One that the overflowing corner stack
// clipped while its target was hidden is placed against the target again,
// with real bounds, once the target is back (review of #627 and #643).
func TestAToastClippedInTheCornerIsPlacedWhenItsTargetComesBack(t *testing.T) {
	host, target, _, c := nearPage(2)
	gooey.LayoutOf(target).Visibility = gooey.Collapsed
	c.InvalidateStructure()
	c.Frame()
	toast := host.ShowFor("copied", -1, Near(target))
	for range 8 { // the host is 8 rows: eight newer bars push it out
		host.ShowFor("filler", -1)
	}
	c.Frame()
	if b := toast.Bounds(); b.W != 0 || b.H != 0 {
		t.Fatalf("precondition: the oldest corner toast is at %+v, want it clipped", b)
	}
	gooey.LayoutOf(target).Visibility = gooey.Visible
	c.InvalidateStructure()
	c.Frame()
	tb := target.Bounds()
	if got := toast.Bounds(); got != (gooey.Rect{X: tb.X, Y: tb.Y + tb.H, W: 8, H: 1}) || toast.clipped {
		t.Fatalf("with its target back the toast is at %+v (clipped=%v); want it pinned below %+v", got, toast.clipped, tb)
	}
}

// A host declared BEFORE its target arranges first, so it reads the
// target's bounds from the frame before: the toast follows a move one
// frame late, and a frame that nothing else asks for never comes. This
// pins that documented limit (Near's godoc, #514 for the shared fix); a
// change that removes the lag must change this test with it.
func TestAHostDeclaredBeforeItsTargetFollowsAMoveOneFrameLate(t *testing.T) {
	host, target, _, c := nearPageOrdered(2, true)
	toast := host.ShowFor("copied", -1, Near(target))
	c.Frame()
	if got, tb := toast.Bounds(), target.Bounds(); got.Y != tb.Y+tb.H {
		t.Fatalf("precondition: with the target still the toast is at %+v, want below %+v", got, tb)
	}
	old := toast.Bounds()
	gooey.LayoutOf(target).Left, gooey.LayoutOf(target).Top = 10, 4
	c.InvalidateStructure()
	c.Frame()
	if got := toast.Bounds(); got != old {
		t.Fatalf("on the move's frame the toast is at %+v; a host-first toast reads last frame's target and must still be at %+v", got, old)
	}
	c.Frame()
	if got, tb := toast.Bounds(), target.Bounds(); got.X != tb.X || got.Y != tb.Y+tb.H {
		t.Fatalf("one frame later the toast is at %+v, want below the moved target %+v", got, tb)
	}
}
