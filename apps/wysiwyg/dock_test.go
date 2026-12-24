package main

// The dock's contract tests. Three of them are DAMAGE COUNTS, and those
// are the only assertions in this file that could catch the failure they
// are about: "the pane is not showing" is equally true of a pane that
// vanished for free and of one that repainted the entire page on the way
// out, and a bounds assertion or a cell assertion cannot tell those
// apart.

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
)

// dockFixture composes the SHIPPED page — not a hand-written miniature —
// because what is being tested is the arrangement the user gets. A
// miniature dock would pass while the real one was mis-declared.
func dockFixture(t *testing.T) (*editor, *gooey.Composer) {
	t.Helper()
	ed, root := buildPage(t)
	c := gooey.NewComposer(root, 150, 44)
	c.Frame()
	settle(t, c)
	return ed, c
}

func pane(t *testing.T, ed *editor, id string) *dockPane {
	t.Helper()
	p := ed.dock.ByID(id)
	if p == nil {
		t.Fatalf("no pane %q in the dock", id)
	}
	return p
}

// rowText reads w CELLS of row y — the assertion primitive for "is
// anything drawn here", and the only SPAN reader in this package.
// designmode_test.go's screen() reads a whole plane and goes through
// render.RowText, which is the whole-row form of the same read.
//
// Text(), NOT .Rune: a continuation cell — the second column of a wide
// glyph — carries render.Continuation, and writing that rune out puts a
// literal marker in the row. CLAUDE.md names that helper shape as the
// reason no fixture in six packages could hold a wide glyph and be
// asserted on, so a second copy reading .Rune reopens exactly that.
// This package and apps/wysiwyg/components/panel are converted; the
// rest are not, and the fixtures they cannot hold are #516.
// HOW MANY READERS THERE ARE is deliberately not written. A count in
// prose is a sample taken once, #516 exists to change this one, and
// every conversion that lands makes such a number wrong with nothing
// red. It cannot even be taken cleanly: whether a whole-plane reader
// and a helper that slices a row by index count as span readers is an
// argument a number invites and cannot settle. Raised in review of
// #502.
//
// Derive the PLANE ACCESSES with
//
//	grep -rlE 'Cells(\(\))?\.At\(' --include='*_test.go' apps/wysiwyg
//
// AND READERS ARE A SUBSET OF THEM, which is the honest scope of that
// command and the third spelling of this paragraph. Measured on this
// tree it answers six files, of which two hold a span reader: this one
// and components/panel/panel_test.go. The other four are single-cell
// probes — noticeseparation_test.go and statusaddr_test.go and
// tracks_test.go read a .Rune, railheight_test.go reads a Style.Bg and
// no text at all — and a single-cell identity check against a literal
// is not the shape #516 is about.
//
// IT MISSES IN THE OTHER DIRECTION TOO: docs_test.go binds
// `b := f.Cells` and then walks `b.At(x, y).Rune` over the whole plane,
// so a hand-rolled .Rune walk in this package is invisible to the
// command offered for finding them — the receiver is an alias rather
// than the `Cells` selector. A grep keys on a spelling; what #516 is
// scoped by is what the code DOES.
//
// AND WHAT THAT ONE DOES IS WHY IT MUST NOT BE CONVERTED. It is a
// control-character probe (docs_test.go, the loop under docsSel):
//
//	r := b.At(x, y).Rune
//	if r == render.Continuation { continue }
//	if (r < 0x20 && r != 0) || r == 0x7f { ... }
//
// Cell.Text() can express neither test — it answers "" for a
// Continuation and a string for everything else, so the sentinel
// comparison and the < 0x20 range check both disappear, and with them
// the guard. Naming it as the walk the grep misses reads as pending
// #516 work; it is the one site in this package whose .Rune is
// LOAD-BEARING. Raised in review of #502.
//
// THE ALTERNATION HAS TO BE A GROUP, which is why the pattern is an
// ERE and not either shorter spelling. `Cells\.At\(` misses
// `c.Cells().At(` — how the panel package reads its plane, including
// the copy of THIS helper named two lines up. And the BRE
// `Cells()\?\.At(` is wrong the other way: in a basic regexp `\?`
// applies to the single preceding character, so `()\?` is a literal `(`
// followed by an OPTIONAL `)`, the parenthesised call becomes
// mandatory, and the match drops from six files to two — measured.
// Raised in review of #502.
//
// W IS A COLUMN COUNT. A caller with a string in hand wants
// render.StringWidth of it, not len([]rune(…)) — those differ by one
// per wide glyph, and the rune count reads short, dropping the end of
// the very label being checked.
//
// IT RETURNS THE SPAN, TRAILING BLANKS AND ALL, and so does the
// same-named reader in apps/wysiwyg/components/panel. A helper that
// trimmed would decide part of every equality assertion made through it
// — tracks_test.go's two gutter checks compare a rendered track spec
// against that spec exactly — so the trim belongs at the call site that
// wants it, where it is one visible call. Raised in review of #502.
func rowText(f *gooey.Frame, y, x, w int) string {
	var sb strings.Builder
	for i := 0; i < w; i++ {
		sb.WriteString(f.Cells.At(x+i, y).Text())
	}
	return sb.String()
}

