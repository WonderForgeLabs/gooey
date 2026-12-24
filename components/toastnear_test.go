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
	_, painted := c.Frame()
	if got := toast.Bounds(); got != (gooey.Rect{X: 22, Y: 0, W: 8, H: 1}) {
		t.Fatalf("with its target hidden the toast is at %+v, want the top-right corner", got)
	}
	// Each transition repaints the two components whose rectangles
	// changed, the target (its cells are cleared, or drawn again) and
	// the toast that moved with it, and the frame after each is clean.
	if painted != 2 {
		t.Fatalf("hiding the target painted %d components, want 2 (the target and its toast)", painted)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("the frame after the hide painted %d components, want 0", painted)
	}
	gooey.LayoutOf(target).Visibility = gooey.Visible
	c.InvalidateStructure()
	_, painted = c.Frame()
	tb := target.Bounds()
	if got := toast.Bounds(); got.Y != tb.Y+tb.H {
		t.Fatalf("with its target back the toast is at %+v; it must pin again below %+v", got, tb)
	}
	if painted != 2 {
		t.Fatalf("showing the target again painted %d components, want 2 (the target and its toast)", painted)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("the frame after the show painted %d components, want 0", painted)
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

// Layout runs every frame, so a pinned toast that stays up must not
// allocate in Arrange: the host keeps its scratch between frames.
func TestArrangingAPinnedToastAllocatesNothing(t *testing.T) {
	host, target, _, c := nearPage(2)
	host.ShowFor("copied", -1, Near(target))
	host.ShowFor("hi", -1)
	c.Frame()
	if n := testing.AllocsPerRun(100, func() { host.Arrange(host.Bounds()) }); n != 0 {
		t.Fatalf("Arrange with a pinned toast up allocated %v times per run, want 0", n)
	}
}

// Once the last pinned toast is gone the host keeps no reference to its
// target, so a target the page removes can be collected.
func TestTheHostForgetsTargetsOnceNoToastIsPinned(t *testing.T) {
	host, target, _, c := nearPage(2)
	pinned := host.ShowFor("copied", -1, Near(target))
	c.Frame()
	if len(host.pinBase) == 0 {
		t.Fatal("the pinned toast's target was never recorded")
	}
	host.Dismiss(pinned)
	c.Frame()
	if n := len(host.pinBase) + len(host.pinAnchors) + len(host.pinRefused); n != 0 {
		t.Fatalf("the host still holds %d targets with no pinned toast up", n)
	}
}

// nearPageAt is a 30x8 page with buttons at the given (left, top)
// positions and a host in corner, declared after them.
func nearPageAt(corner ToastCorner, at ...[2]int) (*ToastHost, []*Button, *gooey.Composer) {
	host := &ToastHost{Corner: corner}
	var kids []gooey.Component
	var targets []*Button
	for _, p := range at {
		b := &Button{Content: Str("Copy")} // "[ Copy ]", 8 wide
		l := gooey.LayoutOf(b)
		l.Left, l.Top = p[0], p[1]
		kids = append(kids, b)
		targets = append(targets, b)
	}
	page := &Canvas{Children: append(kids, host)}
	c := gooey.NewComposer(page, 30, 8)
	c.Frame()
	return host, targets, c
}

func overlap(a, b gooey.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// Below its target the toast would cover the corner stack's second
// toast, so it goes above.
func TestAPinnedToastFlipsAboveRatherThanCoverTheCornerStack(t *testing.T) {
	host, ts, c := nearPageAt(ToastBottomRight, [2]int{22, 5})
	host.ShowFor("first", -1)
	second := host.ShowFor("hi", -1)
	pinned := host.ShowFor("copied", -1, Near(ts[0]))
	c.Frame()
	if overlap(pinned.Bounds(), second.Bounds()) {
		t.Fatalf("pinned toast at %+v covers the corner toast at %+v", pinned.Bounds(), second.Bounds())
	}
	if got, tb := pinned.Bounds(), ts[0].Bounds(); got.Y != tb.Y-1 {
		t.Fatalf("pinned toast at %+v, want the row above its target at %+v", got, tb)
	}
}

// Two targets side by side: the second toast would cover the first, so
// it goes above its own target.
func TestToastsPinnedToNeighbouringTargetsDoNotOverlap(t *testing.T) {
	host, ts, c := nearPageAt(ToastTopRight, [2]int{2, 3}, [2]int{10, 3})
	a := host.ShowFor("copied to clipboard", -1, Near(ts[0]))
	b := host.ShowFor("saved", -1, Near(ts[1]))
	c.Frame()
	if overlap(a.Bounds(), b.Bounds()) {
		t.Fatalf("pinned toasts overlap: %+v and %+v", a.Bounds(), b.Bounds())
	}
	if got, tb := b.Bounds(), ts[1].Bounds(); got.Y != tb.Y-1 {
		t.Fatalf("second pinned toast at %+v, want the row above its target at %+v", got, tb)
	}
}

// The host only flips; it does not search for a free cell. With both
// sides taken, the toast stays below its target and overlaps (see
// placePinned and Near).
func TestAPinnedToastWithBothSidesTakenStaysBelow(t *testing.T) {
	host, ts, c := nearPageAt(ToastBottomRight, [2]int{22, 6})
	host.ShowFor("one", -1)
	host.ShowFor("two", -1)
	host.ShowFor("three", -1)
	pinned := host.ShowFor("copied", -1, Near(ts[0]))
	c.Frame()
	if got, tb := pinned.Bounds(), ts[0].Bounds(); got.Y != tb.Y+tb.H {
		t.Fatalf("pinned toast at %+v, want below its target at %+v", got, tb)
	}
}
