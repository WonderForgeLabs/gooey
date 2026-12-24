package gooey

import (
	"time"

	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

// The pointer half of the input chapter. Mouse events route the way keys
// do — tunnel down to the target, then bubble back up its ancestors —
// but the target is found by hit-testing the retained tree instead of by
// focus, and three framework behaviors wrap the routing: hover tracking,
// focus-follows-click, and pointer capture, which suspends the first two
// for the length of a drag.

// MouseHandler is the optional interface for components that consume
// pointer events. Returning true stops propagation.
type MouseHandler interface{ HandleMouse(input.MouseEvent) bool }

// MouseMoveHandler opts a component into raw motion events (drag, resize).
// Motion is high-frequency, so it is delivered only to components that ask
// for it — everything else sees hover enter/leave instead.
type MouseMoveHandler interface{ HandleMouseMove(input.MouseEvent) bool }

// PreviewMouseHandler is the pointer twin of PreviewKeyHandler: an
// ancestor of the routing target is offered the event on the way down,
// root first, and returning true ends the dispatch before the target
// sees it. It covers every kind, motion included, which is what lets an
// overlay swallow the pointer for the layer underneath.
type PreviewMouseHandler interface{ PreviewMouse(input.MouseEvent) bool }

// HoverTarget is how the framework tells a component the pointer entered or
// left it. HoverState implements it.
type HoverTarget interface{ SetHovered(bool) }

// HoverState is the pointer twin of FocusState, and works the same way:
// the flag is a source property, so a Render that reads IsHovered() gets
// enter/leave as damage and only the component entered and the one left
// repaint. Components that do not embed it cost nothing — the dispatcher
// simply finds no hover target.
type HoverState struct{ hovered *prop.Property[bool] }

func (h *HoverState) SetHovered(v bool) { h.hover().Set(v) }
func (h *HoverState) IsHovered() bool   { return h.hover().Get() }

func (h *HoverState) hover() *prop.Property[bool] {
	if h.hovered == nil {
		h.hovered = prop.NewSource(false)
	}
	return h.hovered
}

// HitTestTransparent marks components the pointer passes THROUGH:
// hit-testing never returns one, so events land on whatever sits
// beneath. Its children remain hittable — transparency is about the
// component's own (often invisible) surface, not its subtree.
//
// The overlay hosts need this to exist at all: a ToastHost or an
// AdornmentLayer spans the whole page, so wherever the walk reaches it
// it would be an invisible layer eating every click and starving every
// hover beneath it. Non-interactive adornments (a tooltip's popup) are
// transparent for the same reason.
//
// It also used to be what kept those two HOSTS safe under a
// paint/input divergence, and that divergence is gone: this walk asks
// overlayOf now (#465), so an overlay is hit where it paints rather than
// where it was declared. Transparency is still the right answer for a
// full-page host — it should not eat clicks it has no use for — but it
// is no longer load-bearing for anyone else's correctness.
//
// Their CHILDREN were the case that actually bit: a Toast was hittable,
// so a host declared first painted its toasts above a button and left
// the click to the button. TestARankOrdersHitTestingAsWellAsPaint now
// pins the agreement. A toast is no longer hittable on its own surface
// at all — see PointerSparse, which is what it implements instead.
type HitTestTransparent interface{ HitTestTransparent() bool }

// PointerSparse marks a subtree whose EMPTY AREA the pointer passes
// through. Inside it — the marked component included — a component is
// hit only if it takes the pointer: it handles mouse events
// (MouseHandler) or it is a focus stop that accepts focus. Everything
// else in the subtree is treated as HitTestTransparent, so a press on a
// toast's text or padding reaches whatever the toast covers, while a
// press on the toast's button reaches the button.
//
// It is not HitTestTransparent applied to every descendant, and the
// difference is the reason it exists: HitTestTransparent is a property
// of ONE component's own surface and says nothing about its children,
// and a toast's content is an app's template — an ordinary Border, Text
// and Button that cannot be asked to declare anything. The rule has to
// be the subtree's, decided where the subtree is rooted.
//
// "Takes the pointer" is decided on the component, not on its ancestors,
// so an interactive container (a MouseHandler) is hit over its own
// non-interactive children: the walk visits the container first and the
// child never becomes a candidate. Hover follows the press, as it does
// everywhere (DispatchMouse derives both from one walk), so the empty
// area of a toast does not steal the hover of what is beneath it either.
//
// Issue #481 is what this settles: a toast used to take every press on
// the cells it covered for as long as it was up; docs/specs/
// 2026-12-21-actionable-toasts.md carries the decision.
type PointerSparse interface{ PointerSparse() }

// takesPointer is PointerSparse's test for "a component the user can
// point at": it handles mouse events, or it is a focus stop.
func takesPointer(w Component) bool {
	if _, ok := w.(MouseHandler); ok {
		return true
	}
	f, ok := w.(Focusable)
	return ok && f.AcceptsFocus()
}

// PointerFollower is implemented by a component whose arranged position
// comes from the POINTER rather than from its place in the tree: a drag
// ghost, a drop indicator, a marquee rectangle, a crosshair. It is the
// free-position half of the adornment layer (issue #177) — an adornment
// that implements it is exempt from the layer's anchor sweep entirely
// (there is no anchor to be gone) and has Place called with the
// pointer's cell instead of an anchor's bounds.
//
// The METHOD is what decides whether the component is following RIGHT
// NOW; implementing the interface at all is what makes it free. The two
// are deliberately different questions, because the wakeup cost lives
// on the first one and the lifetime on the second: ?1003h reports a
// motion event per cell crossed, so a component that follows for the
// length of a gesture must stop costing anything the moment the gesture
// ends, without having to leave the layer to do it. A parked follower —
// in the layer, FollowsPointer() false — is arranged to a zero rect and
// costs exactly nothing per motion.
//
// The Composer arms an observer for every component that implements
// this (Composer.armPointer, the armFrozen shape): the observer CALLS
// FollowsPointer, so whatever the implementation reads to decide becomes
// its dependency by the ordinary call-site rule, and only while the
// answer is true does it also read the pointer. That is what makes the
// wake self-scoping, and it is why nothing here asks the author to
// remember to read the pointer from Render. The observer is not a paint
// node: it schedules a frame and counts as no damage.
type PointerFollower interface{ FollowsPointer() bool }

// HitTest returns the component the pointer is over: THE ONE THAT PAINTS
// LAST among those whose arranged bounds — AND EVERY ANCESTOR'S BOUNDS —
// contain the cell. Collapsed subtrees, HIDDEN components, zero-size
// components, HitTestTransparent components, and the components of a
// PointerSparse subtree that do not take the pointer are not hit.
//
// The walk allocates nothing OF ITS OWN, which is the constraint the
// design was built under — UNCAPTURED motion runs it, and ?1003h sends
// one report per cell crossed. It still allocates whatever
// ChildComponents allocates, so a container should keep the slice it returns
// instead of building one per call. ToastHost and AdornmentLayer do
// since https://github.com/WonderForgeLabs/gooey/issues/513; Border and
// other single-child containers do not yet (https://github.com/WonderForgeLabs/gooey/issues/725).
//
// A DRAG REACHES IT ON NO MOTION EVENT AT ALL, which is the scoping
// this sentence lacked: while the pointer is captured, DispatchMouse
// calls HitTest only for an unheld press and a release, so a captured
// move runs no walk and allocates nothing. It said "it runs on every
// motion event" and "costs one allocation per motion event for as long
// as it is up" — false during a drag, which is the case the capture
// skip was added for, and this godoc is the only statement of that cost
// a downstream reader sees. docs/architecture.md retires the same
// wording in this change. Raised in review of #458.
//
// THE ANCESTOR CLAUSE IS THE ONE PLACE THE TWO PLANES STILL DIVERGE, and
// it is stated rather than fixed. This walk prunes on bounds at every
// node; paint walks c.paint flat and clips each node to ITS OWN rect, so
// a child arranged outside its parent's rectangle paints and can never
// be hit. Measured, with an overlay child arranged one row below its
// owner:
//
//	row 1 painted = the overlay's cells
//	HitTest(0, 1) = the page underneath
//
// That is the dropdown shape — Popup.ArrangeSurface exists to place a
// surface at a rect the owner chooses, and MenuBar.Arrange hands it a
// popupRect() below the bar row. No live bug follows, because
// popupSurface is the only non-transparent shipped Overlay whose bounds
// can escape its parent and Popup.Open takes capture; the sentence had
// to change anyway, because four files were claiming more than the code
// does. Descending into a lifted subtree regardless of the ancestor
// prune is the other resolution, and it is a behaviour change that wants
// its own PR — filed as #482, with both candidate resolutions and what
// each costs, because a deferral with no number cannot be checked for
// having happened. Pinned by TestAnOverlayOutsideItsParentPaintsAndIsNotHit
// so the divergence cannot quietly become something else.
// Raised in review of #478.
//
// WHAT THIS COST. The walk no longer returns on the first hit: an
// earlier sibling can out-rank a later one, so every subtree whose
// bounds contain the point is visited. It is still pruned by bounds at
// every node, which is where the work actually was — a sibling that does
// not contain the point costs the same rectangle test it always did, and
// siblings that do overlap were already both visited by the reverse
// walk on a miss. What is gone is the early exit on a HIT.
//
// AND THAT IS NOT "one extra rectangle test per remaining sibling",
// which is what this said and is an understatement. A sibling that does
// not contain the point still costs one test. A sibling that DOES is now
// descended in full — its whole subtree is visited to find whatever
// out-ranks the hit already in hand — where the early exit used to stop
// the walk dead. The cost is bounded by the containing subtrees, not by
// the sibling count, and overlapping containers are exactly where it is
// paid.
//
// HOW THE ORDER IS DERIVED and the #465 divergence that produced it are
// on hitTest below, with the record in
// docs/specs/2026-09-09-ranked-hit-testing.md. Moved off this doc in
// review of #458: it is what go doc and pkg.go.dev render for a public
// API, and it had grown a quoted block of unexported TEST types no
// reader of the published doc can resolve, plus the review history the
// spec already carries.
func (m *FocusManager) HitTest(x, y int) Component {
	// aborted is the bound on TOTAL WORK, and giving up the early return
	// on a hit is what made it necessary. See hitTest.
	var walk hitWalk
	hitTest(m.root, x, y, 0, false, 0, false, &walk)
	best := walk.best
	if walk.aborted {
		// NO ANSWER, rather than the answer from the prefix that was
		// visited. best.w at this point is whatever out-ranked the
		// candidates the walk happened to reach before it gave up, and
		// what makes that different from an ordinary partial result is
		// the ranking: an unvisited node can out-rank everything in
		// hand, so the prefix is not a subset of the answer, it is a
		// different question. DispatchMouse routes a press to whatever
		// comes back (see below) and consults no LayoutFault first.
		//
		// The pre-#465 walk returned early on the first hit, so a
		// faulting branch cost only that branch and the rest of the
		// walk still answered. That is gone with the early exit, and
		// pretending otherwise is what a partial return would do.
		//
		// Costs nothing on a legal tree: the cap never fires on one.
		// What keeps a live composition off this branch is NOT
		// Composer.build — build bounds by IDENTITY, so it refuses a
		// control that includes itself and says nothing about depth.
		// Depth is bounded by MeasureChild and ArrangeChild, which cap
		// at MaxLayoutDepth (layout.go), so a tree deep enough to abort
		// this walk has already failed to lay out. Citing build for it
		// named the wrong mechanism, which is worse than naming none:
		// somebody changing build's identity bound would read this as
		// covering the walk. Read the report with Composer.LayoutFault.
		// Raised in review of #458.
		return nil
	}
	return best.w
}

// hitWalk is the state one HitTest threads through the whole walk: how
// many nodes have been numbered, the best candidate so far, and whether
// the depth cap has given up.
//
// ONE POINTER RATHER THAN THREE OUT-PARAMETERS, which is what hitTest's
// signature was — nine parameters, three of them pointers written back
// through. The three are one thing (the walk's own state) and were
// threaded identically through every call, so the grouping is the
// argument list saying what it is. It also gives `aborted`'s reasoning a
// field to live on rather than a position. Free, and pinned free:
// TestTheHitWalkAllocatesNothing is a zero this refactor could only lose
// by escaping the struct. Raised in review of #458.
type hitWalk struct {
	order   int
	best    hitCandidate
	aborted bool
}

// hitCandidate is the running best of the walk: the component that paints
// last among those found so far. Held by pointer through the recursion
// rather than returned, so the walk still allocates nothing.
//
// order is the node's index in VISIT ORDER AMONG THE NODES THIS WALK
// REACHES, and it is the LAST question asked rather than the rule: the
// overlay layer decides first, then the rank within it, and position
// separates only two components that tie on both.
//
// NOT an index into c.nodes, and this said it was. The increment sits
// after the bounds test (see hitTest), so only nodes whose bounds
// contain the point are numbered, while c.nodes numbers every composed
// node. The two agree on RELATIVE order among the nodes both see, which
// is all beatenBy needs and is why this walk can run forward where the
// old one had to run in reverse — and the equivalence claim is exactly
// what the comment at the increment calls the defect it removed. A
// reader repairing this walk from the old wording moves the increment
// above the bounds test to "restore the document index", and the suite
// stays green, which that comment also records. Raised in review of
// #458.
type hitCandidate struct {
	w       Component
	rank    int
	overlay bool
	order   int
}

// beatenBy reports whether a candidate with these coordinates paints
// above the one already held. It is appendByRank's ordering, asked one
// pair at a time: the lifted layer is above the ordinary one, a higher
// rank is above a lower one WITHIN that layer, and equal ranks fall back
// to position — which is where document order still decides something,
// and the only place it does.
//
// rank is not consulted for two ordinary components, because it is not
// meaningful there — overlayOf returns 0 for them, so comparing it would
// be reading a field that means nothing rather than a tie.
func (h *hitCandidate) beatenBy(overlay bool, rank, order int) bool {
	if h.w == nil {
		return true
	}
	if h.overlay != overlay {
		return overlay
	}
	if overlay && h.rank != rank {
		return rank > h.rank
	}
	return order > h.order
}

// "Paints last" is one sentence and it is deliberately the SAME sentence
// the Composer's paint order is derived from, because the two used to be
// different rules that happened to agree. Document order gives you
// children over ancestors and later siblings over earlier ones, which is
// what this walk used to say directly; the overlay layer (#437) and its
// ranks (#439) then made paint answer something else, and #465 was the
// two planes disagreeing:
//
//	over  := &rankedStripe{stripe{ch: 'O', rank: OverlayRankToast}}
//	under := &overlayStripe{stripe{ch: 'U'}}   // rank 0, declared later
//
// `over` painted over `under` and `under` took the click. Under the
// retired "declare it last is z-order" rule that could not happen — the
// thing on top was also the thing this walk found first — so the
// divergence arrived with the freedom, not with the layer.
//
// The fix is not a second ordering; it is asking the ONE ordering.
// overlayOf is the shared membership-and-rank rule (component.go),
// orderPaint and gooey.Compose's collectPaint already call it, and a hit
// candidate is now compared on exactly what appendByRank orders by:
// the overlay layer above the ordinary one, then a higher rank within
// it, and only then document order.
// Nothing here consults the Composer, because it does not need to
// — the rule is a function of the tree, which is the whole reason it was
// extracted in #438.
//
// Popup never depended on any of this: it holds pointer capture while
// open (Popup.Open), so presses never reach the walk. That is Popup's
// mechanism, not something the Overlay marker provides — an overlay that
// takes no capture is now routed correctly instead of being documented
// as an exception in four files.
//
// depth is threaded rather than counted in a package variable because
// this walk returns from the middle of a loop on every miss — the
// deferred-decrement trick MeasureChild uses would cost a defer per
// component per mouse move, and a parameter costs an increment.
//
// parentOverlay and parentRank are threaded for the same reason
// orderPaint inherits them down c.nodes: membership moves a whole
// SUBTREE, so a node's answer is its lifting ancestor's, and asking each
// node on its own would let a nested Overlay sort out of its parent's
// run.
// THE DEPTH CAP ABORTS THE WHOLE WALK, not just the branch it fired on,
// and that is the difference between a bound and a decoration.
//
// Every other walk in this package unwinds a cycle in MaxLayoutDepth
// steps because it takes one branch at a time — Measure follows a
// container's children in order and returns up; a cycle through a
// single-child container is a LINE. This walk gave up the early return on
// a hit (an earlier sibling can out-rank a later one, so every subtree
// whose bounds contain the point has to be visited), and that early
// return was the only thing bounding total work. On a container that is
// its own child TWICE, each level then visits both children instead of
// unwinding on the first hit: 2^MaxLayoutDepth visits.
//
// Measured in review of #478 — the base branch returned in 11ms, this
// walk had not returned after 10 SECONDS, with the `depth >
// MaxLayoutDepth` line below still present, still recording a fault, and
// still looking like the bound. A cap that reports a fault and then hangs
// is worse than no cap, because the fault says "handled".
//
// ON A LEGAL TREE THE CAP NEVER FIRES, so aborting everything costs
// nothing and changes no answer. What it must NOT become is a budget on
// total VISITS: a wide legal tree — 2^12 nodes at depth 12 — would then be
// truncated, and every ordering assertion in this package would still
// pass, because truncation drops candidates rather than mis-comparing
// them. TestABranchingTreeUnderTheCapIsFullyVisited is what holds that
// apart, and TestHitTestOnABranchingCycleTerminates the other side.
//
// CLAUDE.md's layout-cycle paragraph claims all seven ChildComponents
// walks in this package are bounded, and this comment used to answer "it
// was true of six". That is the wrong reading of what the other six buy,
// and it flattered them.
//
// TWO of the seven — Compose and Focus — bound by IDENTITY: they already
// key a map by component, so a cycle terminates however it is shaped.
// The other five (Measure, Arrange, HitTest, Focusable, Render) bound by
// DEPTH against MaxLayoutDepth, and a depth cap bounds the length of a
// path, not the number of them. On a cycle that BRANCHES — a container
// including itself twice — the visit count is exponential in the cap
// rather than linear, so the walk terminates in the same sense that
// 2^512 node visits terminate. TestHitTestOnABranchingCycleTerminates is
// this walk's answer and TestABranchingTreeUnderTheCapIsFullyVisited is
// what stops that answer from being truncation.
//
// So the scope of this change is "hitTest gained a whole-walk abort on
// the depth cap", not "hitTest caught up with six walks that were
// already safe". NOT a node budget, which is what this said until review
// of #458: nothing here counts visits, and reading it as a budget is
// exactly the claim TestABranchingTreeUnderTheCapIsFullyVisited exists
// to forbid — a tree that branches under the cap is walked in full,
// however many nodes that is. The other
// four depth-bounded walks are unchanged and still explode on a
// branching cycle; that is #375's seam, and the reason it is not fixed
// here is that a budget belongs in one walk-the-children primitive
// rather than in five copies. Raised in review of #458.
func hitTest(w Component, x, y, depth int, parentOverlay bool, parentRank int, sparse bool, st *hitWalk) {
	// ONE CHECK, HERE, and the sibling loop below deliberately has no
	// second one. A `if st.aborted { return }` after each recursive call
	// looks like the belt to this braces and is a SILENT mutation:
	// measured, removing it fails nothing, because this line already
	// turns every remaining sibling into an immediate return. What it
	// would save is one no-op call per sibling on a walk that is
	// unwinding anyway. Two mechanisms where removing either is silent is
	// a state to resolve, not to ship.
	if st.aborted {
		return
	}
	if depth > MaxLayoutDepth {
		noteLayoutFaultAt("HitTest", w, depth)
		st.aborted = true
		return
	}
	if l := LayoutOf(w); l != nil && l.Visibility == Collapsed {
		return
	}
	b, ok := w.(Bounded)
	if !ok {
		return
	}
	r := b.Bounds()
	if x < r.X || y < r.Y || x >= r.X+r.W || y >= r.Y+r.H {
		return
	}
	// WHICH SIDE OF THE BOUNDS TEST THIS SITS ON DOES NOT MATTER, and
	// that is worth writing down because it looks like it should. An
	// earlier spelling numbered every visited node and carried a comment
	// arguing the number had to be a document index rather than a count
	// of hits; moving it here was measured and is SILENT across the
	// suite, because it is an equivalent change. Nodes are numbered in
	// visit order either way, a miss is never a candidate, and only
	// candidates are ever compared — so the two spellings differ in the
	// values and agree on every ordering. The comment was the defect,
	// not the placement.
	mine := st.order
	st.order++
	overlay, rank := overlayOf(w, parentOverlay, parentRank)
	// Inherited like the overlay membership above, and for the same
	// reason: the rule belongs to the subtree, so a descendant answers
	// its marked ancestor's question rather than its own.
	if _, ok := w.(PointerSparse); ok {
		sparse = true
	}
	if c, ok := w.(Container); ok {
		// DELIBERATELY no Frozen check here, and it is not an oversight.
		// Freezing constrains DISPATCH, not this query: hit-testing must
		// keep descending INTO a frozen subtree so a design surface can
		// call HitTest, find the actual <Button> under the pointer and
		// select it, while DispatchMouse hands the press to the frozen
		// host (see FocusManager.target). Stopping the descent here would
		// make click-to-select impossible, and every freeze test would
		// stay green while it broke.
		//
		// THE WORD "DEEPEST" CAME OUT OF THIS COMMENT in review of #478.
		// It read "must keep returning the deepest component", which is
		// the pre-#465 contract, twelve lines above the comparison that
		// retired it — and the guard could not see it because
		// deepestClaim matched `returns?` and not `returning`. The claim
		// the sentence makes is fine; what a design surface recovers is
		// the component the document put under the pointer, which is now
		// the one that paints last there.
		for _, kid := range c.ChildComponents() {
			hitTest(kid, x, y, depth+1, overlay, rank, sparse, st)
		}
	}
	if t, ok := w.(HitTestTransparent); ok && t.HitTestTransparent() {
		return
	}
	// After the descent, like the transparency test above: a sparse
	// component's own surface passes the pointer through, but what it
	// contains is still visited.
	if sparse && !takesPointer(w) {
		return
	}
	// A COMPONENT THAT RENDERS NO CONTENT IS NOT UNDER THE POINTER, and
	// this walk let a Hidden one win. Measured, with a Hidden component
	// declared after a visible sibling at the same rect:
	//
	//	later sibling Visible   → hit = the later one
	//	later sibling Hidden    → hit = the later one   ← renders nothing
	//	later sibling Collapsed → hit = the earlier, visible one
	//
	// The contract this branch wrote into six files turns on what a
	// component CONTRIBUTES: paintable() is what every paint path gates
	// the Render on, so a Hidden node contributes no content and cannot
	// be the thing the user is pointing at. A Hidden button silently
	// eating the presses on what is behind it is the shape that costs.
	// Raised in review of #478.
	//
	// "RENDERS NO CONTENT", NOT "PAINTS NOTHING" (retired wording),
	// because a hidden CONTAINER's Visible children still paint. The
	// hidden node itself did write cells, until #508 for a leaf and
	// #591 for a container's fill: Composer.build pre-cleared every
	// LEAF's bounds before any paintable test and marked the node
	// covered, so a hidden leaf wrote its rect LAST. Measured on #458's
	// branch, same fixture, reading the cells rather than the hit:
	//
	//	later sibling Visible   → row0 "OOOOOOOOOOOO"  hit = the later one
	//	later sibling Hidden    → row0 "            "  hit = the earlier one
	//	later sibling Collapsed → row0 "UUUUUUUUUUUU"  hit = the earlier one
	//
	// So in the middle row this walk returned a component that owned
	// NONE of the cells under the pointer. The gate was right — a hidden
	// button must not take the press — and the erasure beneath it was a
	// defect in the damage model rather than a consequence of this
	// walk. https://github.com/WonderForgeLabs/gooey/issues/508 fixed
	// it: a hidden leaf no longer pre-clears, the Hidden row now reads
	// "UUUUUUUUUUUU", and the hit and the cells agree. Raised in review
	// of #458, which also measured the table above.
	//
	// THE NODE, NOT THE SUBTREE, and that difference is the whole reason
	// this is not the Collapsed check thirty lines up. Collapsed is out
	// of layout and takes its children with it. Hidden is one node's
	// property: a hidden CONTAINER's Visible children still paint
	// where its chrome used to be — apps/wysiwyg/dock.go's "one sharp edge"
	// paragraph is about exactly that — so a Visible child of a Hidden
	// parent is on screen and must stay hittable. Skipping the subtree
	// here would take it out of input while it is still under the
	// pointer.
	//
	// paintable() rather than a second Visibility test, because this is
	// the same question the paint path asks and asking it the same way
	// is what keeps the two from drifting — which is this branch's whole
	// thesis.
	if !paintable(w) {
		return
	}
	// THE ONE CONSUMER THIS COSTS, decided rather than inherited. The
	// comment above argues this walk must stay maximally permissive
	// BECAUSE it is a query — it refuses a Frozen check so
	// apps/wysiwyg's canvas can find the real <Button> under the pointer
	// and select it — and the gate twelve lines up removes a whole class
	// of component from that same query. Visibility is a first-class
	// markup attribute with Hidden in its enum, so a designer canvas can
	// hold one, and clicking it now selects the ancestor underneath.
	//
	// TAKEN: that is correct, and the two cases are not symmetric. A
	// frozen subtree is on screen — the designer is pointing at pixels
	// the user can see, and the walk owes them the component that drew
	// them. A Hidden node draws nothing, so there are no pixels of its
	// own to point at, and "select what is under the pointer" has no
	// answer that names it. Selecting it would mean the canvas and the
	// running app disagreeing about what a click means, which is the
	// divergence this branch exists to remove.
	//
	// What a designer needs instead is a way to reach a component that
	// is not on screen AT ALL, which is a tree-pane question rather than
	// a pointer one and is the same need a Collapsed element already
	// has — Collapsed has never been hittable and the canvas has always
	// lived with it. Raised in review of #458.
	if st.best.beatenBy(overlay, rank, mine) {
		st.best = hitCandidate{w: w, rank: rank, overlay: overlay, order: mine}
	}
}

// CaptureMouse routes every pointer event to w until ReleaseCapture,
// regardless of what the pointer is actually over. It reports false for a
// component that is not in the tree.
//
// A press already captures implicitly (see DispatchMouse), so this is for
// the cases a press cannot express: a component that must keep the
// pointer past the release, or one that takes it without a press at all.
// Called from inside a press handler it upgrades that press's implicit
// capture into a held one, which is how a drag survives the button
// coming up.
func (m *FocusManager) CaptureMouse(w Component) bool {
	if w == nil {
		return false
	}
	if _, live := m.parent[w]; !live {
		return false
	}
	m.captor, m.held = w, true
	return true
}

// ReleaseCapture gives the pointer back to hit-testing. Hover is left
// wherever it was frozen; the next motion event re-establishes it.
func (m *FocusManager) ReleaseCapture() { m.captor, m.held = nil, false }

// Captured returns the component holding the pointer, or nil.
func (m *FocusManager) Captured() Component { return m.captor }

// DispatchMouse routes a pointer event. The target is the component the
// pointer is over — or, while the pointer is CAPTURED, the captor
// regardless of where the pointer is. From there the event tunnels down
// the target's ancestor chain (PreviewMouseHandler, root first) and then
// bubbles up from the target like a key.
//
// Two framework behaviors run before the app sees anything, and both are
// skipped while captured: the hover target is updated, and a press moves
// focus to the nearest focusable component at or above the hit (the
// focus-follows-click convention). Wheel events follow the same rule as
// everything else — the captor while captured, the component under the
// pointer otherwise, never the focused one.
//
// A press CAPTURES the component it landed on until the release. That is
// what makes drags work: motion outside the component still reaches it,
// so a scrollbar thumb, a splitter or a text selection keeps tracking a
// pointer that has left its bounds, and the release always comes back to
// the component that started the gesture. The capture is given up on
// release unless the captor took it explicitly.
//
// A click is synthesized on release when the pointer is still inside the
// captor — the captor itself or anything under it — which is what makes
// a button pressed, dragged off and dragged back still fire, and a button
// released elsewhere not fire. It carries a click count, so a second
// click on the same component inside DoubleClickInterval arrives as
// Count 2.
func (m *FocusManager) DispatchMouse(ev input.MouseEvent) bool {
	// One retarget, here, for everything downstream. A frozen subtree does
	// not act, so for every routing purpose the effective hit IS the
	// frozen host: it takes the event, it takes the implicit capture, it
	// takes the focus a press moves, and the click synthesized on release
	// is measured against it.
	//
	// Retargeting only in target() was not enough and the press proved it:
	// a press sets the implicit captor from the hit BEFORE routing, and
	// target() returns the captor first, so the raw descendant got the
	// event back through the capture. Doing it once at the top is also why
	// setHover does not repeat the check.
	//
	// HitTest itself does not retarget: it answers with the component that
	// paints last among those the walk reaches — the overlay layer first,
	// then rank, then document order — see the comment there. This is
	// dispatch; that is a query.
	//
	// TWO retargets now, because AllowPointer and AllowHover are separate
	// categories and a design surface wants exactly that split: the
	// element under the pointer lights up, and clicking it does nothing.
	// hit is what ROUTES, hov is what HOVERS, and they are equal for every
	// host that answers the bool — AllowNone withholds both, so both walks
	// stop at the same ancestor.
	//
	// `under`, not `deepest`. #465 made HitTest answer by overlay layer
	// first, then rank, then document order, and this PR took the word
	// out of every comment in the tree and added deepestClaim to hunt it
	// in prose — while the one production call site went on naming its
	// result after the contract that had just been retired. No guard
	// reaches it: they all scan prose, and an identifier is not prose.
	// Raised in review of #478.
	//
	// NO WALK WHEN NOTHING READS IT. While the pointer is captured every
	// event routes to the captor — target() returns m.captor whatever the
	// hit is — and the hover update below is skipped too. So the walk was
	// paid for and thrown away, and it got dearer with #465, which took
	// away the early exit on the first hit so that ranks could be
	// compared across the whole tree.
	//
	// AN UNHELD PRESS AND A RELEASE ARE THE TWO THAT READ IT, which is
	// the whole condition: a press sets the IMPLICIT captor from the
	// hit, and a release measures m.within(captor, hit) to decide
	// whether a click is synthesized. Nothing else does.
	//
	// UNHELD, because a press arriving while something HOLDS an explicit
	// capture reads nothing either: the `if !m.held` block that assigns
	// m.captor from the hit is skipped, and target(hit) hands back the
	// captor. This said "press and release" flat, and paid for the walk
	// on a held-capture press — measured on the drag fixture, one walk
	// where MouseTarget on the identical event walked zero and answered
	// the same component. MouseTarget has spelled the condition with
	// !m.held since it was written, so the two disagreed about when they
	// walk while the comment gave a reason covering only the release.
	// Reachable the way the wheel is: a press mid-drag, while a splitter
	// or a scrollbar holds the pointer. Raised in review of #458.
	//
	// THE WHEEL WAS THE FIRST OF THE TWO. The first version of this skip
	// took MouseMove alone and called it "exactly the case where both
	// consumers are dead" — a captured WheelUp/WheelDown falls to the
	// default arm, where target(hit) is the captor and setHover is never
	// reached, so it discarded the walk too and went on paying for it.
	// Scrolling during a splitter or scrollbar drag is the reachable
	// case. Raised in review of #458.
	//
	// Nothing else changes: frozenHostFor(nil) is nil, and target(nil)
	// with a captor is the captor. TestADragDoesNotWalkTheTreeOnEveryMove
	// pins it by counting the walk, for a move and for a wheel.
	//
	// The COST that motivates it is still the move: ?1003h reports one
	// per cell crossed, where a wheel is one per notch.
	var under Component
	if m.captor == nil || (ev.Kind == input.MousePress && !m.held) || ev.Kind == input.MouseRelease {
		under = m.HitTest(ev.X, ev.Y)
	}
	hit := m.frozenHostFor(under, AllowPointer)
	hov := m.frozenHostFor(under, AllowHover)
	// Every kind carries a position, so every kind updates it — a drag
	// ghost raised inside a press handler must find the pointer already
	// where the press was, not one motion event later. MouseTarget
	// deliberately does not do this: it is a query, and a query moves
	// nothing.
	m.notePointer(ev.X, ev.Y)

	switch ev.Kind {
	case input.MousePress:
		// A press dismisses transient UI (tooltips) before it routes —
		// even while captured, and without consuming anything.
		m.interrupt()
		// Only a HELD capture survives a new press. An implicit one is
		// scoped to a single press-release gesture, so a fresh press ends
		// it and begins another — which is also the recovery path when a
		// release never arrives (a terminal that dropped the report, a
		// suspend mid-drag) rather than the pointer being stuck forever.
		if !m.held {
			m.captor = nil
			m.setHover(hov)
			if w := m.focusTargetFor(hit); w != nil {
				m.SetFocus(w)
			}
			m.captor = hit
		}
		return m.routeMouse(m.target(hit), ev)

	case input.MouseRelease:
		captor := m.captor
		handled := m.routeMouse(m.target(hit), ev)
		if m.within(captor, hit) {
			click := ev
			click.Kind, click.Count = input.MouseClick, m.clickCount(captor)
			if m.routeMouse(captor, click) {
				handled = true
			}
		}
		// A held capture outlives its release; an implicit one ends here,
		// and hover — frozen for the length of the gesture — catches up
		// with where the pointer actually is.
		if !m.held {
			m.captor = nil
			m.setHover(hov)
		}
		return handled

	case input.MouseMove:
		if m.captor == nil {
			m.setHover(hov)
		}
		target := m.target(hit)
		if m.tunnelMouse(target, ev) {
			return true
		}
		for n := target; n != nil; n = m.parent[n] {
			if h, ok := n.(MouseMoveHandler); ok && h.HandleMouseMove(ev) {
				return true
			}
		}
		return false

	default:
		return m.routeMouse(m.target(hit), ev)
	}
}

// MouseTarget reports the component DispatchMouse WOULD route ev to,
// without dispatching it and without touching hover, focus or capture.
//
// It exists because a caller that needs to decide something about an
// event before delivering it — a control-plane session checking that a
// guest's pointer stays inside its island — must ask about the
// EFFECTIVE target, and the effective target is not the hit. Two
// framework behaviours move it, and paraphrasing either one at the call
// site is how a check drifts from the routing it claims to model:
//
//   - Frozen retargets. `HitTest` answers with the component that paints
//     last under the cell, on purpose (see the comment there), but a
//     frozen subtree does not act, so dispatch routes to the frozen
//     HOST. A check on the raw hit would clear an event whose delivery
//     lands somewhere else entirely.
//   - Capture overrides. While the pointer is captured every event goes
//     to the captor regardless of where it points — which is what makes
//     a drag work outside the captor's bounds, and a check on the hit
//     alone would refuse exactly those events.
//
// The press asymmetry is the third thing, and it is the one worth
// spelling out: a fresh press DISCARDS an implicit capture (only a HELD
// one survives), so a press routes to the hit even when a stale implicit
// captor is still recorded. DispatchMouse gets that for free by setting
// m.captor before it calls target; a query made BEFORE dispatch has to
// say it.
//
// UI-goroutine only, like every other query on this type.
func (m *FocusManager) MouseTarget(ev input.MouseEvent) Component {
	// A WIDER SKIP THAN DISPATCH TAKES, in this function's own terms.
	// While the pointer is captured, target() answers with the captor
	// whatever the hit is, so the only kind whose ANSWER here depends on
	// the walk is the press that discards an implicit capture — the arm
	// below. Every other kind returns the captor without reading a hit.
	//
	// THE TWO CONDITIONS DO NOT SKIP THE SAME SET, and "the same skip …
	// discarded exactly as it is on the dispatch side" is what this said
	// — refuted by the paragraph that already stood three lines under
	// it. Read them side by side rather than from a sentence:
	//
	//	DispatchMouse walks when  m.captor == nil || (press && !m.held) || Kind == MouseRelease
	//	this returns early when   m.captor != nil && !(press && !m.held)
	//
	// Under a held capture that is THREE kinds walking nowhere on the
	// dispatch side — a move, a wheel, and a press arriving while the
	// capture is held — against FOUR here, the fourth being the release.
	//
	// The condition is deliberately NOT spelled the way dispatch's is,
	// and the release is the whole of the difference. A captured RELEASE
	// reads the hit there — m.within(captor, hit) decides whether a
	// click is synthesized — and reads nothing here, because a query
	// synthesizes nothing. One condition shared between the two would
	// make this function model a dispatch behaviour it does not have.
	// Raised in review of #458.
	//
	// Mirroring it is what keeps this function the thing its own doc
	// above calls it: "the query that models where an event would
	// actually route". It also matters where it is called from.
	// control/input.go's Service.mayPoint asks this per pointer event
	// for every guest, so a guest dragging inside an island paid the
	// whole-tree walk the local path had just stopped paying — the one
	// path #465 made dearest, on the one caller furthest from the
	// change. TestADragIsNotWalkedForByAQueryEither pins it.
	//
	// WHAT IT IS NOT is what makes docs/learn/concepts/input-routing.md's
	// rule — while the pointer is captured, only an unheld press and a
	// release hit-test at all — a statement about the framework rather
	// than about one function. That rule is DISPATCH's, and the page
	// states it as one: it is a clause of the hover bullet, and hover is
	// something only dispatch moves. This function is strictly stricter,
	// because the release it also skips is the one kind whose skip a
	// query can afford. A reader who takes the rule as framework-wide
	// budgets a walk per captured release in Service.mayPoint that never
	// happens, and a second caller needing the release hit reads the
	// page and gets the captor. Raised in review of #458.
	//
	// THE QUOTATION THAT WAS HERE NAMED ONE EVENT KIND, and the commit
	// that broadened the rule rewrote that bullet without rewriting this
	// quotation of it: `grep "performs no hit test at all"` over that
	// file matched nothing. A quoted string attributed to a named file
	// is a citation, and nothing in this repo checks prose quotations
	// ACROSS files — so it is paraphrased rather than re-quoted, which
	// is the form a rename or a rewording cannot silently falsify.
	// Raised in review of #458.
	if m.captor != nil && !(ev.Kind == input.MousePress && !m.held) {
		return m.captor
	}
	hit := m.frozenHostFor(m.HitTest(ev.X, ev.Y), AllowPointer)
	if ev.Kind == input.MousePress && !m.held {
		return hit
	}
	return m.target(hit)
}

// target is where an event routes: the captor while the pointer is
// captured, the hit otherwise.
//
// No Frozen check here. DispatchMouse retargets the hit ONCE, at the top,
// and everything downstream — including this — is already holding the
// effective hit. Doing it in both places is how the freeze tests came to
// pass with one of the two deleted.
func (m *FocusManager) target(hit Component) Component {
	if m.captor != nil {
		return m.captor
	}
	return hit
}

// MaxClickCount is the highest count a click sequence reports. Three:
// single, double, triple. A FOURTH rapid click starts a new sequence at
// 1 rather than reporting 4, for the reason the original two-click
// version gave for stopping at 2 — reporting a number nothing
// understands is worse than starting fresh — and because "select
// progressively more" has no fourth step to offer.
const MaxClickCount = 3

// clickCount advances the click sequence for w. A click elsewhere, or
// one that came too late, starts over; so does the click after the last
// one the sequence can express.
//
// Each click must land on the SAME component and inside
// DoubleClickInterval of the one before it — the interval is measured
// click-to-click, not from the start of the run, so a slow third click
// begins a new sequence rather than completing a triple. That is what
// makes the gesture a rhythm rather than a race against a deadline that
// started two clicks ago.
func (m *FocusManager) clickCount(w Component) int {
	now := m.now()
	if w == m.lastClick && m.clicks < MaxClickCount && now.Sub(m.lastClickAt) <= m.DoubleClickInterval {
		m.clicks++
	} else {
		m.clicks = 1
	}
	m.lastClick, m.lastClickAt = w, now
	return m.clicks
}

func (m *FocusManager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

// routeMouse is the tunnel-then-bubble pair every kind but motion uses.
func (m *FocusManager) routeMouse(target Component, ev input.MouseEvent) bool {
	return m.tunnelMouse(target, ev) || m.bubbleMouse(target, ev)
}

func (m *FocusManager) tunnelMouse(target Component, ev input.MouseEvent) bool {
	for d := m.depth(target); d >= 0; d-- {
		if h, ok := m.ancestor(target, d).(PreviewMouseHandler); ok && h.PreviewMouse(ev) {
			return true
		}
	}
	return false
}

func (m *FocusManager) bubbleMouse(target Component, ev input.MouseEvent) bool {
	for n := target; n != nil; n = m.parent[n] {
		if h, ok := n.(MouseHandler); ok && h.HandleMouse(ev) {
			return true
		}
	}
	return false
}

// focusTargetFor picks what a press on w should focus: w itself or the
// nearest focusable ancestor, and failing that the first focusable
// DESCENDANT. The descent is what makes clicking a pane's border or
// title focus the pane — the hit there is the Border, whose focusable
// content is below it in the tree, not above.
func (m *FocusManager) focusTargetFor(w Component) Component {
	for n := w; n != nil; n = m.parent[n] {
		if f, ok := n.(Focusable); ok && f.AcceptsFocus() {
			return n
		}
	}
	return firstFocusable(w, 0)
}

func firstFocusable(w Component, depth int) Component {
	if depth > MaxLayoutDepth {
		noteLayoutFaultAt("Focusable", w, depth)
		return nil
	}
	if w == nil {
		return nil
	}
	if l := LayoutOf(w); l != nil && l.Visibility == Collapsed {
		return nil
	}
	if f, ok := w.(Focusable); ok && f.AcceptsFocus() {
		return w
	}
	if c, ok := w.(Container); ok {
		for _, ch := range c.ChildComponents() {
			if hit := firstFocusable(ch, depth+1); hit != nil {
				return hit
			}
		}
	}
	return nil
}

// Hovered returns the component the pointer is currently over.
func (m *FocusManager) Hovered() Component { return m.hover }

// Pointer is the cell the pointer was last seen at, as a 1x1 rect, and
// whether one has ever been reported (false before the first mouse
// event, and forever in an app that never enabled the mouse).
//
// The CALL SITE decides what asking means, as everywhere else: read from
// inside an evaluation — a Render, a PointerFollower observer — it is a
// subscription, and the next motion that changes the cell schedules a
// frame. Read from Measure, Arrange or an event handler it is a plain
// question and records nothing, which is what lets AdornmentLayer.Arrange
// place a ghost against it every frame without ever creating a
// dependency on it.
//
// The rect is 1x1 rather than a bare X/Y so that placement policy is
// shared with anchored adornments: PlacePopup and every hand-written
// Place take a rect, so pointing at a cell and pointing at a component
// go through the same geometry.
func (m *FocusManager) Pointer() (Rect, bool) {
	m.pointerRev().Get()
	return Rect{X: m.ptrX, Y: m.ptrY, W: 1, H: 1}, m.ptrSeen
}

// pointerRev is the revision property, created on first use. A source
// property with no dependents is free to Set — invalidate() walks an
// empty dependent set — which is the whole zero-cost story: with nothing
// following the pointer, a motion event allocates nothing, dirties
// nothing, and schedules no frame.
func (m *FocusManager) pointerRev() *prop.Property[int] {
	if m.ptrRev == nil {
		m.ptrRev = prop.NewSource(0)
	}
	return m.ptrRev
}

// notePointer records where a pointer event landed. Guarded on the CELL
// because prop.Set does not compare values: an emulator may re-report
// the same cell (a press and its release, sub-cell motion under a pixel
// -reporting mode), and each of those would otherwise be a frame.
func (m *FocusManager) notePointer(x, y int) {
	if m.ptrSeen && m.ptrX == x && m.ptrY == y {
		return
	}
	m.ptrX, m.ptrY, m.ptrSeen = x, y, true
	m.pointerRev().Set(m.pointerRev().Get() + 1)
	m.inputStateChanged()
}

// setHover moves the hover flag to the nearest HoverTarget at or above
// the hit component, so hover composes: a Border can highlight while the
// pointer is over the Text inside it.
// A frozen subtree does not react to the pointer: the hover lands on the
// frozen host rather than the button underneath it. The retarget happens
// once, in DispatchMouse, so every caller here is already holding the
// effective hit.
//
// That is a decision with a named cost. Hover STYLING on a descendant is
// given up, and hover styling is the one animation-shaped thing this
// framework can do for free, since HoverState is an ordinary property and
// motion over time would need a clock (which is a Startable, which
// freezing stops). Wanting it back inside a design surface is an opt-in
// for whoever turns up with the case, not a default.
func (m *FocusManager) setHover(hit Component) {
	// HoverWatcher attachments update on the raw hit, before the
	// HoverTarget dedup below: the hit can cross from one watched host
	// to another without the nearest HoverTarget changing at all.
	m.updateWatchers(hit)
	var target Component
	for n := hit; n != nil; n = m.parent[n] {
		if _, ok := n.(HoverTarget); ok {
			target = n
			break
		}
	}
	if target == m.hover {
		return
	}
	if h, ok := m.hover.(HoverTarget); ok {
		h.SetHovered(false)
	}
	m.hover = target
	if h, ok := m.hover.(HoverTarget); ok {
		h.SetHovered(true)
	}
}

// updateWatchers turns per-event containment into enter/leave edges for
// HoverWatcher attachments. Exclusive like hover: among the watching
// hosts whose subtree contains the hit, only the INNERMOST is "entered",
// so nested tooltipped components never show two tips at once. A page
// with no watchers pays one length check.
func (m *FocusManager) updateWatchers(hit Component) {
	if len(m.watchers) == 0 {
		return
	}
	var in Component
	depth := -1
	if hit != nil {
		for _, hw := range m.watchers {
			if m.within(hw.host, hit) {
				if d := m.depth(hw.host); d > depth {
					in, depth = hw.host, d
				}
			}
		}
	}
	for _, hw := range m.watchers {
		over := in != nil && hw.host == in
		if over != hw.over {
			hw.over = over
			hw.w.PointerOver(over)
		}
	}
}

// interrupt notifies every HoverWatcher of input activity — a key or a
// press. Notification only: nothing is consumed, nothing re-routes.
func (m *FocusManager) interrupt() {
	for _, hw := range m.watchers {
		hw.w.Interrupted()
	}
}