// wideLabel is two glyphs and FOUR columns — the discriminating shape,
// since a rune count answers 2 and a column count answers 4.
//
// ABOVE the next doc comment, not between it and its function. A
// declaration inserted between a doc comment and the function it
// documents STEALS it: godoc reads the paragraph as the declaration's
// and leaves the function undocumented — measured with go/parser, and
// the same fusion render/width.go records. Raised in review of #502.
const wideLabel = "世界"

// TestRowTextReturnsTheWholeSpan is the contract above, pinned. Every
// other caller reads a span it expects to be full, so none of them can
// tell a reader that returns the blanks from one that eats them — the
// difference only shows where the span is WIDER than what was drawn into
// it, which is why this fixture is eight cells holding two.
func TestRowTextReturnsTheWholeSpan(t *testing.T) {
	c := gooey.NewComposer(&components.Text{Content: components.Str("hi")}, 8, 1)
	t.Cleanup(c.Close)
	f, _ := c.Frame()
	if got, want := rowText(f, 0, 0, 8), "hi      "; got != want {
		t.Errorf("rowText read %q across eight cells holding %q, want %q. A span "+
			"reader returns the span: trimming here decides part of every equality "+
			"assertion made through it, at the one site that cannot see the decision",
			got, "hi", want)
	}

	// AND A WIDE GLYPH, which is the OTHER half of this helper's contract
	// and the half the ASCII fixture above cannot see. A continuation
	// cell carries render.Continuation, so writing .Rune out puts a
	// literal U+FFFD in the row — reverting both copies of this helper
	// to WriteRune(….Rune) left the whole apps/wysiwyg tree GREEN,
	// measured, because every fixture in it is ASCII and agrees with
	// itself under either rule. CLAUDE.md's recipe exactly: a glyph
	// whose column count and rune count differ, in a span wider than
	// what was drawn into it, so the trim rule and the continuation rule
	// are pinned by one read. Raised in review of #502.
	//
	// CLOSED, like every other Composer in this package. Nothing leaks
	// today — Close is stopAll and a bare Text registers no Startable —
	// so this is a convention being held rather than a leak being
	// repaired, and a convention is cheapest to hold while the pair is
	// being written. Raised in review of #502.
	c2 := gooey.NewComposer(&components.Text{Content: components.Str(wideLabel)}, 8, 1)
	t.Cleanup(c2.Close)
	f, _ = c2.Frame()

	// THE COUNTEREXAMPLE IS READ, NOT SPELLED. A literal for it is a
	// second answer about the same eight cells, free to disagree with
	// `want` the moment the fixture changes shape — which is the drift
	// boxBefore's row return exists to prevent one file over. Reading it
	// puts the claim and the cells on one source, where a hand-computed
	// one has to get the trailing blanks right by hand and says so
	// nowhere. Raised in review of #502.
	var runeRead strings.Builder
	for x := 0; x < 8; x++ {
		runeRead.WriteRune(f.Cells.At(x, 0).Rune)
	}
	if got, want := rowText(f, 0, 0, 8), wideLabel+"    "; got != want {
		t.Errorf("rowText read %q over a row holding %q, want %q. Under a .Rune "+
			"read the same eight cells are %q — the continuation marker rendered "+
			"as a literal rune, which is the defect this helper exists to avoid",
			got, wideLabel, want, runeRead.String())
	}
}

// TestHideIsNotCollapse is the central discrimination test, and it is
// written as one test rather than two because the whole claim is that the
// two operations DIFFER. Two separate tests would each pass against an
// implementation where hide and collapse were the same call.
func TestHideIsNotCollapse(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties")
	before := props.Bounds()
	if before.W <= 0 || before.H <= 0 {
		t.Fatalf("the PROPERTIES pane is %+v before anything happened", before)
	}

	// HIDE: the pane keeps its bounds. That is the user's rule ("it keeps
	// its state and its size") and it is gooey.Hidden's definition —
	// occupies space, renders no content, and is not hit-tested. This
	// said "does not paint", the same retired wording dock.go quoted;
	// raised in review of #458.
	ed.dock.ToggleHidden(props)
	settle(t, c)
	if got := props.Bounds(); got != before {
		t.Errorf("hiding moved the pane from %+v to %+v; a HIDDEN pane keeps its size, "+
			"and a dock whose columns reflow when a pane is hidden is a dock that "+
			"rearranges itself under the user", before, got)
	}

	// And back, so the collapse half starts from the same place.
	ed.dock.ToggleHidden(props)
	settle(t, c)
	if got := props.Bounds(); got != before {
		t.Fatalf("showing the pane again left it at %+v, want %+v", got, before)
	}

	// COLLAPSE: the pane shrinks to its header row. This is the operation
	// that reclaims space, and it must NOT be what hide did.
	ed.dock.ToggleCollapsed(props)
	settle(t, c)
	got := props.Bounds()
	if got.H != headerH {
		t.Errorf("collapsing left the pane %d rows tall, want %d — a collapsed pane is "+
			"its header and nothing else", got.H, headerH)
	}
	if got == before {
		t.Error("collapsing changed nothing about the pane's bounds; collapse and hide " +
			"have become the same operation")
	}
}

