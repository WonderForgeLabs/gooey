package components

import (
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// A page with a toast layer: full-width content under a host that spans
// the whole composition. It is declared last here only because that is
// how apps still write it; the host ranks itself to OverlayRankToast
// and would be on top from either position.
func toastPage(w, h int) (*ToastHost, *Canvas, *Text) {
	content := &Text{Content: Str(strings.Repeat("#", w))}
	host := &ToastHost{}
	page := &Canvas{Children: []gooey.Component{content, host}}
	return host, page, content
}

func TestToastShowPaintsTheToastOverTheContent(t *testing.T) {
	host, page, _ := toastPage(30, 4)
	c := gooey.NewComposer(page, 30, 4)
	c.Frame()
	if got := row(c.Cells(), 0); got != strings.Repeat("#", 30) {
		t.Fatalf("row 0 = %q", got)
	}

	host.Show("saved")
	_, painted := c.Frame()
	// The toast is a new paint node; the host's own node is clean and
	// stays clean — hosting the layer costs nothing per toast.
	if painted != 1 {
		t.Fatalf("showing a toast painted %d components, want 1 (the toast)", painted)
	}
	if got := row(c.Cells(), 0); !strings.HasSuffix(got, " saved") {
		t.Fatalf("row 0 = %q, want the toast in the top-right corner", got)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("settled frame painted %d components, want 0", painted)
	}
}

// Dismissing must repaint the vacated cells FROM WHAT WAS BENEATH —
// the composer's restore pass, exercised through the Dynamic-departure
// path a toast actually takes.
func TestToastDismissRestoresWhatWasBeneath(t *testing.T) {
	host, page, _ := toastPage(30, 4)
	c := gooey.NewComposer(page, 30, 4)
	c.Frame()
	toast := host.Show("saved")
	c.Frame()

	host.Dismiss(toast)
	_, painted := c.Frame()
	// Transparent containers own no cells, so only the covered content leaf
	// is restored. The toast itself has already left the composition.
	if painted != 1 {
		t.Fatalf("dismissing painted %d components, want 1 (restored leaf)", painted)
	}
	if got := row(c.Cells(), 0); got != strings.Repeat("#", 30) {
		t.Fatalf("row 0 after dismiss = %q — the vacated cells did not restore", got)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("settled frame painted %d components, want 0", painted)
	}
}

func TestToastDismissReappliesSelectedRowDecorator(t *testing.T) {
	src := prop.NewSource(numbered(10))
	sel := prop.NewSource(0)
	v := &ItemsView{
		Items:     Items(src, projectStory),
		Selected:  sel,
		Template:  titleTemplate,
		Highlight: true,
	}
	host := &ToastHost{}
	page := &Canvas{Children: []gooey.Component{v, host}}
	c := gooey.NewComposer(page, 20, 5)
	c.Frame()

	toast := host.Show("saved")
	c.Frame()
	host.Dismiss(toast)
	c.Frame()

	if !c.Cells().At(0, 0).Style.Reverse {
		t.Fatal("selected row lost its highlight after the toast was dismissed")
	}
}

func TestToastsStackDownTheCorner(t *testing.T) {
	host, page, _ := toastPage(30, 5)
	c := gooey.NewComposer(page, 30, 5)
	c.Frame()
	host.Show("first")
	host.Show("second")
	c.Frame()
	if got := row(c.Cells(), 0); !strings.HasSuffix(got, " first") {
		t.Fatalf("row 0 = %q, want the oldest toast", got)
	}
	if got := row(c.Cells(), 1); !strings.HasSuffix(got, " second") {
		t.Fatalf("row 1 = %q, want the newer toast under it", got)
	}
}

// The host spans the whole page and sits on top of the z-order, but it
// paints nothing — so its empty space must be transparent to the
// pointer. Without the opt-out a full-page toast layer shadows every
// component beneath it: no hover, no press, no click, anywhere. That is
// the bug reported as "the pixel button gives no mouse feedback" — the
// button never saw the mouse.
//
// THE REASON IS NOW STRONGER, AND DIFFERENT. This said "hit-testing
// prefers later siblings (they paint on top)", which made the shadowing
// conditional on where the host was declared — an app that put it first
// was fine. Since #465 the hit walk asks overlayOf, so the host is
// lifted for input as well and beats the page on every axis from
// anywhere. HitTestTransparent is the only thing left standing between
// an empty toast layer and every click on the page.
func TestEmptyToastHostDoesNotShadowThePointer(t *testing.T) {
	clicked := 0
	b := &Button{Content: Str("Save"), Click: gooey.Command(func() { clicked++ })}
	host := &ToastHost{}
	page := &Canvas{Children: []gooey.Component{b, host}}
	c := gooey.NewComposer(page, 30, 4)
	c.Frame()

	r := b.Bounds()
	if hit := c.Focus().HitTest(r.X, r.Y); hit != gooey.Component(b) {
		t.Fatalf("hit test under the empty host found %T, want the button", hit)
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: r.X, Y: r.Y})
	if !b.IsHovered() {
		t.Fatal("hovering through the empty toast layer did not reach the button")
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: r.X, Y: r.Y})
	if !b.IsPressed() {
		t.Fatal("pressing through the empty toast layer did not reach the button")
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: r.X, Y: r.Y})
	if clicked != 1 {
		t.Fatalf("clicking through the empty toast layer ran the command %d times, want 1", clicked)
	}
}

