package gooey

import (
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// Hit-testing asks the SAME question paint does (#465).
//
// overlayrank_test.go's TestARankOrdersHitTestingAsWellAsPaint is the
// headline — two overlays differing only in rank, one answer. These are
// the rest of the surface, and each is a way the walk could agree there
// and be wrong everywhere else: the plain lift without a rank, the
// ordinary layer where position still decides, depth, transparency, and
// the cost the whole design was constrained by.
//
// EVERY COMPOSER HERE IS CLOSED, and it was not a lifetime argument
// that made three of them so — it was that those three needed the Frame
// and therefore kept a handle. Two shapes side by side in one file is a
// reader's problem whichever is right: the next person has to work out
// whether the bare NewComposer(...).Frame() calls were a considered
// exception or an oversight. They were an oversight. Raised in review
// of #478.
//
// A NOTE ON THE FIXTURE. twoKids arranges every child to the SAME rect,
// so all of them contain (0,0) and the answer is decided entirely by the
// ordering rule rather than by geometry. That is deliberate: a fixture
// where the winner is the only component under the pointer passes for a
// walk with no ordering at all.

// TestAnOverlayTakesThePressFromALaterOrdinarySibling is the reported
// shape of #465 with no rank in it.
//
// The rank test is the harder case and this is the commoner one: an
// overlay host declared early, an ordinary component declared after it.
// Paint lifts the overlay above the whole page; the walk used to return
// the later sibling, because a later sibling was the whole rule.
//
// Both arms matter. Without the second, a walk that simply preferred the
// FIRST child would pass this and be wrong about everything else.
func TestAnOverlayTakesThePressFromALaterOrdinarySibling(t *testing.T) {
	over := &overlayStripe{stripe{ch: 'O'}}
	page := &stripe{ch: 'P'}

	t.Run("overlay declared first", func(t *testing.T) {
		root := &twoKids{kids: []Component{over, page}}
		c := NewComposer(root, 12, 3)
		t.Cleanup(c.Close)
		c.Frame()
		if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(over) {
			t.Errorf("HitTest returned %T, want the overlay: it paints above the page "+
				"from anywhere, so it takes the press from anywhere. A later ordinary "+
				"sibling winning is #465.", hit)
		}
	})

	t.Run("overlay declared after the page", func(t *testing.T) {
		root := &twoKids{kids: []Component{page, over}}
		c := NewComposer(root, 12, 3)
		t.Cleanup(c.Close)
		c.Frame()
		if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(over) {
			t.Errorf("HitTest returned %T, want the overlay — the answer must not depend "+
				"on where the host is declared, in EITHER direction", hit)
		}
	})
}

// TestAHiddenComponentRendersNoContentAndIsNotHit is the RENDERS half
// of the contract, and it was the half nothing checked.
//
// "RENDERS NO CONTENT", not "paints nothing" — the distinction mouse.go
// argues for at length, and this test carried the retired wording in
// its own NAME until #458's review. A hidden leaf still pre-clears its
// own bounds, so "paints nothing" is measurably false of it and
// TestAHiddenLeafStillWritesItsOwnCells is the measurement. The spec's
// claims table stated the retired form three rows above its own
// refutation. Renaming fixes the name, this doc and the table together,
// which is what made the name the place to fix it.
//
// Measured before the fix, with a Hidden component declared after a
// visible sibling at the same rect:
//
//	later sibling Visible   → hit = the later one
//	later sibling Hidden    → hit = the later one   ← renders nothing
//	later sibling Collapsed → hit = the earlier, visible one
//
// So a component that rendered no content beat one that did, which is
// the one thing the contract sentence promises cannot happen. A Hidden
// button silently eating the presses on what is behind it is the shape
// that costs. Raised in review of #478.
//
// THREE ARMS, because any two of them pass against a wrong walk. Without
// the Visible arm a walk that never returned the later sibling would
// pass; without Collapsed the two visibilities are not distinguished
// from each other; and Hidden alone says nothing about whether the
// fixture can produce a later-sibling win at all.
func TestAHiddenComponentRendersNoContentAndIsNotHit(t *testing.T) {
	for _, tc := range []struct {
		vis  Visibility
		want string // "later" or "earlier"
	}{
		{Visible, "later"},
		{Hidden, "earlier"},
		{Collapsed, "earlier"},
	} {
		under := &stripe{ch: 'U'}
		over := &stripe{ch: 'O'}
		over.LayoutProps().Visibility = tc.vis
		root := &twoKids{kids: []Component{under, over}}

		c := NewComposer(root, 12, 3)
		c.Frame()
		hit := NewFocusManager(root).HitTest(0, 0)
		c.Close()

		got := "neither"
		switch hit {
		case Component(over):
			got = "later"
		case Component(under):
			got = "earlier"
		}
		if got != tc.want {
			t.Errorf("a %v component declared after a visible one: HitTest "+
				"returned the %s one, want the %s. HitTest answers with what "+
				"RENDERS last, and a Hidden component renders no content",
				tc.vis, got, tc.want)
		}
	}
}

// TestAHiddenLeafLeavesTheSiblingBeneathItOnScreen is the arm the test
// above could not be: it reads the CELLS, on both paint paths.
//
// Hidden renders no content, and since #508 a hidden LEAF also writes no
// cells: it does not pre-clear its bounds. Before the fix, Composer.build
// and paintOne both filled every leaf's rect before any paintable test,
// so a hidden leaf wrote its rect LAST and erased a visible sibling
// beneath it. Measured on the unfixed tree, same fixture:
//
//	later sibling Visible   → row0 "OOOOOOOOOOOO"
//	later sibling Hidden    → row0 "            "   ← the defect
//	later sibling Collapsed → row0 "UUUUUUUUUUUU"
//
// THREE ARMS, for the reason the hit test above gives. Visible proves the
// fixture can produce a later-sibling win at all; Collapsed is the answer
// Hidden must match, because neither has content on screen and the only
// difference between them is layout space.
func TestAHiddenLeafLeavesTheSiblingBeneathItOnScreen(t *testing.T) {
	build := func(vis Visibility) Component {
		under := &stripe{ch: 'U'}
		over := &stripe{ch: 'O'}
		over.LayoutProps().Visibility = vis
		return &twoKids{kids: []Component{under, over}}
	}
	for _, tc := range []struct {
		name string
		vis  Visibility
		want string
	}{
		{"Visible", Visible, strings.Repeat("O", 12)},
		{"Hidden", Hidden, strings.Repeat("U", 12)},
		{"Collapsed", Collapsed, strings.Repeat("U", 12)},
	} {
		c := NewComposer(build(tc.vis), 12, 3)
		f, _ := c.Frame()
		retained := render.RowText(f.Cells, 0)
		c.Close()
		one := render.RowText(Compose(build(tc.vis), term.Caps{Cols: 12, Rows: 3}, nil).Cells, 0)

		if retained != tc.want {
			t.Errorf("Composer.Frame, %s later sibling: row 0 is %q, want %q. "+
				"A hidden leaf must not pre-clear its bounds over the visible "+
				"sibling beneath it (#508)", tc.name, retained, tc.want)
		}
		if one != tc.want {
			t.Errorf("gooey.Compose, %s later sibling: row 0 is %q, want %q. "+
				"paintOne must skip a hidden leaf's pre-clear the way "+
				"Composer.build does, or the two paint paths disagree", tc.name, one, tc.want)
		}
	}
}

// tickStripe is a stripe whose Render reads a property, so its paint node
// keeps a dependency after the leaf goes Hidden: the dependency set is
// the one its last Render recorded. A Set on tick then re-evaluates the
// hidden node, which is the steady-state path where #508's pre-clear ran
// with no visibility change in the same frame.
type tickStripe struct {
	stripe
	tick *prop.Property[int]
}

func (s *tickStripe) Render(f *Frame) {
	s.tick.Get()
	s.stripe.Render(f)
}

// TestAHiddenLeafDamage pins the damage counts around a hidden leaf, and
// the cells each frame leaves on screen. The counts are the contract: a
// cell assertion alone passes just as well when the whole tree repaints.
//
// The fixture is three leaves at one rect — under, the leaf that hides,
// and a visible top — under a chrome-only root. top is what makes the
// forcing visible: a hidden leaf wrote no cells, so it must not force
// the nodes above it to repaint.
func TestAHiddenLeafDamage(t *testing.T) {
	tick := prop.NewSource(0)
	under := &stripe{ch: 'U'}
	mid := &tickStripe{stripe{ch: 'M'}, tick}
	top := &stripe{ch: 'T'}
	top.LayoutProps().Margin = Thickness{R: 8} // columns 0-3 only
	root := &twoKids{kids: []Component{under, mid, top}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)

	step := func(name, wantRow string, wantPainted int) {
		t.Helper()
		f, painted := c.Frame()
		if got := render.RowText(f.Cells, 0); got != wantRow {
			t.Errorf("%s: row 0 is %q, want %q", name, got, wantRow)
		}
		if painted != wantPainted {
			t.Errorf("%s: %d components repainted, want %d", name, painted, wantPainted)
		}
	}

	step("first frame", "TTTTMMMMMMMM", 4)
	step("no change", "TTTTMMMMMMMM", 0)

	// Visible → Hidden. The sweep erases mid's old rect and restoreUnder
	// force-dirties what intersects it: root (chrome-only, writes no
	// cells here), under and top. mid itself does not evaluate — erasure
	// is a sweep, not a paint.
	mid.LayoutProps().Visibility = Hidden
	step("Visible → Hidden", "TTTTUUUUUUUU", 3)
	step("no change while hidden", "TTTTUUUUUUUU", 0)

	// The steady-state defect: mid's paint node still depends on tick, so
	// this Set re-evaluates it while it is hidden. It must write nothing,
	// so under stays on screen, and it must force nothing, so top does not
	// repaint either. Before the fix this frame blanked columns 4-11 and
	// repainted top as well.
	tick.Set(1)
	step("hidden leaf re-evaluates", "TTTTUUUUUUUU", 1)

	// Hidden → Visible. mid repaints and forces top, which sits above it.
	mid.LayoutProps().Visibility = Visible
	step("Hidden → Visible", "TTTTMMMMMMMM", 2)
}

// chromeBox is a container that paints chrome: 'C' in every column of
// its rect except the first four, which its child owns. It keeps the
// contract a container states — it paints only its own chrome — so a
// repaint of the box never needs to force the child. When tick is set,
// Render reads it, so the box keeps that dependency after it goes
// Hidden.
type chromeBox struct {
	twoKids
	tick *prop.Property[int]
}

func (b *chromeBox) Render(f *Frame) {
	if b.tick != nil {
		b.tick.Get()
	}
	r := b.Bounds()
	if r.W <= 4 {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		f.Cells.SetString(r.X+4, y, strings.Repeat("C", r.W-4), render.Style{})
	}
}

// boxKid is chromeBox's child: a 'K' stripe in columns 0-3.
func boxKid() *stripe {
	k := &stripe{ch: 'K'}
	k.LayoutProps().Margin = Thickness{R: 8}
	return k
}

// bgBox is chromeBox with a declared background, so it takes
// Composer.build's HasBackground arm: when Visible, it fills its whole
// rect before its chrome and its child paint.
type bgBox struct {
	chromeBox
	bg *prop.Property[render.Color]
}

func (b *bgBox) BackgroundProperty() *prop.Property[render.Color] { return b.bg }

// TestAHiddenContainerLeavesTheSiblingBeneathItOnScreen is #591: the
// three-visibility fixture of the hidden-leaf test above, with the later
// sibling a CONTAINER that has a visible child. It reads the cells on
// both paint paths, for both container arms of the pre-clear: a
// chrome-only container and one that declares a background.
//
// A hidden container renders no chrome and writes no cells of its own.
// Its visible child still paints. Before the fix, both paths filled the
// container's rect and so erased the earlier sibling beneath it:
//
//	later sibling Visible   → row0 "KKKKCCCCCCCC"
//	later sibling Hidden    → row0 "KKKK        "   ← the defect
//	later sibling Collapsed → row0 "UUUUUUUUUUUU"
func TestAHiddenContainerLeavesTheSiblingBeneathItOnScreen(t *testing.T) {
	type layoutComponent interface {
		Component
		HasLayout
	}
	for _, kind := range []struct {
		name string
		box  func() layoutComponent
	}{
		{"chrome-only", func() layoutComponent {
			return &chromeBox{twoKids: twoKids{kids: []Component{boxKid()}}}
		}},
		{"with a background", func() layoutComponent {
			return &bgBox{
				chromeBox: chromeBox{twoKids: twoKids{kids: []Component{boxKid()}}},
				bg:        prop.NewSource(render.RGB(1, 2, 3)),
			}
		}},
	} {
		build := func(vis Visibility) Component {
			under := &stripe{ch: 'U'}
			box := kind.box()
			box.LayoutProps().Visibility = vis
			return &twoKids{kids: []Component{under, box}}
		}
		for _, tc := range []struct {
			name string
			vis  Visibility
			want string
		}{
			{"Visible", Visible, "KKKKCCCCCCCC"},
			{"Hidden", Hidden, "KKKKUUUUUUUU"},
			{"Collapsed", Collapsed, "UUUUUUUUUUUU"},
		} {
			c := NewComposer(build(tc.vis), 12, 3)
			f, _ := c.Frame()
			retained := render.RowText(f.Cells, 0)
			c.Close()
			one := render.RowText(Compose(build(tc.vis), term.Caps{Cols: 12, Rows: 3}, nil).Cells, 0)

			if retained != tc.want {
				t.Errorf("Composer.Frame, %s later container %s: row 0 is %q, want %q. "+
					"A hidden container must not fill its bounds over the visible "+
					"sibling beneath it (#591)", tc.name, kind.name, retained, tc.want)
			}
			if one != tc.want {
				t.Errorf("gooey.Compose, %s later container %s: row 0 is %q, want %q. "+
					"paintOne must skip a hidden container's fill the way "+
					"Composer.build does, or the two paint paths disagree",
					tc.name, kind.name, one, tc.want)
			}
		}
	}
}

// TestAHiddenContainerDamage pins the damage counts around a hidden
// container, and the cells each frame leaves on screen.
//
// The fixture is under (all twelve columns), box (chrome in columns
// 4-11, its child in 0-3), and a visible top in columns 10-11 that sits
// above the box's chrome. top shows the forcing: a hidden container
// writes no cells, so it must not force the nodes above it to repaint.
func TestAHiddenContainerDamage(t *testing.T) {
	tick := prop.NewSource(0)
	under := &stripe{ch: 'U'}
	kid := boxKid()
	box := &chromeBox{twoKids: twoKids{kids: []Component{kid}}, tick: tick}
	top := &stripe{ch: 'T'}
	top.LayoutProps().Margin = Thickness{L: 10} // columns 10-11 only
	root := &twoKids{kids: []Component{under, box, top}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)

	step := func(name, wantRow string, wantPainted int) {
		t.Helper()
		f, painted := c.Frame()
		if got := render.RowText(f.Cells, 0); got != wantRow {
			t.Errorf("%s: row 0 is %q, want %q", name, got, wantRow)
		}
		if painted != wantPainted {
			t.Errorf("%s: %d components repainted, want %d", name, painted, wantPainted)
		}
	}

	step("first frame", "KKKKCCCCCCTT", 5)
	step("no change", "KKKKCCCCCCTT", 0)

	// Visible → Hidden. The sweep erases the box's old rect, and
	// restoreUnder force-dirties every paintable node that intersects
	// it: root (chrome-only, writes nothing here), under, kid and top.
	// The box itself does not evaluate: erasure is a sweep.
	box.LayoutProps().Visibility = Hidden
	step("Visible → Hidden", "KKKKUUUUUUTT", 4)
	step("no change while hidden", "KKKKUUUUUUTT", 0)

	// The steady-state defect: the box's paint node still depends on
	// tick, so this Set re-evaluates it while it is hidden. It must write
	// nothing, so under stays on screen, and it must force nothing, so
	// kid and top do not repaint. Before the fix this frame blanked
	// columns 4-9 and repainted kid and top as well.
	tick.Set(1)
	step("hidden container re-evaluates", "KKKKUUUUUUTT", 1)

	// Hidden → Visible. The box repaints its chrome and forces top, which
	// sits above it. It does not force kid: a chrome-only container does
	// not touch its children's cells.
	box.LayoutProps().Visibility = Visible
	step("Hidden → Visible", "KKKKCCCCCCTT", 2)
}

// TestAVisibleChildOfAHiddenParentIsStillHit is the bound on the fix
// above, and it is the arm that keeps it from being the Collapsed check
// written twice.
//
// Hidden is ONE NODE'S property. A hidden container's visible children
// still paint where its chrome used to be — apps/wysiwyg/dock.go's "one
// sharp edge" paragraph is about exactly that, and it is why hiding a
// pane there is two facts rather than one. So skipping the SUBTREE would
// take a child that is on screen out of input, which is the same defect
// in the other direction.
func TestAVisibleChildOfAHiddenParentIsStillHit(t *testing.T) {
	kid := &stripe{ch: 'K'}
	parent := &twoKids{kids: []Component{kid}}
	parent.LayoutProps().Visibility = Hidden
	root := &twoKids{kids: []Component{parent}}

	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()

	if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(kid) {
		t.Errorf("HitTest returned %T, want the visible CHILD of the hidden "+
			"container. Hidden hides one node, not a subtree: the child is "+
			"painted over its parent's erasure and is on screen", hit)
	}
}

// TestPositionStillDecidesInsideTheOrdinaryLayer is the half #465 must
// not have broken.
//
// Document order is still the whole rule for everything that is not
// lifted, and it is still the tiebreak inside the lifted layer. A walk
// that started answering by rank alone would return either component
// here — both have rank 0 — so this is what says the comparison falls
// through to position rather than to whichever it met first.
func TestPositionStillDecidesInsideTheOrdinaryLayer(t *testing.T) {
	first := &stripe{ch: 'A'}
	last := &stripe{ch: 'B'}
	root := &twoKids{kids: []Component{first, last}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()

	if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(last) {
		t.Errorf("HitTest returned %T, want the LATER sibling: neither component is "+
			"lifted, so document order is still the entire answer and the later one "+
			"paints on top", hit)
	}
}

// TestEqualRanksFallBackToPosition is the tiebreak, and it is the arm
// that separates "compare on rank" from "compare on rank, then
// position".
//
// Two overlays at the SAME rank. appendByRank keeps equal ranks in
// encounter order — the property it is a bucket pass rather than a sort
// to make structural — so the later one paints last and must take the
// press.
func TestEqualRanksFallBackToPosition(t *testing.T) {
	first := &rankedStripe{stripe{ch: 'A', rank: OverlayRankToast}}
	last := &rankedStripe{stripe{ch: 'B', rank: OverlayRankToast}}
	root := &twoKids{kids: []Component{first, last}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()

	if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(last) {
		t.Errorf("HitTest returned %T, want the later of two EQUAL ranks. Rank is not "+
			"the whole comparison — equal ranks keep document order, which is what "+
			"appendByRank guarantees for paint and what this walk has to match", hit)
	}
}

// TestTheDeepestComponentStillWins pins the guarantee a design surface
// depends on, and it is the one most at risk from the rewrite: the walk
// stopped returning from the middle of the recursion, so "deepest" is
// now a consequence of pre-order numbering rather than of the traversal.
//
// A child's index is larger than its parent's, so it wins on position.
// (Which side of the bounds test the numbering sits on is NOT what makes
// that true — that was measured and is an equivalent change; see the
// comment in hitTest. What makes it true is that nodes are numbered in
// visit order and visit order is pre-order.)
func TestTheDeepestComponentStillWins(t *testing.T) {
	leaf := &stripe{ch: 'L'}
	inner := &twoKids{kids: []Component{leaf}}
	root := &twoKids{kids: []Component{inner}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()

	if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(leaf) {
		t.Errorf("HitTest returned %T, want the leaf. Children paint over their "+
			"ancestors, so the deepest component containing the cell is the hit — "+
			"click-to-select in the wysiwyg designer is built on exactly this", hit)
	}
}

// clearStripe is a page-spanning host that wants no press of its own,
// which is what ToastHost and AdornmentLayer are.
type clearStripe struct {
	overlayStripe
	kids []Component
}

func (c *clearStripe) ChildComponents() []Component { return c.kids }
func (c *clearStripe) HitTestTransparent() bool     { return true }
func (c *clearStripe) Arrange(b Rect) {
	c.Base.Arrange(b)
	for _, k := range c.kids {
		ArrangeChild(k, b)
	}
}

// TestATransparentOverlayHostPassesThePressToItsOwnChild is the case the
// framework's own overlays are, and the one the architecture doc now
// promises for an interactive adorner.
//
// The host is lifted and transparent; the child inside it is lifted (by
// inheritance) and not transparent. So the press must reach the CHILD,
// not the host and not the page underneath — which is three different
// wrong answers, one for each thing the walk could get wrong about
// transparency.
func TestATransparentOverlayHostPassesThePressToItsOwnChild(t *testing.T) {
	inside := &stripe{ch: 'T'}
	host := &clearStripe{kids: []Component{inside}}
	page := &stripe{ch: 'P'}
	root := &twoKids{kids: []Component{host, page}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()

	switch hit := NewFocusManager(root).HitTest(0, 0); hit {
	case Component(inside):
	case Component(host):
		t.Error("HitTest returned the transparent HOST. A page-spanning host that " +
			"answers HitTestTransparent must never be the hit — it would eat every " +
			"click on the page")
	case Component(page):
		t.Error("HitTest returned the page beneath. Transparency is about the host's " +
			"own surface and not its subtree: what is INSIDE a lifted host is still " +
			"lifted, so a toast or an interactive adorner takes the press it paints over")
	default:
		t.Errorf("HitTest returned %T, want the child inside the transparent host", hit)
	}

	// AND AN EMPTY TRANSPARENT HOST MUST LOSE TO THE PAGE. The arm above
	// cannot see transparency break on its own: the child is deeper, so
	// it out-positions the host whether or not the host is skipped, and
	// disabling the check entirely leaves that assertion green. Measured
	// — it was silent. A transparent overlay with NOTHING under the
	// pointer inside it is the discriminating shape, because it is the
	// one where honouring the flag is the only reason the press goes
	// anywhere else.
	empty := &clearStripe{}
	root = &twoKids{kids: []Component{empty, page}}
	c2 := NewComposer(root, 12, 3)
	t.Cleanup(c2.Close)
	c2.Frame()
	if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(page) {
		t.Errorf("HitTest returned %T, want the page. An empty HitTestTransparent "+
			"overlay spanning the screen must not take the press — it is lifted, so "+
			"it beats the page on every other axis and the flag is the only thing "+
			"stopping it eating every click", hit)
	}
}

// TestTheHitWalkInheritsTheRankNotJustTheMembership is the mutation the
// PR's own matrix scored membership for and rank not at all.
//
// W1 (ask membership per node instead of inheriting it) was caught. The
// SEPARATE mutation
//
//	hitTest(kid, x, y, depth+1, overlay, 0, order, best, aborted)
//
// — inherit membership, drop the rank — was SILENT across the whole root
// module. Every other fixture either has one rank in it or puts the
// deciding component at the lifting root itself, so nothing saw a
// rank-20 host's CHILD fall to rank 0.
//
// (The recipe above read EIGHT arguments until review of #458. `aborted`
// was added by the branching-cycle fix in this same PR, so the line
// stopped compiling in the commit that introduced it, and the next person
// told to reproduce the mutation would have had to reconstruct the
// intent. A mutation recipe is a description, and this change's thesis is
// that a description outlives its subject.)
//
// The discriminating shape is the one TestALiftedSubtreeIsNotSplitBy-
// ItsChildsRank uses for paint, asked of the click: a host at
// OverlayRankAdornment declared FIRST with an ordinary child inside,
// against a host at OverlayRankToast declared second. Paint puts the
// child last, because a lifted subtree is contiguous and carries its
// root's rank; the walk must agree, or the click goes to the toast while
// the adornment is what the user can see.
//
// The child is an ORDINARY stripe on purpose — not an Overlay. Its whole
// claim to rank 20 is inheritance, so a walk that asks each node for
// itself gives it rank 0 and the plain layer, and the fixture reports the
// difference rather than a coincidence. Raised in review of #478.
func TestTheHitWalkInheritsTheRankNotJustTheMembership(t *testing.T) {
	inside := &stripe{ch: 'A'}
	adorn := &rankedBox{
		stripe: stripe{ch: 'B', rank: OverlayRankAdornment},
		kids:   []Component{inside},
	}
	toast := &rankedStripe{stripe{ch: 'T', rank: OverlayRankToast}}

	root := &twoKids{kids: []Component{adorn, toast}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	f, _ := c.Frame()

	// PAINT SAYS THE CHILD, and reading it back is what keeps this test
	// from asserting the walk agrees with itself.
	if got := render.RowText(f.Cells, 0); !strings.HasPrefix(got, "A") {
		t.Fatalf("row 0 = %q, want the adornment's child on top — if paint does not "+
			"put it there, the claim this test makes about input is not the claim "+
			"about agreement", got)
	}

	if hit := NewFocusManager(root).HitTest(0, 0); hit != Component(inside) {
		t.Errorf("HitTest returned %T, want the ordinary child inside the "+
			"rank-%d host. It is an overlay only by INHERITANCE and ranked only "+
			"by inheritance; a walk that carries membership down and leaves the "+
			"rank behind gives it rank %d, loses to the rank-%d toast declared "+
			"after it, and hands the press to a component painting underneath.",
			hit, OverlayRankAdornment, OverlayRankPopup, OverlayRankToast)
	}
}

// escapeBox is an overlay container that arranges its child OUTSIDE its
// own rect — the shape Popup.ArrangeSurface produces, where the owner
// picks a rectangle for the surface with no regard for its own.
type escapeBox struct {
	stripe
	kid Component
	at  Rect
}

func (e *escapeBox) OverlaysPage()                {}
func (e *escapeBox) ChildComponents() []Component { return []Component{e.kid} }
func (e *escapeBox) Arrange(r Rect) {
	// ITS OWN BOUNDS ARE ONE ROW. twoKids hands every child the whole
	// rect, so without this the owner contains the child after all and
	// the fixture cannot express "outside its parent".
	e.Base.Arrange(Rect{X: r.X, Y: r.Y, W: r.W, H: 1})
	ArrangeChild(e.kid, e.at)
}

// TestAnOverlayOutsideItsParentPaintsAndIsNotHit pins the one place the
// two planes still disagree, so it cannot quietly become something else.
//
// This is a divergence, not a bug, and the distinction is the reason it
// is pinned rather than fixed here. Paint walks c.paint flat and clips
// each node to ITS OWN bounds; the hit walk prunes on bounds at EVERY
// node, so a subtree whose parent does not contain the point is never
// entered. A surface placed outside its owner's rect — which is exactly
// what ArrangeSurface exists to do — therefore paints and cannot be hit.
//
// Nothing shipped is in that position without also holding capture:
// popupSurface is the only non-transparent Overlay in the tree whose
// bounds can escape its parent, and Popup.Open takes the pointer. So the
// resolution taken in #478 was to say what the walk does, at
// FocusManager.HitTest and the three other files that were claiming more
// than it does. Descending into a lifted subtree regardless of the
// ancestor prune is the other resolution and is a behaviour change.
//
// The test asserts BOTH halves. Without the paint arm it would pass
// against a walk that had stopped painting the escaped child too, which
// is agreement of the useless kind. Raised in review of #478.
func TestAnOverlayOutsideItsParentPaintsAndIsNotHit(t *testing.T) {
	inside := &stripe{ch: 'S'}
	// The owner occupies row 0; its child is placed on row 1, which the
	// owner's own bounds do not contain.
	owner := &escapeBox{
		stripe: stripe{ch: ' '},
		kid:    inside,
		at:     Rect{X: 0, Y: 1, W: 6, H: 1},
	}
	page := &stripe{ch: 'P'}

	root := &twoKids{kids: []Component{owner, page}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	f, _ := c.Frame()

	// PAINT: the escaped child owns its cells, because paint clips it to
	// its own rect and asks nothing about its parent's.
	if got := render.RowText(f.Cells, 1); !strings.HasPrefix(got, "SSSSSS") {
		t.Fatalf("row 1 = %q — the escaped child did not paint, so the divergence "+
			"this test is about is not the one on screen", got)
	}

	// INPUT: it is not hit, because the walk pruned at the owner.
	if hit := NewFocusManager(root).HitTest(0, 1); hit == Component(inside) {
		t.Error("HitTest reached a child arranged outside its parent's bounds. That " +
			"is a BEHAVIOUR CHANGE and a good one, but it is not what mouse.go, " +
			"docs/architecture.md, components/popup.go and components/menu.go now " +
			"say — update the contract sentence in all four, and say why the " +
			"ancestor prune was dropped.")
	}
	if hit := NewFocusManager(root).HitTest(0, 1); hit != Component(page) {
		t.Errorf("HitTest returned %T for a cell the escaped child paints and the "+
			"page also covers; want the page, which is what the ancestor prune "+
			"leaves as the answer", hit)
	}
}

// TestTheHitWalkAllocatesNothing pins the cost the design was
// constrained by, because it is the reason #465 could not simply ask the
// Composer for c.paint and index it.
//
// HitTest runs on every UNCAPTURED motion report, and ?1003h sends one
// per cell crossed; a captured move reads it on none, and the unheld
// press and the release that do read it are not motion events. The
// rewrite threads its running best through a pointer and
// numbers nodes with an int rather than collecting candidates, and none
// of that is visible in any behavioural assertion — a version that built
// a slice per event would pass every other test in this file.
//
// AllocsPerRun and not a benchmark: a benchmark reports a number nobody
// reads, and the claim here is a zero, which is a test.
//
// THIS COMMENT WAS SITTING ABOVE A DIFFERENT FUNCTION until review of
// #478 — TestTheHitWalkInheritsTheRankNotJustTheMembership, inserted
// between it and the function it names, which left that test with two
// stacked doc blocks and this one with none. gofmt and vet are both
// blind to it. Third occurrence in this story (the rebase note in
// TestTheHitTestExemptionIsLineScoped and qualifierRes's header were the
// first two), so it is filed rather than only fixed:
// https://github.com/WonderForgeLabs/gooey/issues/483.
func TestTheHitWalkAllocatesNothing(t *testing.T) {
	over := &rankedStripe{stripe{ch: 'O', rank: OverlayRankToast}}
	inner := &twoKids{kids: []Component{&stripe{ch: 'A'}, &stripe{ch: 'B'}}}
	root := &twoKids{kids: []Component{over, inner, &stripe{ch: 'P'}}}
	c := NewComposer(root, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()
	m := NewFocusManager(root)

	// NON-VACUITY: a walk that returned nil immediately would also
	// allocate nothing.
	if hit := m.HitTest(0, 0); hit != Component(over) {
		t.Fatalf("the fixture does not hit what it should (%T), so the allocation "+
			"count below is measuring the wrong walk", hit)
	}
	if n := testing.AllocsPerRun(100, func() { m.HitTest(0, 0) }); n != 0 {
		t.Errorf("HitTest allocated %v times per call, want 0. It runs on every "+
			"UNCAPTURED motion report — ?1003h sends one per cell crossed — so "+
			"per-event garbage here is paid on every uncaptured pointer move "+
			"across the screen", n)
	}

	// THE ZERO ABOVE IS THE WALK'S, NOT THE FRAME'S, and measuring it
	// against twoKids alone could not tell the two apart: twoKids
	// returns a stored slice, so a walk through it allocates nothing
	// whatever the walk costs its containers. Two shipped hosts build a
	// fresh slice per call (ToastHost, AdornmentLayer — #513), and under
	// either of them the number a user pays is 1 per motion event, not
	// 0. Raised in review of #458, where the sentence had been restated
	// in three normative places with no arm that could falsify it.
	//
	// ONE PER ALLOCATING CONTAINER ON THE PATH is the assertion, not "1":
	// the walk adds nothing of its own, so two nested cost exactly two.
	deep := &freshKids{kids: []Component{&stripe{ch: 'D'}}}
	shallow := &freshKids{kids: []Component{deep}}
	c2 := NewComposer(shallow, 12, 3)
	t.Cleanup(c2.Close)
	c2.Frame()
	m2 := NewFocusManager(shallow)
	if hit := m2.HitTest(0, 0); hit != Component(deep.kids[0]) {
		t.Fatalf("the allocating fixture hits %T, so the count below is not the walk "+
			"descending through both containers", hit)
	}
	if n := testing.AllocsPerRun(100, func() { m2.HitTest(0, 0) }); n != 2 {
		t.Errorf("a walk through two containers that each build a fresh child slice "+
			"allocated %v times per call, want exactly 2 — one per container. More "+
			"than that is the walk's own garbage, which the zero above says there is "+
			"none of; fewer means ChildComponents stopped allocating, and mouse.go, "+
			"docs/architecture.md and CLAUDE.md all say it does", n)
	}
}

// freshKids is twoKids with the shipped hosts' ChildComponents —
// ToastHost (components/toast.go) and AdornmentLayer
// (components/adorn.go) both build a fresh slice per call. It exists so
// the root package can measure what that costs the hit walk without
// importing components, which imports this package.
type freshKids struct {
	Base
	kids []Component
}

func (f *freshKids) ChildComponents() []Component {
	kids := make([]Component, len(f.kids))
	copy(kids, f.kids)
	return kids
}
func (f *freshKids) Render(*Frame)       {}
func (f *freshKids) Measure(a Size) Size { return a }
func (f *freshKids) Arrange(b Rect) {
	f.Base.Arrange(b)
	for _, k := range f.kids {
		ArrangeChild(k, b)
	}
}

// countingBox reports how many times something asked it for its
// children, which is the only way from outside the package to tell
// whether a hit walk ran at all. Every walk in the framework goes
// through ChildComponents, so the count is only meaningful as a DELTA
// around one call with no frame in between.
type countingBox struct {
	Base
	kids  []Component
	walks int
}

func (c *countingBox) ChildComponents() []Component { c.walks++; return c.kids }
func (c *countingBox) Render(*Frame)                {}
func (c *countingBox) Measure(avail Size) Size      { return avail }
func (c *countingBox) Arrange(b Rect) {
	c.Base.Arrange(b)
	for _, k := range c.kids {
		ArrangeChild(k, b)
	}
}

// dragSink is a captor that records the motion events it is routed.
type dragSink struct {
	stripe
	moves   int
	presses int
}

func (d *dragSink) HandleMouseMove(input.MouseEvent) bool { d.moves++; return true }

// A PRESS COUNTER, so the held-press arm can say the dispatch still
// reached the captor rather than only that the walk was skipped.
func (d *dragSink) HandleMouse(ev input.MouseEvent) bool {
	if ev.Kind == input.MousePress {
		d.presses++
	}
	return true
}

// TestADragDoesNotWalkTheTreeOnEveryMove is the cost #465 added, paid on
// the one path that cannot use the result.
//
// A captured MouseMove is a drag, and a drag routes to the captor:
// target() returns m.captor whatever the hit is, and the hover update is
// skipped while captured. So both consumers of the walk are dead — and
// the walk itself got dearer with #465, which took away the early exit
// on the first hit so ranks could be compared across the whole tree.
// ?1003h sends one motion report per cell crossed, so this is a
// whole-tree walk per cell of every drag, for an answer nothing reads.
//
// THE DELTA, NOT THE TOTAL, and no frame between the two measurements:
// Compose, layout and focus all walk ChildComponents too, so an absolute
// count would be measuring the framework rather than this dispatch.
//
// The uncaptured arm is the non-vacuity floor. Without it a DispatchMouse
// that had stopped walking entirely — or a fixture the walk never
// reaches — would satisfy the captured arm and look like the
// optimization working. Raised in review of #458.
func TestADragDoesNotWalkTheTreeOnEveryMove(t *testing.T) {
	sink := &dragSink{stripe: stripe{ch: 'S'}}
	// TOP IS NOT THE CAPTOR, which is what makes "routes to the captor"
	// distinguishable from "routes to the hit". Both children take the
	// box's whole bounds and only one of them can be under the pointer;
	// which one is ASSERTED by the uncaptured arm below rather than
	// stated here, so this fixture teaches no ordering rule of its own.
	// Raised in review of #458.
	// TOP IS A dragSink TOO, only so the IMPLICIT-capture arm has an
	// observable. A press with no capture live makes the HIT the captor,
	// so on that arm the captor is `top` — and "the captor was still
	// routed the event" needs a counter on whichever component holds the
	// capture. This changes nothing about the fixture's point: `sink` is
	// still the captor that is not the hit, which is what the held arms
	// need. Raised in review of #458.
	top := &dragSink{stripe: stripe{ch: 'T'}}
	box := &countingBox{kids: []Component{sink, top}}
	c := NewComposer(box, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()
	m := NewFocusManager(box)

	move := input.MouseEvent{Kind: input.MouseMove, X: 0, Y: 0}
	wheel := input.MouseEvent{Kind: input.WheelDown, X: 0, Y: 0}

	before := box.walks
	moves := sink.moves
	m.DispatchMouse(move)
	if box.walks == before {
		t.Fatalf("an UNCAPTURED move asked the tree for its children %d times, "+
			"want more than 0 — the walk this test is about does not reach this "+
			"fixture, so the captured arm below would pass over nothing",
			box.walks-before)
	}
	if sink.moves != moves {
		t.Fatalf("an UNCAPTURED move reached the captor-to-be, so it is also the " +
			"component under the pointer — and the captured arm below cannot then " +
			"tell routing to the CAPTOR from routing to the HIT")
	}

	// THE OTHER DIRECTION OF THE SAME CONDITION, and it is narrower than
	// it first looks. An UNCAPTURED press walks because of the first
	// disjunct, so removing the press clause entirely does not change
	// it — measured, the whole root suite stays green. The one state
	// the clause decides is a press arriving while an IMPLICIT capture
	// is live: m.captor is set, m.held is false, and the `if !m.held`
	// block must re-take the captor from the new hit. Dropping the
	// clause leaves that press unwalked and the captor stale.
	//
	// So the arm is the SECOND press, and the first is its setup rather
	// than its subject. Raised in review of #458.
	press := input.MouseEvent{Kind: input.MousePress, X: 0, Y: 0}
	m.DispatchMouse(press)
	if m.captor == nil {
		t.Fatal("an UNCAPTURED press set no captor, so the second press below is " +
			"not the implicit-capture case and the arm would pass over nothing")
	}
	if m.held {
		t.Fatal("a press established a HELD capture, so the arm below measures " +
			"the held case the wheel arm already covers")
	}
	before = box.walks
	m.DispatchMouse(press)
	if n := box.walks - before; n == 0 {
		t.Error("a press arriving while an IMPLICIT capture is live did not walk " +
			"the tree, so the captor it re-takes from the hit is whatever the " +
			"previous press left there — the pointer moved and the capture did not")
	}
	// AND THE MOVE UNDER THAT SAME IMPLICIT CAPTURE, which is the
	// ordinary press-drag and the row this table did not have. Every
	// other arm here runs after CaptureMouse, so all of them measure a
	// HELD capture — and the condition being pinned is
	// `m.captor == nil`, not `!m.held`. The state no arm entered was
	// `captor != nil && !held`, which is what a press-drag IS:
	// apps/wysiwyg/components/preview/preview.go says so in as many
	// words ("THE PRESS ALREADY CAPTURED THIS PANE … No CaptureMouse
	// call is needed"), and scrollbar thumbs and text selection are the
	// same shape.
	//
	// Measured: rewriting BOTH halves of the condition to the held form
	// — DispatchMouse's `m.captor == nil` to `!m.held` and MouseTarget's
	// `m.captor != nil` to `m.held` — left the root, components and
	// control suites entirely green, while restoring a whole-tree walk
	// per cell crossed on the commonest drag in the framework. That is
	// the cost this test exists to forbid, and it was unpinned on the
	// only capture kind most users ever produce. Raised in review of
	// #458.
	before = box.walks
	topMoves := top.moves
	m.DispatchMouse(move)
	if n := box.walks - before; n != 0 {
		t.Errorf("a move under an IMPLICIT capture walked the tree %d times for "+
			"a hit nothing reads. This is the ordinary press-drag — no "+
			"CaptureMouse call anywhere — so a condition written on m.held "+
			"rather than on m.captor pays a whole-tree walk per cell crossed "+
			"for every one of them", n)
	}
	if top.moves == topMoves {
		t.Error("the implicit captor was not routed the move, so skipping the " +
			"walk changed the dispatch rather than only its cost")
	}
	// The wheel is the same default arm and the same pair, one Kind
	// over; asserted here too because the condition is read once per
	// Kind and a fix aimed at moves can miss it.
	before = box.walks
	m.DispatchMouse(wheel)
	if n := box.walks - before; n != 0 {
		t.Errorf("a wheel under an IMPLICIT capture walked the tree %d times "+
			"for a hit nothing reads", n)
	}

	m.DispatchMouse(input.MouseEvent{Kind: input.MouseRelease, X: 0, Y: 0})

	if !m.CaptureMouse(sink) {
		t.Fatal("the captor refused the capture, so the arm below is not a drag")
	}
	before = box.walks
	moves = sink.moves
	m.DispatchMouse(move)
	if n := box.walks - before; n != 0 {
		t.Errorf("a CAPTURED move walked the tree %d times for a hit nothing "+
			"reads: target() answers with the captor and the hover update is "+
			"skipped while captured, so every cell crossed in every drag pays "+
			"for a whole-tree walk", n)
	}
	if sink.moves == moves {
		t.Error("the captor was not routed the move, so skipping the walk changed " +
			"the dispatch rather than only its cost")
	}

	// THE WHEEL, which the first version of this skip left paying. It
	// falls to DispatchMouse's default arm, where target(hit) is the
	// captor and setHover is never reached — the same dead pair as the
	// move, reached by scrolling mid-drag.
	before = box.walks
	m.DispatchMouse(wheel)
	if n := box.walks - before; n != 0 {
		t.Errorf("a CAPTURED wheel walked the tree %d times for a hit nothing "+
			"reads: the default arm routes to target(hit), which is the captor, "+
			"and the hover update is not on that path at all", n)
	}

	// THE PRESS, WHILE THE CAPTURE IS HELD, which is the arm neither
	// direction of the condition had. A press reads the hit only to set
	// the IMPLICIT captor from it — the whole `if !m.held` block — so on
	// a HELD capture it reads nothing either, and the skip said "press"
	// flat. Reachable the way the wheel is: a click arriving mid-drag,
	// while a splitter or a scrollbar holds the pointer.
	//
	// BOTH HALVES, because a condition narrowed too far would stop the
	// press reaching the captor at all, and a walk count alone cannot
	// tell that from the saving. Raised in review of #458.
	before = box.walks
	presses := sink.presses
	m.DispatchMouse(input.MouseEvent{Kind: input.MousePress, X: 0, Y: 0})
	if n := box.walks - before; n != 0 {
		t.Errorf("a press arriving while the capture is HELD walked the tree %d "+
			"times for a hit nothing reads: the block that sets the captor from "+
			"the hit runs only when the capture is implicit, and target(hit) "+
			"hands back the captor either way", n)
	}
	if sink.presses == presses {
		t.Error("the held captor was not routed the press, so narrowing the walk " +
			"changed the dispatch rather than only its cost")
	}
}

// The same skip, on the query — which is the caller that pays for it
// most and was the last to get it.
//
// MouseTarget is documented as "the query that models where an event
// would actually route", and control/input.go's Service.mayPoint asks it
// once per pointer event for every guest. While DispatchMouse skipped
// the walk for a captured move and MouseTarget did not, a guest dragging
// inside an island paid a whole-tree walk per cell crossed for an answer
// target() discards — the cost #465 made dearest, on the caller furthest
// from the change.
//
// THE DELTA, NOT THE TOTAL, and the uncaptured arm is the non-vacuity
// floor, for the reasons TestADragDoesNotWalkTheTreeOnEveryMove gives.
//
// THE CAPTOR IS NOT THE COMPONENT UNDER THE POINTER, and until round
// seven it was — one child, which was both, so both arms asserted
// `got == sink` and neither could tell "returns the captor" from
// "returns the hit". The doc claimed the opposite: that the answer
// assertions would catch a skip which changed the answer rather than
// only the cost. They now do. Two children take the box's whole bounds
// and the uncaptured arm asserts which one HitTest answers with; the
// captured arm must answer the OTHER one, so a skip that returned the
// hit reddens it. Raised in review of #458.
func TestADragIsNotWalkedForByAQueryEither(t *testing.T) {
	sink := &dragSink{stripe: stripe{ch: 'S'}}
	top := &stripe{ch: 'T'}
	box := &countingBox{kids: []Component{sink, top}}
	c := NewComposer(box, 12, 3)
	t.Cleanup(c.Close)
	c.Frame()
	m := NewFocusManager(box)

	move := input.MouseEvent{Kind: input.MouseMove, X: 0, Y: 0}
	wheel := input.MouseEvent{Kind: input.WheelDown, X: 0, Y: 0}

	before := box.walks
	if got := m.MouseTarget(move); got != Component(top) {
		t.Fatalf("an UNCAPTURED move targets %#v, want the top stripe under it — "+
			"the fixture this test measures is not the one being walked", got)
	}
	if box.walks == before {
		t.Fatalf("an UNCAPTURED move asked the tree for its children %d times, "+
			"want more than 0 — the walk this test is about does not reach this "+
			"fixture, so the captured arm below would pass over nothing",
			box.walks-before)
	}

	// THE IMPLICIT CAPTURE FIRST, because every arm below runs after
	// CaptureMouse and so measures a HELD one — while the condition
	// being pinned is `m.captor != nil`. The state no arm entered was
	// `captor != nil && !held`, which is the ordinary press-drag: a
	// press with nothing captured makes the hit the captor and sets no
	// hold. Measured, rewriting both halves of the pair to the held
	// form — this query's `m.captor != nil` to `m.held` and
	// DispatchMouse's `m.captor == nil` to `!m.held` — left the root,
	// components and control suites green while restoring a whole-tree
	// walk per cell crossed for every press-drag, once per guest in
	// Service.mayPoint.
	//
	// THE WALK IS THE WHOLE CLAIM ON THIS ARM, and saying so is the
	// point: under an implicit capture the captor IS the hit, so
	// "targets the captor" and "targets the hit" are the same answer
	// here and only the count discriminates. The held arms below are
	// where the routing half is asserted. Raised in review of #458.
	m.DispatchMouse(input.MouseEvent{Kind: input.MousePress, X: 0, Y: 0})
	if m.captor == nil || m.held {
		t.Fatalf("a press with nothing captured left captor=%v held=%v, want an "+
			"IMPLICIT capture — the arm below is then not the press-drag it "+
			"is written for", m.captor != nil, m.held)
	}
	before = box.walks
	if got := m.MouseTarget(move); got != Component(top) {
		t.Errorf("a move under an IMPLICIT capture targets %#v, want the captor "+
			"the press took, which is the top stripe", got)
	}
	if n := box.walks - before; n != 0 {
		t.Errorf("a move under an IMPLICIT capture walked the tree %d times for "+
			"a hit nothing reads. This is the ordinary press-drag — no "+
			"CaptureMouse call anywhere — so a condition written on m.held "+
			"rather than on m.captor pays this per cell crossed, per guest", n)
	}
	m.DispatchMouse(input.MouseEvent{Kind: input.MouseRelease, X: 0, Y: 0})

	if !m.CaptureMouse(sink) {
		t.Fatal("the captor refused the capture, so the arm below is not a drag")
	}
	for _, tc := range []struct {
		what string
		ev   input.MouseEvent
	}{
		{"move", move},
		{"wheel", wheel},
		// A PRESS ON A HELD CAPTURE reads nothing either — the captor
		// is already set and target() answers with it — which is the
		// condition this query has spelled with !m.held since it was
		// written and DispatchMouse did not. Raised in review of #458.
		{"held press", input.MouseEvent{Kind: input.MousePress, X: 0, Y: 0}},
		// THE RELEASE IS THE FOURTH KIND, and it is the whole of the
		// difference between this query's condition and DispatchMouse's.
		// A captured release reads the hit THERE — m.within(captor, hit)
		// decides whether a click is synthesized — and reads nothing
		// HERE, because a query synthesizes nothing. That asymmetry is
		// argued in mouse.go and in the spec, and until this row it was
		// argued nowhere that runs: widening the early return to
		// dispatch's shape,
		//
		//	&& ev.Kind != input.MouseRelease
		//
		// left the root suite, components and control all green while
		// restoring a whole-tree walk per captured release in
		// Service.mayPoint — per guest, per release, on the caller the
		// spec calls the load-bearing one. Measured; this row is what
		// turns it red.
		{"release", input.MouseEvent{Kind: input.MouseRelease, X: 0, Y: 0}},
	} {
		before = box.walks
		if got := m.MouseTarget(tc.ev); got != Component(sink) {
			t.Errorf("a CAPTURED %s targets %#v, want the captor — the skip has "+
				"changed the answer, not only its cost, and the top stripe is "+
				"what it answers with when it returns the hit", tc.what, got)
		}
		if n := box.walks - before; n != 0 {
			t.Errorf("a CAPTURED %s walked the tree %d times for a hit nothing "+
				"reads: MouseTarget discards it in target(), and control's "+
				"Service.mayPoint asks this per pointer event for every guest",
				tc.what, n)
		}
	}
}