// TestHidingAPaneBlanksItsContentAndKeepsItsSubtree is the pair of facts
// that a hidden CONTAINER forces, and it is the reason hiding a pane is
// two property writes rather than one.
//
// Hidden is one node's property: the sweep erases a hidden container's
// old rect, but its Visible children still paint. So hiding the pane
// alone would erase the header and leave every child painting where it
// was — the pane would "vanish" with its contents still on screen. The
// content is Collapsed as well, which takes it out of layout and out of
// paint while leaving the component itself in the tree.
func TestHidingAPaneBlanksItsContentAndKeepsItsSubtree(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties")
	b := props.Bounds()

	f, _ := c.Frame()
	live := rowText(f, b.Y+2, b.X, b.W)
	if strings.TrimSpace(live) == "" {
		t.Fatalf("the PROPERTIES pane draws nothing at row %d before hiding; this test "+
			"would pass vacuously", b.Y+2)
	}

	// What "keeps its state" means is that the components HOLDING state
	// are the same pointers afterwards — not that the subtree has the
	// same shape.
	//
	// THE SHAPE DOES NOT SURVIVE, and finding that out is what this test
	// is worth. A collapsed component measures zero, and ItemsView is a
	// Dynamic container that realizes only the rows it can actually see —
	// so at zero height it realizes none, and the subtree collapses from
	// about a hundred components to a dozen. That is correct: a realized
	// row is DERIVED from the item source, not state, and it is rebuilt
	// from the same data on the way back.
	//
	// What must survive is what a rebuild could not restore: the caret in
	// a TextBox, which is component-local and has no other home. So the
	// assertion is on the declared components by identity, and the row
	// count is recorded rather than asserted.
	before := statefulKids(props)
	if len(before) == 0 {
		t.Fatal("the PROPERTIES pane holds no state-carrying components; this test would " +
			"pass against an implementation that discarded the entire subtree")
	}
	beforeAll := 0
	walkTree(props, func(gooey.Component) { beforeAll++ })

	ed.dock.ToggleHidden(props)
	settle(t, c)
	f, _ = c.Frame()
	for dy := 0; dy < b.H; dy++ {
		if got := rowText(f, b.Y+dy, b.X, b.W); strings.TrimSpace(got) != "" {
			t.Errorf("row %d of the hidden pane still reads %q; the pane's own chrome was "+
				"erased but its children painted over the erasure", b.Y+dy, got)
			break
		}
	}

	afterAll := 0
	walkTree(props, func(gooey.Component) { afterAll++ })
	t.Logf("hidden pane subtree: %d components -> %d (the difference is ItemsView's "+
		"realized rows, which are derived and come back)", beforeAll, afterAll)

	after := statefulKids(props)
	if len(after) != len(before) {
		t.Fatalf("the hidden pane holds %d state-carrying components, was %d; hiding is "+
			"supposed to keep them — a TextBox's caret is component-local and a rebuild "+
			"cannot restore it", len(after), len(before))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("state-carrying component %d was REPLACED while the pane was hidden; "+
				"a replaced TextBox has a caret at 0 and the user's next character lands "+
				"mid-word", i)
		}
	}

	// And it comes back. A pane that hides cheaply and cannot be revealed
	// is not a pane, it is a deletion.
	ed.dock.ToggleHidden(props)
	settle(t, c)
	f, _ = c.Frame()
	if got := rowText(f, b.Y+2, b.X, b.W); strings.TrimSpace(got) == "" {
		t.Error("revealing the pane left it blank")
	}
}

// statefulKids is every component in the subtree whose state a rebuild
// could not restore. Today that is the TextBox (its caret) and the
// ItemsView (its scroll offset); both are DECLARED components, so both
// must survive by identity.
func statefulKids(root gooey.Component) []gooey.Component {
	var out []gooey.Component
	walkTree(root, func(k gooey.Component) {
		switch k.(type) {
		case *components.TextBox, *components.ItemsView:
			out = append(out, k)
		}
	})
	return out
}

// TestHidingAPaneCostsFarLessThanTheTree is the damage pin, and it is the
// assertion the task asked for by name.
//
// The number is not a guess and it is not free: on the frame a pane
// turns Hidden, the Composer's visibility sweep repaints every Visible
// node that intersects the pane's old rect (restoreUnder). Here the
// subtree is Collapsed, so none of it is in that rect — which is exactly
// why the count stays small, and exactly what would change if the pair
// were split back into one write.
func TestHidingAPaneCostsFarLessThanTheTree(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties")

	total := 0
	walkTree(c.Root(), func(gooey.Component) { total++ })

	ed.dock.ToggleHidden(props)
	_, painted := c.Frame()
	if painted == 0 {
		t.Fatal("hiding a pane repainted nothing at all: the pane did not leave the " +
			"screen, so every count below measures nothing")
	}
	t.Logf("hide repainted %d of %d components", painted, total)
	// A quarter of the tree is the ceiling. Loose enough to survive
	// another pane being added to the shell, tight enough that a hide
	// which re-mounts or re-composes — the failure this is watching for —
	// blows straight through it.
	if painted > total/4 {
		t.Errorf("hiding one pane repainted %d of %d components; damage %v", painted, total, c.Damage())
	}
	if _, again := c.Frame(); again != 0 {
		t.Errorf("the frame after a hide repainted %d with nothing changed: the count "+
			"above is not damage", again)
	}
}