// A toast that IS up no longer catches the pointer over its own
// rectangle: a plain bar takes no press, so the press, the click and the
// hover all reach the button it covers (#481). This test pinned the
// opposite until the toast became gooey.PointerSparse — "a three-second
// toast over a button is three seconds of that button being unclickable
// and unhoverable" was the documented cost, and this is that button.
func TestAPlainToastPassesThePointerToWhatItCovers(t *testing.T) {
	clicked := 0
	b := &Button{Content: Str("Save"), Click: gooey.Command(func() { clicked++ })}
	gooey.LayoutOf(b).Left = 24 // under the top-right corner of a 30-wide page
	host := &ToastHost{}
	page := &Canvas{Children: []gooey.Component{b, host}}
	c := gooey.NewComposer(page, 30, 4)
	c.Frame()
	toast := host.Show("saved")
	c.Frame()

	r := toast.Bounds()
	br := b.Bounds()
	if r.X > br.X || r.Y != br.Y {
		t.Fatalf("toast at %+v does not cover the button at %+v, so nothing below "+
			"tests the press going THROUGH it", r, br)
	}
	if hit := c.Focus().HitTest(br.X, br.Y); hit != gooey.Component(b) {
		t.Fatalf("hit test under the toast found %T, want the button it covers", hit)
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: br.X, Y: br.Y})
	if !b.IsHovered() {
		t.Fatal("the covered button did not get the hover through the toast")
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: br.X, Y: br.Y})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: br.X, Y: br.Y})
	if clicked != 1 {
		t.Fatalf("clicking through the toast ran the command %d times, want 1", clicked)
	}
}