// TestCollapsingCostsMoreThanHiding, MEASURED rather than assumed, and it
// is the second half of the hide/collapse distinction — this time in the
// currency the framework actually spends.
//
// Collapsing reflows the slot: the pane shrinks and its slot-mates grow,
// so every one of them changes bounds and every changed bound is a
// repaint. Hiding reflows nothing. If these two ever cost the same, one
// of them has stopped doing what it says.
func TestCollapsingCostsMoreThanHiding(t *testing.T) {
	ed, c := dockFixture(t)

	// Two panes share the LEFT slot, so collapsing one has a neighbour to
	// hand the space to. Without that the two operations legitimately
	// cost the same and this test would be measuring nothing.
	ex := pane(t, ed, "explorer")
	if got := dockSlot(pane(t, ed, "tools").slot.Get()); got != dockLeft {
		t.Fatalf("the fixture assumes TOOLS shares the LEFT slot with EXPLORER; it is in %s", slotName(got))
	}

	ed.dock.ToggleHidden(ex)
	_, hidden := c.Frame()
	settle(t, c)
	ed.dock.ToggleHidden(ex)
	settle(t, c)

	ed.dock.ToggleCollapsed(ex)
	_, collapsed := c.Frame()

	t.Logf("hide repainted %d, collapse repainted %d", hidden, collapsed)
	if hidden == 0 || collapsed == 0 {
		t.Fatal("one of the two operations repainted nothing; neither count means anything")
	}
	if collapsed <= hidden {
		t.Errorf("collapsing repainted %d and hiding repainted %d: collapse reflows the "+
			"slot and hide does not, so collapse must cost more. Equal counts mean the "+
			"two have become one operation", collapsed, hidden)
	}
}

// TestDockingMovesAPaneToAnotherSlot is drag-to-position, driven from the
// model the keyboard and the mouse both call.
func TestDockingMovesAPaneToAnotherSlot(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties")
	before := props.Bounds()

	ed.dock.SetActive(props)
	ed.dock.MoveActive(dockLeft)
	settle(t, c)

	after := props.Bounds()
	if after.X >= before.X {
		t.Errorf("docking PROPERTIES to the LEFT slot left it at x=%d, having started at "+
			"x=%d; it did not move to the other side", after.X, before.X)
	}
	if dockSlot(props.slot.Get()) != dockLeft {
		t.Errorf("the model says the pane is in %s after a move to Left", slotName(dockSlot(props.slot.Get())))
	}
	// And back, because a dock you cannot undock from is a one-way door.
	ed.dock.MoveActive(dockRight)
	settle(t, c)
	if got := props.Bounds(); got.X != before.X {
		t.Errorf("moving the pane back put it at x=%d, want %d", got.X, before.X)
	}
}

// TestADockMoveSchedulesAFrame exists because every other test in this
// file could not catch the bug it is about, and a mutation run is what
// showed that.
//
// Layout is OUTSIDE the property graph: an arranged rect subscribes to
// nothing, and a slot or order change moves only layout. So the dock host
// reads dock.rev while PAINTING, and that read is the only thing that
// turns a model edit into a scheduled frame.
//
// Deleting that read breaks the running app — a pane would move and
// nothing would ask for the frame that draws it — and every bounds test
// above still passed, because they call Composer.Frame() themselves.
// The harness was performing the very thing under test.
//
// So this asserts the INVALIDATION rather than the result: OnInvalidate
// is what App.Run listens to, and it firing is the whole claim.
func TestADockMoveSchedulesAFrame(t *testing.T) {
	ed, c := dockFixture(t)

	invalidated := 0
	c.OnInvalidate(func() { invalidated++ })

	// A baseline: with nothing changed, nothing is scheduled. Without
	// this the counter below could be measuring a composition that asks
	// for a frame on every tick.
	c.Frame()
	if invalidated != 0 {
		t.Fatalf("the idle composition scheduled %d frames; this test cannot attribute "+
			"anything to the dock", invalidated)
	}

	ed.dock.SetActive(pane(t, ed, "properties"))
	ed.dock.MoveActive(dockLeft)
	if invalidated == 0 {
		t.Error("docking a pane scheduled NO frame. The model changed and the screen did " +
			"not: layout is outside the property graph, so something inside a paint node " +
			"has to read the dock's revision or a move is invisible until the next " +
			"unrelated repaint")
	}

	// A pane that CAN move down. Reorder is a no-op at the end of a slot
	// and correctly schedules nothing there, so the target has to be
	// chosen rather than inherited from the move above — which left
	// PROPERTIES last in the left slot, and made this arm assert that a
	// legitimate no-op was a bug.
	c.Frame()
	settle(t, c)
	first := ed.dock.ByID("explorer")
	ed.dock.SetActive(first)
	mates := 0
	for _, p := range ed.dock.panes {
		if p.slot.Get() == first.slot.Get() {
			mates++
		}
	}
	if mates < 2 {
		t.Fatalf("EXPLORER has %d slot-mates; there is nothing to reorder past", mates-1)
	}
	invalidated = 0
	ed.dock.Reorder(1)
	if invalidated == 0 {
		t.Error("reordering a pane scheduled no frame")
	}

	invalidated = 0
	c.Frame()
	settle(t, c)
	invalidated = 0
	ed.dock.Resize(4)
	if invalidated == 0 {
		t.Error("resizing a pane scheduled no frame")
	}
}

// TestPinDecidesWhatHideUnpinnedSpares is what makes pin a THIRD
// operation rather than a second spelling of hide. Both arms are
// asserted: without the pinned arm this passes against an implementation
// where HideUnpinned hides everything.
func TestPinDecidesWhatHideUnpinnedSpares(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties") // Pinned by default
	tools := pane(t, ed, "tools")      // Declared Pinned="false"

	if !props.pinned.Get() {
		t.Fatal("PROPERTIES is not pinned; the sparing arm of this test would be vacuous")
	}
	if tools.pinned.Get() {
		t.Fatal("TOOLS is pinned; the hiding arm of this test would be vacuous")
	}

	ed.dock.HideUnpinned()
	settle(t, c)
	if !tools.hidden.Get() {
		t.Error("HideUnpinned left the UNPINNED pane showing")
	}
	if props.hidden.Get() {
		t.Error("HideUnpinned hid the PINNED pane; pin means nothing if it does not spare " +
			"the pane from exactly this")
	}

	// Pinning the other one makes it survive the same call — the
	// discrimination that proves pin is read, not just stored.
	ed.dock.ShowAll()
	ed.dock.TogglePinned(tools)
	ed.dock.HideUnpinned()
	settle(t, c)
	if tools.hidden.Get() {
		t.Error("after pinning it, TOOLS was still hidden by HideUnpinned; the pin flag " +
			"is being written and not read")
	}
}

// TestReorderMovesAPaneWithinItsSlot.
func TestReorderMovesAPaneWithinItsSlot(t *testing.T) {
	ed, c := dockFixture(t)
	ex, tools := pane(t, ed, "explorer"), pane(t, ed, "tools")
	if ex.Bounds().Y >= tools.Bounds().Y {
		t.Fatalf("the fixture assumes EXPLORER sits above TOOLS; they are at y=%d and y=%d",
			ex.Bounds().Y, tools.Bounds().Y)
	}
	ed.dock.SetActive(ex)
	ed.dock.Reorder(1)
	settle(t, c)
	if ex.Bounds().Y <= tools.Bounds().Y {
		t.Errorf("after reordering down, EXPLORER is at y=%d and TOOLS at y=%d; they did "+
			"not swap", ex.Bounds().Y, tools.Bounds().Y)
	}
}

// TestDraggingAPaneHeaderDocksIt exercises the MOUSE path — the one a pty
// transcript can never reach, which is precisely why it needs a Go test.
// The keyboard path has both.
func TestDraggingAPaneHeaderDocksIt(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties")
	b := props.Bounds()

	// Press the header, but NOT its first cell — that cell is the
	// collapse chevron and is a different gesture.
	if !c.HandleMouse(input.MouseEvent{Kind: input.MousePress, Button: input.ButtonLeft, X: b.X + 4, Y: b.Y}) {
		t.Fatal("a press on the pane header was not consumed")
	}
	settle(t, c)
	// Release over the LEFT slot.
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, Button: input.ButtonLeft, X: 6, Y: 10})
	settle(t, c)

	if got := dockSlot(props.slot.Get()); got != dockLeft {
		t.Errorf("dragging the PROPERTIES header to the left edge docked it in %s", slotName(got))
	}
}

// TestTheChevronCellCollapses — the header's first cell is the collapse
// hit target, and it must not be the drag handle.
func TestTheChevronCellCollapses(t *testing.T) {
	ed, c := dockFixture(t)
	props := pane(t, ed, "properties")
	b := props.Bounds()
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, Button: input.ButtonLeft, X: b.X, Y: b.Y})
	settle(t, c)
	if !props.collapsed.Get() {
		t.Error("pressing the header's chevron cell did not collapse the pane")
	}
}