// Auto-dismiss is the Timer discipline: the goroutine posts, the UI
// loop dismisses, and stop closes AND joins so no post survives Close.
func TestToastAutoDismissPostsAndJoins(t *testing.T) {
	host, page, _ := toastPage(30, 4)
	d := gooey.NewDispatcher()
	c := gooey.NewComposer(page, 30, 4)
	c.Start(d)
	c.Frame()

	host.ShowFor("gone soon", time.Millisecond)
	c.Frame()
	if got := row(c.Cells(), 0); !strings.HasSuffix(got, " gone soon") {
		t.Fatalf("row 0 = %q, want the toast up", got)
	}
	waitFor(t, "the posted dismissal", func() bool { return d.Pending() > 0 })
	if len(host.toasts) != 1 {
		t.Fatal("the timer dismissed on its own goroutine — it must post instead")
	}
	d.Drain()
	if len(host.toasts) != 0 {
		t.Fatal("draining the dispatcher did not dismiss the toast")
	}
	c.Frame()
	if got := row(c.Cells(), 0); got != strings.Repeat("#", 30) {
		t.Fatalf("row 0 after auto-dismiss = %q", got)
	}

	// Close joins: after it returns, a fresh toast's timer never posts.
	c.Close()
	host.ShowFor("never", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if d.Pending() != 0 {
		t.Fatal("a toast shown after Close still posted a dismissal")
	}
}

// A sticky toast (non-positive duration) starts no goroutine and stays.
func TestToastStickyStartsNoTimer(t *testing.T) {
	host := &ToastHost{}
	d := gooey.NewDispatcher()
	stop := host.Start(d.Post)
	host.ShowFor("stay", -1)
	time.Sleep(2 * time.Millisecond)
	if d.Pending() != 0 {
		t.Fatal("a sticky toast posted a dismissal")
	}
	stop()
	if len(host.toasts) != 1 {
		t.Fatal("the sticky toast went away")
	}
}

// The zero-value style is reverse video; a host style is applied to
// every toast it shows.
func TestToastCarriesTheHostStyle(t *testing.T) {
	st := render.Style{Fg: render.RGB(1, 2, 3), Bg: render.RGB(9, 9, 9)}
	host, page, _ := toastPage(30, 4)
	host.Style = st
	c := gooey.NewComposer(page, 30, 4)
	c.Frame()
	host.Show("hey")
	c.Frame()
	if got := c.Cells().At(29, 0).Style; got != st {
		t.Fatalf("toast cell style = %+v, want the host style %+v", got, st)
	}
}

// The banner covers its whole rectangle, edge to edge, in BOTH the
// padded case (message shorter than the row) and the clipped case
// (message longer than the row it was given). The toast used to reach
// that by writing the string first and padding from the UNCLIPPED rune
// length — arithmetic that landed on the same cells as filling first only
// because the buffer advanced one cell per rune and the clip counted
// runes. #358 changed both: SetString advances by display width and
// clipCols clips by columns, so that pad would now stop short of the
// right edge on any row holding a wide glyph. The shared paintBanner
// fills first, so the property holds by construction rather than by a
// coincidence that has since expired; this test is what would notice if
// either form stopped covering the row.
func TestToastBannerCoversItsWholeRow(t *testing.T) {
	host, page, _ := toastPage(12, 4)
	c := gooey.NewComposer(page, 12, 4)
	c.Frame()

	// Clipped: width() is 37, the row is 12, so the toast IS the row.
	long := host.ShowFor("a message far too long for this row", -1)
	c.Frame()
	for x := 0; x < 12; x++ {
		if got := c.Cells().At(x, 0).Style; !got.Reverse || !got.Bold {
			t.Fatalf("clipped toast: cell %d style = %+v, want the toast style across the whole row", x, got)
		}
	}
	if got := row(c.Cells(), 0); got != " a message f" {
		t.Fatalf("clipped toast row = %q, want the message clipped to the row", got)
	}
	host.Dismiss(long)
	c.Frame()

	// Padded: " ok " is 4 wide in a 12-wide row, right-aligned, so cells
	// 8..11 carry the style and 0..7 belong to the content beneath.
	host.ShowFor("ok", -1)
	c.Frame()
	for x := 8; x < 12; x++ {
		if got := c.Cells().At(x, 0).Style; !got.Reverse || !got.Bold {
			t.Fatalf("padded toast: cell %d style = %+v, want the toast style", x, got)
		}
	}
	if got := c.Cells().At(7, 0).Style; got.Reverse || got.Bold {
		t.Fatalf("cell 7 style = %+v, want the content style — the toast overreached its rect", got)
	}
	if got := row(c.Cells(), 0); got != "######## ok" {
		t.Fatalf("padded toast row = %q, want the toast right-aligned over the content", got)
	}
}

// A stack taller than the host keeps the newest toasts that fit and
// clips the older ones to an empty rectangle, at a bottom corner as at a
// top one (review of #627). Placed above the host instead, a toast could
// not be clicked, since the hit walk prunes on the host's bounds, yet it
// would still be focusable and hold its timer. A clipped toast comes back
// once there is room.
func TestAnOverflowingStackClipsTheOldestToastsInsideTheHost(t *testing.T) {
	for _, corner := range []ToastCorner{ToastBottomRight, ToastTopRight} {
		host, page, _ := toastPage(30, 2)
		host.Corner = corner
		c := gooey.NewComposer(page, 30, 2)
		c.Frame()
		oldest := host.Show("one")
		host.Show("two")
		host.Show("three")
		c.Frame()
		hb := host.Bounds()
		for i, s := range host.ChildComponents() {
			b := s.(gooey.Bounded).Bounds()
			if b.Y < hb.Y || b.Y+b.H > hb.Y+hb.H {
				t.Fatalf("corner %d: toast %d at %+v, outside the host %+v", corner, i, b, hb)
			}
		}
		if b := oldest.Bounds(); b.W != 0 || b.H != 0 {
			t.Fatalf("corner %d: the oldest toast is at %+v; it does not fit and must be clipped", corner, b)
		}
		rows := row(c.Cells(), 0) + "|" + row(c.Cells(), 1)
		if strings.Contains(rows, "one") || !strings.Contains(rows, "two") || !strings.Contains(rows, "three") {
			t.Fatalf("corner %d: rows = %q, want the two newest toasts and not the oldest", corner, rows)
		}
		host.DismissAll()
		host.Show("four")
		c.Frame()
		if !strings.Contains(row(c.Cells(), 0)+row(c.Cells(), 1), "four") {
			t.Fatalf("corner %d: a toast shown into an emptied host was not placed", corner)
		}
	}
}

// A clipped toast is no focus target: FocusCommand's condition and
// FocusNewest skip it, since the user cannot see what would take focus.
func TestAClippedToastIsNoFocusTarget(t *testing.T) {
	host, _, _, _, page := actionPage(40, 1, false)
	c := gooey.NewComposer(page, 40, 1)
	c.Frame()
	host.Show("with undo") // templated: its Undo button is a focus stop
	c.Frame()
	if !host.focusable().Get() {
		t.Fatal("precondition: the templated toast is not a focus target")
	}
	host.Template = nil
	host.Show("newest") // a plain bar: no focus stop, and it pushes the first out
	c.Frame()
	if host.focusable().Get() {
		t.Fatal("FocusCommand is enabled while the only toast with a focus stop is clipped")
	}
	if host.FocusNewest() {
		t.Fatal("FocusNewest focused a toast that is clipped")
	}
}