// TestEveryDockActionHasAKey is the pin for the rule the whole feature is
// shaped by: mouse reports cannot be injected through a recording pty, so
// a dock operation reachable only by pointer is one no test can perform
// and no transcript can show.
//
// It reads the SHIPPED page rather than a list written here, so adding a
// dock command without a binding fails this — which a hand-maintained
// list of command names could not do.
func TestEveryDockActionHasAKey(t *testing.T) {
	ed, _ := buildPage(t)
	src, err := os.ReadFile("wysiwyg.gooey")
	if err != nil {
		t.Fatal(err)
	}
	page := string(src)

	// The gestures the shipped page binds, read out of the page itself.
	bound := map[string]bool{}
	for _, m := range keyBindingRe.FindAllStringSubmatch(page, -1) {
		bound[m[1]] = true
	}
	if len(bound) == 0 {
		t.Fatal("the shipped page declares no KeyBindings at all; every assertion below " +
			"would be vacuous")
	}

	// Every command the dock and the region swap expose. The DOCK MODEL's
	// own surface, so a method that grows a command and no binding fails
	// here rather than shipping as a mouse-only gesture.
	for _, name := range []string{
		"DockLeft", "DockRight", "DockCenter", "DockBottom",
		"NextPane", "PrevPane", "PaneUp", "PaneDown", "Grow", "Shrink",
		"TogglePane", "CollapsePane", "PinPane", "HideUnpinned", "ShowAllPanes",
		"SwapRegion", "UseBuiltin", "UseEditor", "OpenFolder", "Save",
	} {
		if _, ok := ed.ctx.Values[name]; !ok {
			t.Errorf("%s is bound by the page but absent from the context", name)
			continue
		}
		if !bound[name] {
			t.Errorf("%s has no KeyBinding in the shipped page; a dock action reachable "+
				"only by mouse cannot be verified at all, because mouse reports do not "+
				"survive a recording pty", name)
		}
	}
}

// keyBindingRe pulls the bound command name out of every root
// <KeyBinding>. Matching the page text rather than the built tree is
// deliberate: what a reader has to keep true is the MARKUP, and a
// binding that resolved but was declared somewhere it never fires would
// pass a tree walk.
var keyBindingRe = regexp.MustCompile(`<KeyBinding [^>]*Command="\{\{\.([A-Za-z0-9_]+)\}\}"`)

// TestAnUnknownSlotIsALoadError — everything resolvable fails at LOAD,
// never as a surprise on the fourth gesture.
func TestAnUnknownSlotIsALoadError(t *testing.T) {
	ed, _ := buildPage(t)
	bad := `<Gooey><DockHost><DockPane Id="x" Slot="Lft"><Text>hi</Text></DockPane></DockHost></Gooey>`
	_, err := markup.Build([]byte(bad), ed.ctx)
	if err == nil {
		t.Fatal(`<DockPane Slot="Lft"> loaded; a misspelled slot must not silently mean Left`)
	}
	if !strings.Contains(err.Error(), "Lft") {
		t.Errorf("the load error does not quote the offending value: %v", err)
	}
}

// TestADockPaneNeedsAnId — an unnamed pane is one no menu item and no
// command can address.
func TestADockPaneNeedsAnId(t *testing.T) {
	ed, _ := buildPage(t)
	bad := `<Gooey><DockHost><DockPane Slot="Left"><Text>hi</Text></DockPane></DockHost></Gooey>`
	if _, err := markup.Build([]byte(bad), ed.ctx); err == nil {
		t.Fatal("<DockPane> without an Id loaded")
	}
}

// A same-slot drop takes dockModel.Move's guarded path, and that branch
// has to do two opposite things at once — which is why it gets its own
// test rather than another arm on the one above.
//
// It must NOT reorder. Releasing a drag where it started is the gesture
// a user makes to cancel one, and without the guard the reorder below it
// would find the highest order among the pane's slot-mates and put it
// after them: the pane would visibly jump to the bottom of its own slot
// for doing nothing.
//
// It must STILL schedule a frame. dockHost.Render reads dock.rev and
// paints the drag indicator from h.drag, and the release path clears
// h.drag with a plain field write — outside the property graph, so it
// schedules nothing on its own. Move's touch() is the only thing that
// asks for the frame that ERASES "move EXPLORER → left". Make this
// branch a true no-op and that text stays on screen until something
// unrelated repaints.
//
// OnInvalidate is the instrument, not a damage count: the failure being
// guarded is a MISSING SCHEDULE, and a count of repainted components
// cannot see one — it reports zero and looks exactly like a correct
// no-op. The test above says the same thing about the read in Render.
//
// EXPLORER is the subject because it is FIRST in the left slot, sharing
// it with TOOLS. A pane already last in its slot would be unmoved by the
// reorder anyway, so the no-reorder half would pass against a Move with
// the guard deleted — an unfireable assertion, which is the trap the
// reorder arm above documents.
func TestASameSlotDropDoesNotReorderButStillSchedulesAFrame(t *testing.T) {
	ed, c := dockFixture(t)

	explorer := pane(t, ed, "explorer")
	tools := pane(t, ed, "tools")
	if dockSlot(explorer.slot.Get()) != dockSlot(tools.slot.Get()) {
		t.Fatal("EXPLORER and TOOLS no longer share a slot; this test cannot tell a " +
			"guarded no-op from a reorder that had nothing to move")
	}
	if explorer.order.Get() >= tools.order.Get() {
		t.Fatalf("EXPLORER (order %d) is not ahead of TOOLS (order %d), so a missing "+
			"guard would not move it and this test would pass vacuously",
			explorer.order.Get(), tools.order.Get())
	}
	before := explorer.order.Get()

	invalidated := 0
	c.OnInvalidate(func() { invalidated++ })
	c.Frame()
	if invalidated != 0 {
		t.Fatalf("the idle composition scheduled %d frames; this test cannot attribute "+
			"anything to the drop", invalidated)
	}

	ed.dock.Move(explorer, dockSlot(explorer.slot.Get()))

	if got := explorer.order.Get(); got != before {
		t.Errorf("dropping EXPLORER into the slot it is already in moved it from order %d "+
			"to %d. Releasing a drag where it started must not reorder — that is what the "+
			"early return in dockModel.Move is for", before, got)
	}
	if invalidated == 0 {
		t.Error("a same-slot drop scheduled NO frame. dockHost.Render paints the drag " +
			"indicator from h.drag, which the release path clears with a plain field " +
			"write — outside the property graph, so it schedules nothing. Move's touch() " +
			"is the only thing that asks for the frame that erases the indicator, and " +
			"without it the drag text stays on screen after the drop")
	}
}

// TestCollapsingTheBottomStripGivesItsRowsBack is issue #431, reported
// against a running editor as "collapsing the bottom panel doesn't
// collapse everything, it just hides its contents".
//
// COLLAPSE IS A DIRECTION, and the bottom strip is the one slot where
// that direction is not the one it stacks in. Left, right and centre
// stack top-to-bottom, so shortening a pane to headerH shortens it along
// the axis it shares with its neighbours and they take the room. The
// bottom strip stacks LEFT TO RIGHT, so the same arithmetic spent
// headerH on the pane's WIDTH — one column, title gone, a bare chevron
// left — while the strip kept every row of its declared Size, because
// nothing had asked its height to change.
//
// The assertion is about GEOMETRY on both axes, and it has to be. The
// symptom the user saw is the strip's height; the tell that named the
// cause is the pane's width, and a test that checked only the height
// would pass against a fix that shrank the strip and left the pane one
// column wide.
//
// It is deliberately relative — grew BY (Size - headerH), rather than a
// row number — so it stays true when a pane above it changes size.
func TestCollapsingTheBottomStripGivesItsRowsBack(t *testing.T) {
	ed, c := dockFixture(t)
	panel := pane(t, ed, "panel")
	centre := pane(t, ed, "editor")

	was, wasCentre := panel.Bounds(), centre.Bounds()
	if was.W <= 0 || was.H <= 0 {
		t.Fatalf("the PANEL pane is %+v before anything happened", was)
	}
	f, _ := c.Frame()
	if !strings.Contains(rowText(f, was.Y, was.X, was.W), panel.Title) {
		t.Fatalf("the PANEL header does not read %q before collapsing; "+
			"this test's width assertion would mean nothing", panel.Title)
	}

	ed.dock.ToggleCollapsed(panel)
	settle(t, c)

	got, gotCentre := panel.Bounds(), centre.Bounds()

	// THE HEIGHT — the reported symptom. The strip is the pane's declared
	// Size tall and must fall to one header row.
	if got.H != headerH {
		t.Errorf("the collapsed bottom strip is %d rows tall, want %d — its rows "+
			"are still off the editor, which is the bug as reported", got.H, headerH)
	}
	// THE WIDTH — the tell, and it is the HEADER'S width rather than the
	// pane's old one.
	//
	// This asserted `got.W == was.W` until #441: a pane in a horizontal
	// strip collapsed along the other axis only, and kept every column it
	// had. That was a PROXY for the property it names in its own message
	// — "the header has no room left for its title" — and the proxy is
	// what forbade the reclamation the doctrine promises: with a second
	// pane beside it, the collapsed one sat at a full even share with a
	// blank body and the neighbour got nothing.
	//
	// The property itself is asserted directly by
	// TestACollapsedHeaderStillReadsItsTitle, which reads the row back
	// and finds the chevron and the title in it. So this one can say the
	// narrower, truer thing: the pane gives back everything it cannot
	// use, and keeps exactly the columns its header draws in.
	if want := panel.headerCols(); got.W != want {
		t.Errorf("the collapsed pane is %d columns wide, want %d — the width of the "+
			"header it still draws. It was %d before, so headerH (a ROW count) is "+
			"being spent on the width if this reads 1, and nothing was reclaimed "+
			"if it reads %d", got.W, want, was.W, was.W)
	}
	// AND SOMEBODY GOT THE ROOM. Reclaiming space is the whole purpose of
	// collapse; a strip that shrank while the centre stayed put would
	// have moved the rows nowhere.
	if grew := gotCentre.H - wasCentre.H; grew != was.H-headerH {
		t.Errorf("the centre pane grew by %d rows and the strip gave up %d; the "+
			"space a collapse reclaims has to go to the neighbours",
			grew, was.H-headerH)
	}

	// AND THE DROP GEOMETRY AGREES. slotAt resolves a drag's destination
	// from the same extents layout used, and its own comment says so —
	// "the answer comes from the host's bounds and the resolved extents".
	// Reading the DECLARED size there instead would leave a band nine
	// rows deep that looks like the centre pane and answers "bottom", so
	// a pane dropped in the editor area docks to a strip that is not
	// under the pointer. One row above the collapsed strip is the
	// discriminating point: it is inside the old band and outside the
	// real one.
	host := panel.host
	hb := host.Bounds()
	if got := host.slotAt(hb.X+hb.W/2, hb.Y+hb.H-headerH-1); got != dockCenter {
		t.Errorf("the row just above the collapsed strip resolves to the %s slot, "+
			"want %s; the drop geometry is still reading the strip's declared "+
			"size rather than the height it was laid out at",
			slotName(got), slotName(dockCenter))
	}
}

// TestOneCollapsedPaneDoesNotShortenAStripThatStillHasAnOpenOne pins the
// "ALL, not any" rule, which is the longest paragraph in laidOutExtent
// and which nothing could previously fail against.
//
// The shipped page docks exactly ONE pane in Bottom, so "all collapsed"
// and "any collapsed" are the same predicate everywhere the suite looks:
// rewriting the loop to `if p.collapsedNow() { return headerH }` left the
// whole suite green. The rule only has content when the strip holds two.
//
// It matters because a horizontal strip cannot be partly short. Shrinking
// on ANY collapse would cut the strip to one row while a pane beside it
// is still open, clipping everything that pane draws. Found in review of
// #436.
func TestOneCollapsedPaneDoesNotShortenAStripThatStillHasAnOpenOne(t *testing.T) {
	ed, c := dockFixture(t)
	panel := pane(t, ed, "panel")
	second := pane(t, ed, "explorer")

	// Two panes in Bottom, through the same path a drag-drop uses.
	ed.dock.Move(second, dockBottom)
	settle(t, c)

	open := second.Bounds()
	if open.H <= headerH {
		t.Fatalf("the second bottom pane is %d rows tall before anything "+
			"collapsed; this test cannot see a clip", open.H)
	}

	ed.dock.ToggleCollapsed(panel)
	settle(t, c)

	// THE RULE. One of the two is collapsed, so the strip stays as tall
	// as the open one needs.
	if got := second.Bounds().H; got != open.H {
		t.Errorf("the still-open pane went from %d rows to %d when its "+
			"NEIGHBOUR collapsed. laidOutExtent shortened the strip on "+
			"`any collapsed` rather than `all`, and a horizontal strip "+
			"cannot be partly short — whatever this pane draws below row "+
			"%d is clipped", open.H, got, headerH)
	}
	// THE EXTENT IS WHAT THE OPEN PANE ASKS FOR, and this used to compare
	// against slotExtent — the slot's max over EVERY pane, collapsed ones
	// included. On this fixture the two agree, because the pane collapsed
	// here is the shorter one, so the assertion held while the rule it
	// spelled was wrong. Collapsing the TALLER pane is the discriminating
	// direction and it belongs to TestTheStripFallsToWhatIsStillOpen in
	// dockcollapse_test.go; this one asserts the rule it is really about,
	// so the coincidence cannot stand in for it. Raised in review of #480.
	//
	// AND THIS EDIT IS NOT A STRENGTHENING — measured. Putting slotExtent
	// back is a SILENT mutation: the two expressions are equal in this
	// configuration, which is the whole reason the wrong one survived. It
	// buys a claim that is true rather than a test that catches more, and
	// saying otherwise would be crediting a guard that does not fire.
	if got, want := ed.dock.laidOutExtent(dockBottom), second.size.Get(); got != want {
		t.Errorf("laidOutExtent(bottom) = %d with one pane still open, want %d — "+
			"what that pane asks for. (slotExtent says %d, which is the same "+
			"number here only because the collapsed pane is the shorter one.)",
			got, want, ed.dock.slotExtent(dockBottom))
	}

	// AND THE OTHER SIDE OF THE RULE: collapse the second one too, and
	// now the strip really is one header row. Without this the test above
	// passes against a laidOutExtent that never shortens at all.
	ed.dock.ToggleCollapsed(second)
	settle(t, c)

	if got := ed.dock.laidOutExtent(dockBottom); got != headerH {
		t.Errorf("laidOutExtent(bottom) = %d with EVERY pane collapsed, want "+
			"%d — the strip should now be a row of headers", got, headerH)
	}
}

// TestLaidOutExtentAnswersInTheSlotsOwnUnits is the unit guard.
//
// laidOutExtent takes a general dockSlot and is exposed on both dockModel
// and dockHost, but headerH is a ROW count and only dockBottom measures
// rows. Before the review of #436 it answered 1 for a fully-collapsed
// LEFT slot — a one-column rail, which is the very unit confusion the
// function exists to remove, reintroduced inside the fix.
func TestLaidOutExtentAnswersInTheSlotsOwnUnits(t *testing.T) {
	ed, c := dockFixture(t)
	side := pane(t, ed, "explorer")

	ed.dock.Move(side, dockLeft)
	settle(t, c)
	ed.dock.ToggleCollapsed(side)
	settle(t, c)

	// Every pane in Left is collapsed. Collapse there is on the STACKING
	// axis, which place owns — the slot's WIDTH is untouched.
	if got, want := ed.dock.laidOutExtent(dockLeft), ed.dock.slotExtent(dockLeft); got != want {
		t.Errorf("laidOutExtent(left) = %d with every left pane collapsed, want "+
			"%d. The left slot measures COLUMNS and headerH is a row count, so "+
			"this is a %d-column rail — the unit confusion the function was "+
			"written to remove", got, want, got)
	}
}
