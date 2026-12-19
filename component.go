// Package gooey — POC of the retained visual tree / component model.
//
// The tree is retained: components are persistent objects with parents,
// children, and computed bounds. A frame is produced by the classic
// two-pass layout (Measure bottom-up, Arrange top-down) followed by a
// Render walk. Pixel content never enters the cell buffer — components
// record graphics.Placements on the Frame, and the flush composites the
// two planes (cells first, then pixel placements over them).
package gooey

import (
	"image"
	"io"

	"github.com/WonderForgeLabs/gooey/graphics"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

type Size struct{ W, H int }

type Rect struct{ X, Y, W, H int }

// Component is the component model. Everything in the tree implements it.
type Component interface {
	// Measure returns the size the component wants within avail.
	Measure(avail Size) Size
	// Arrange assigns final bounds (and arranges children).
	Arrange(bounds Rect)
	// Render paints THIS component only into the frame using the bounds
	// from Arrange; children are walked by the framework via Container.
	Render(f *Frame)
}

// Container is implemented by components with children. The framework —
// not the component — walks them, so the Composer can give every component
// its own paint node.
type Container interface{ ChildComponents() []Component }

// ChildSetter is the write half of Container: a container that can have
// one of its children REPLACED in place, at the same index
// ChildComponents reported it at.
//
// It exists because control.PatchMarkup has to put a rebuilt subtree back
// where the old one was, and until this interface that was a closed type
// switch over six concrete types in the control package. The cost of the
// switch was not that it was ugly — it was that it made "may a component
// sit between a container and a named element?" a question only the
// control package could answer, and its answer was no. Any container the
// framework did not ship, or an app's own wrapper, or a design surface's
// decorator around the selected element, broke patching for EVERYTHING
// inside it. apps/wysiwyg/decorate_probe_test.go measured that.
//
// The contract has one rule, and it is the rule the type switch used to
// get by construction:
//
//	The index passed to SetChild is an index into the slice
//	ChildComponents returned. A container whose ChildComponents BUILDS a
//	list — interleaving chrome, filtering by visibility, wrapping rows —
//	must not implement this interface, because its walk index is not an
//	address it can write back to.
//
// That is why this is opt-in rather than a method on Container. Refusing
// is a legitimate implementation: a container that does not implement
// ChildSetter simply cannot be patched through, which is exactly the
// behaviour every non-listed container had before, and the caller gets a
// load-time refusal naming the type rather than a silently misplaced
// child.
//
// SetChild reports whether the write happened. False means the index was
// out of range — the composition changed under the caller — and callers
// must treat it as a refusal rather than ignoring it.
type ChildSetter interface {
	Container
	SetChild(i int, w Component) bool
}

// Overlay is implemented by a component whose paint node belongs ABOVE
// the page rather than at its place in document order. Its subtree comes
// with it.
//
// Z-order is otherwise document order, and for everything that sits IN
// the layout that is the right rule — later siblings are in front,
// children are in front of their parents. An overlay is the case it
// cannot express: a dropdown, a tooltip, a toast is not at a position in
// the document, it is on top of it, and where its owner happens to be
// declared has nothing to do with what it must cover.
//
// THE OLD ANSWER WAS "DECLARE IT LAST", and it was never an answer. A
// popup surface is the last of its OWNER'S children, which buys being
// above the owner's other children and nothing else: Frame's z-ordered
// pass forces a repaint only of nodes LATER in c.nodes than a painter
// beneath them, so the surface stayed on top exactly while its owner was
// the last thing in the whole document. Put a component after the owner
// that overlaps the dropdown — a Gauge beside a MenuBar on a design
// canvas — and every frame in which that component repaints paints over
// the open popup, with nothing able to put it back, because forcing only
// ever runs forward. That is #430, and "the popup vanished" was the
// report.
//
// A MARKER, not a predicate, and the empty method is the point. Making
// it `Overlays() bool` would put the answer in a property somebody
// writes at runtime, and a paint node's position is structural — the
// framework would then need an observer to notice a flip and a re-sync
// to act on it, which is the machinery Frozen needs and earns. Nothing
// wants to become an overlay halfway through its life. A popup that is
// closed is arranged to a zero rect and skipped by the bounds check, so
// membership costs nothing while it is not showing.
//
// Overlays keep document order WITHIN A RANK. Between ranks the rank
// decides — see OverlayRanker, and #439 for why leaving the whole layer
// to document order did not survive contact with a second kind of
// overlay.
//
// Within one rank it is still a real limit: two overlapping popups paint
// in the order they were declared rather than the order they were
// opened. Nothing in the tree needs the other answer yet, and the
// machinery it would take — an open-order stack the Composer maintains —
// is worth writing when something does. A rank does not help there,
// because the two popups are the same KIND; that is exactly the
// distinction the rank draws and the one it does not.
//
// IT MOVES PAINT AND, SINCE #465, INPUT. FocusManager.HitTest asks
// overlayOf — this marker, plus OverlayRanker's rank — exactly as
// orderPaint does, so an overlay takes the press from wherever it is
// declared, and a nested one inherits its lifting root's answer on both
// planes.
//
// THIS PARAGRAPH SAID THE OPPOSITE, and it was true from #437 until
// #465: "FocusManager.HitTest walks document order and knows nothing
// about this marker, so a later sibling still takes a press even where
// an overlay paints above it… an overlay that does NOT take capture is
// responsible for its own routing." Paint got the freedom in #437 and
// input kept the old rule, so the two planes disagreed for every overlay
// without capture — silently, because under the retired "declare it
// last" rule the thing on top was also the thing the walk found first.
// The divergence arrived with the freedom, not with the layer.
//
// Popup is why it took so long to be noticed: it holds pointer capture
// for as long as it is open, which routes presses before the walk runs.
// That is still Popup's own mechanism rather than something this
// interface provides — it just no longer has to be.
//
// ONE RESIDUAL DIVERGENCE, and it is documented where the walk is
// (FocusManager.HitTest, mouse.go): the hit walk prunes on bounds at
// EVERY ancestor, where paint clips each node to its own rect. A surface
// arranged outside its owner's rectangle therefore paints and cannot be
// hit. Nothing shipped is in that position without also holding capture.
// Tracked as #482.
type Overlay interface{ OverlaysPage() }

// OverlayRanker is an Overlay that says where in the overlay layer it
// belongs. Higher is nearer the viewer; an Overlay that does not
// implement this is rank 0, which is the floor.
//
// A RANK BELOW OverlayRankPopup READS AS THE FLOOR. Returning a negative
// number does not buy a band under the popups — it is clamped, silently,
// and the component paints among them. This sentence is here rather than
// only on the unexported helper that does the clamping because the one
// reader who can trip it is an app author implementing this interface in
// their own package, and what they read is `go doc gooey.OverlayRanker`,
// which shows neither an unexported comment nor a spec. Why negative
// ranks were not simply defined is in
// docs/specs/2026-09-05-overlay-ranks.md. Raised in review of #456.
//
// WHY A RANK AND NOT DECLARATION ORDER. #437 lifted overlays into one
// layer and left order within it to the document, documenting that as a
// limit. It stopped being tenable the moment more than one KIND of
// overlay existed (#439): a dropdown, a toast and a tooltip are not
// peers whose stacking is a matter of taste, and declaration order makes
// the answer an ARBITRARY AUTHORING CHOICE. Whether a toast covers an
// open menu would depend on which of the two an app happened to type
// last — a decision nobody makes deliberately, with a silent wrong
// answer one way round: the notification simply does not appear, on
// exactly the frames somebody most wanted to read it.
//
// (An earlier draft of this paragraph argued from "the framework tells
// you to declare the MenuBar last", which was already false — #437's
// lift is global, so the bar's position stopped mattering for its own
// dropdown too. Found in review of #456. The conclusion is unchanged and
// does not need that premise: ordering by KIND beats ordering by typing
// position whether or not anyone was ever given the rule.)
//
// The three ranks the framework itself uses are OverlayRankPopup,
// OverlayRankToast and OverlayRankAdornment. They are spaced so an
// application can sit between them.
//
// A RANK IS A STATIC PROPERTY OF THE TYPE, and THE TWO PAINT PATHS
// SAMPLE IT AT DIFFERENT MOMENTS — which is the argument, not a
// footnote to it.
//
// Composer.orderPaint samples it on composition build and structural
// re-sync, NOT per frame. gooey.Compose samples it per CALL, through
// collectPaint → overlayOf. So a component whose OverlayRank() varied
// would be stale on the retained path and live on the one-shot path,
// and the two paths would then DISAGREE ABOUT Z-ORDER — the exact
// property TestBothPaintPathsAgreeOnRanks and Compose's own "IT PAINTS
// IN THE SAME Z-ORDER Composer does" paragraph exist to hold. Nothing
// in the suite could see it: every fixture returns a constant set at
// construction, which is what the rule asks for.
//
// The earlier version of this paragraph named only orderPaint, and the
// failure it described — restacking on some unrelated later re-sync, or
// never — is the milder half. Raised in review of #456.
//
// That is the same reason Overlay is a marker rather than a bool: a
// value that can change needs the observer-and-re-sync machinery Frozen
// has, and a method returning an int reads as dynamic in a way an empty
// marker never does. Return a constant.
//
// AND THE TWO PLANES NOW READ IT DIFFERENTLY, which is the sharper cost
// and was not here. Paint SAMPLES the rank at re-sync; hitTest reads it
// LIVE, through overlayOf, on every UNCAPTURED motion event — and on
// unheld presses and releases, which are not motion events at all,
// while a captured move reads it on none (#465). So a
// non-constant rank no longer merely restacks late — on the frame the
// value changes, paint answers with the old rank and input with the new
// one, and the planes disagree about which overlay is on top. That is
// the exact divergence the ranking work exists to remove, reachable
// only through this contract. Raised in review of #458.
//
// EQUAL RANKS STILL KEEP DOCUMENT ORDER. Two popups paint in the order
// they were declared rather than the order they were opened; the rank
// orders KINDS, and #437's limit survives untouched within each one.
// appendByRank is a bucket pass rather than a sort so that this
// is structural rather than a claim the suite has to check.
type OverlayRanker interface {
	Overlay
	OverlayRank() int
}

// The framework's own overlay ranks, from the page upward. Spaced by ten
// so an app can put something between two of them without patching this
// file — a rank is an int, not an enum, and nothing here is exhaustive.
//
// The ORDER is the user-facing claim, and it is the one the docs have
// always made: a popup covers the page, a toast covers the popup, a
// tooltip covers the toast. Read it as "a notification is never hidden
// by a menu", which is the failure #439 reported.
const (
	// OverlayRankPopup is the floor, and deliberately 0 — every Overlay
	// written before ranks existed lands here, which is where popup
	// surfaces already were.
	OverlayRankPopup = 0
	// OverlayRankToast is above popups: a notification the user did not
	// ask for and cannot re-request must not be hidden by a menu they
	// opened, because nothing tells them it happened.
	OverlayRankToast = 10
	// OverlayRankAdornment is the top: a tooltip or a validation marker
	// describes something already on screen, so it is only ever useful
	// above whatever it is describing.
	OverlayRankAdornment = 20
)

// overlayRank is the component's declared rank, or the floor.
func overlayRank(w Component) int {
	if r, ok := w.(OverlayRanker); ok {
		// CLAMPED, because three doc comments, a spec heading and a test
		// message all called OverlayRankPopup "the floor" while
		// appendByRank compared plain ints — so `OverlayRank() int {
		// return -1 }` sorted below every popup with nothing red
		// anywhere. An ordering claim living only in prose is the exact
		// defect this change exists to remove, and it was in this
		// change. Raised in review of #456.
		//
		// CLAMPING RATHER THAN DEFINING NEGATIVE RANKS, and the choice
		// is deliberate. A negative rank is a plausible way to spell a
		// modal scrim that sits under popups and over the page — but
		// nothing in the tree wants one, and inventing the semantics
		// from a hypothetical is how a rule acquires a case nobody can
		// test. An app that needs a below-popup band can have it the
		// day something does; until then the floor is the floor, and
		// TestANegativeRankLandsOnTheFloor is what keeps this comment
		// from becoming prose again.
		if n := r.OverlayRank(); n > OverlayRankPopup {
			return n
		}
		return OverlayRankPopup
	}
	return OverlayRankPopup
}

// overlayOf is THE overlay-layer rule, and it is one function because
// there are TWO PAINT PATHS. Composer.orderPaint asks it per paint node
// and gooey.Compose's collectPaint asks it per component; #438 was those
// two disagreeing, because only the first had ever implemented it.
//
// The issue proposed either implementing the lift in the one-shot path
// or documenting that it does not have one, and named the cost of the
// first: a second copy of the rule, which the next change to that rule
// has to find. Extracting it retires that objection instead of paying
// it — and #439 added ranks days later, which is precisely the change
// that would have had to find both copies.
//
// MEMBERSHIP IS INHERITED, and the rank belongs to the lifting ROOT.
// An overlay that is a container would otherwise leave its children in
// the ordinary layer, painting them under the very surface they belong
// to; and a nested Overlay answering for itself could sort out of its
// parent's run, letting a parent that covers its bounds erase the child
// it lifted. Both are why the parent's answer is consulted first.
func overlayOf(w Component, parentOverlay bool, parentRank int) (overlay bool, rank int) {
	if parentOverlay {
		return true, parentRank
	}
	if _, isOverlay := w.(Overlay); isOverlay {
		return true, overlayRank(w)
	}
	return false, 0
}

// HasBackground is implemented by containers that declare a background
// fill. The fill itself is the framework's job — the Composer (and the
// one-shot Compose) paints the container's bounds with the color before
// the container's chrome and its children go down — so a container
// declares the surface and still paints only its own chrome.
//
// A nil handle means the container has no background and stays on the
// cheap chrome-only damage path. A non-nil handle whose color is unset
// still fills — with the nearest ancestor's background — so clearing a
// background at runtime erases the old fill instead of leaving it
// stranded. Either way, a container with a background handle overpaints
// its subtree when it repaints, and the Composer's z-ordered pass
// repaints the subtree above it in the same frame.
type HasBackground interface {
	BackgroundProperty() *prop.Property[render.Color]
}

// Frozen is implemented by a component whose subtree renders but does not
// act. The picture is live; the behaviour is not.
//
// Descendants lay out, paint, and keep their own paint nodes — damage
// granularity is untouched — and they are simply never the target of
// anything. Keys, scoped KeyBindings, mnemonics, clicks, drags, the
// wheel, hover watchers and focus all stop at the frozen component, and
// nothing Startable below it is started.
//
// THIS BOOL IS NOW A PROJECTION, not the framework's primary question.
// "Renders but does not act" is all-or-nothing, and a design surface
// needs "frozen except X" — so the framework asks FrozenAllows for an
// Allow SET, and an implementer of this interface alone answers the two
// endpoints of that lattice: AllowNone for true, AllowAll for false. Every
// existing implementation keeps working unchanged, and the sentence below
// about the observer applies verbatim to whichever method the component
// implements.
//
// The motivating case is a UI builder's design surface: click a button
// and it sits there like a picture. A read-only preview and a disabled
// subtree are the same shape.
//
// Two things are deliberately NOT frozen, because freezing them would
// freeze the picture rather than the behaviour. Validators are computeds
// that evaluate during paint, and their evaluation is what puts a
// validation marker on screen — so a validator with a side effect gets
// that side effect anyway, and nothing here can prevent it. And a style
// that reads HoverState still repaints, because hover is an ordinary
// property; what is lost is only motion over time, which in this
// framework needs a clock, and a clock is a Startable.
//
// The component itself is not frozen — its subtree is. A frozen host is
// still focusable, still receives the events its subtree would have, and
// its own attachments still run. That is what makes it the place a design
// surface puts its own gestures.
//
// FLIPPING IT IS A STRUCTURAL CHANGE, and the framework makes that happen
// rather than asking the host to. Composer.armFrozen gives every
// implementer an observer whose evaluation CALLS this method, so any
// property read inside it is subscribed by the ordinary call-site rule; a
// Set on that property schedules a frame, Frame's sweep compares the new
// answer against the last one, and a real flip raises the same structDirty
// a Dynamic container raises. The re-sync that follows runs in the SAME
// frame, before anything paints: walkNodes re-derives the Startable set
// through frozenAncestor, FocusManager.Resync re-derives the focus order,
// the scoped bindings, the mnemonics and the hover watchers, and
// FocusManager.evictFrozen retargets a hover and drops a capture that is
// now inside the picture. So pressing the key that turns design mode on
// leaves nothing in the subtree reachable by the very next event.
//
// Freezing costs no repaint of its own. It changes what the tree MEANS,
// not what it looks like, so the only components that repaint for a flip
// are the ones that read the same property while painting (a mode
// indicator) plus the two involved if focus had to leave the subtree.
//
// THE LIMIT, and it is the same limit every derived value in this
// framework has: the observer subscribes to what Frozen() READS. An
// implementation over plain Go state — a bare bool field written by a
// handler — records no dependency, so nothing notices when it changes and
// the old sampled behaviour is what you get. Read a property, or call
// Composer.InvalidateStructure by hand.
type Frozen interface{ Frozen() bool }

// FrozenAllows is Frozen's widened form: instead of "does the subtree
// act", it answers "WHAT still acts" — see Allow.
//
// It embeds Frozen rather than replacing it, so the two answers cannot
// disagree: an implementer states its base case with Frozen() and its
// exceptions with FrozenAllow(), and frozenAllow below is the one place
// that combines them.
//
// Both methods are called from inside Composer.armFrozen's computed, so
// the subscription rule that made a bool Frozen() observable applies to
// the allow set with nothing added: whatever FrozenAllow() reads to
// decide becomes a dependency of the observer, and a Set on it schedules
// a frame whose sweep sees the new SET and re-syncs on any change — not
// only on the true/false flip.
type FrozenAllows interface {
	Frozen
	// FrozenAllow is consulted only when Frozen() is true; a component
	// that is not frozen already allows everything.
	FrozenAllow() Allow
}

// frozenAllow is what w permits inside its subtree: AllowAll for anything
// that does not freeze, and otherwise the host's own set.
//
// BOTH READS ARE HOISTED, unconditionally, above the decision. That is
// not style: this function runs inside armFrozen's computed, so a Get
// behind an early return drops out of the dependency set on the frames
// where it does not execute (see prop's recordRead, and CLAUDE.md's
// "Dependencies are recorded by the Get that actually runs"). Reading
// FrozenAllow() only when Frozen() came back true would leave the
// observer deaf to a change in the allow set on exactly the frames where
// the answer is about to start mattering.
func frozenAllow(w Component) Allow {
	if fa, ok := w.(FrozenAllows); ok {
		allowed := fa.FrozenAllow()
		frozen := fa.Frozen()
		if !frozen {
			return AllowAll
		}
		return allowed
	}
	if f, ok := w.(Frozen); ok && f.Frozen() {
		return AllowNone
	}
	return AllowAll
}

// Decorator is implemented by components whose Render owns no cells of
// its own but re-styles cells that earlier siblings painted (ItemsView's
// row highlight). It must be re-applied after an underlying repaint.
type Decorator interface{ DecoratesCells() }

// CellPassthrough is implemented by transparent containers whose Render
// neither owns nor re-styles cells. Their paint nodes never need to be
// restored when an overlay leaves a region.
//
// The claim is about the TYPE's Render; the Composer still checks the
// INSTANCE, because a container that declares a Background is filled by
// the framework and owns its bounds however empty its Render is. A
// Canvas implements this and is a passthrough only while it has no
// colour — see cellPassthrough in composer.go.
type CellPassthrough interface{ PassesCellsThrough() }

// backgroundProp returns w's declared background handle, or nil when w
// declares none.
func backgroundProp(w Component) *prop.Property[render.Color] {
	if hb, ok := w.(HasBackground); ok {
		return hb.BackgroundProperty()
	}
	return nil
}

// Frame is one composed frame: the cell plane plus deferred pixel
// placements. Graphics is nil when the terminal has no pixel protocol —
// components with pixel content must then degrade into cells (halfblock).
//
// Caps is the terminal's detected capability set, carried on the frame
// so a component can adapt AT RENDER TIME: the color depth it will
// actually be shown in, which graphics protocol (if any) is available,
// and the pixel size of a cell. This is the mechanism behind
// "a different experience per rendering engine" — the component asks the
// frame what it is painting onto. It is a plain field, not a property:
// capabilities are fixed for the life of a session, so making them
// observable would buy nothing and cost every component a dependency edge.
type Frame struct {
	Cells        *render.Buffer
	Graphics     graphics.Encoder
	CellW, CellH int
	Caps         term.Caps

	placements []graphics.Placement
	// sink is installed by the Composer around each paint node, so a
	// placement recorded during Render is filed under the component that
	// recorded it. See Place.
	sink func(graphics.Placement)
	// fault is whatever layout breach this frame's own compose hit, set
	// by Compose. Nil on a Composer-built frame, which carries its fault
	// on the Composer instead. See Frame.LayoutFault.
	fault *LayoutFault
}

// Depth is the color depth this frame will be flushed at.
func (f *Frame) Depth() render.ColorDepth { return f.Caps.Color }

// Place records pixel content to be composited over the cells. It is the
// pixel-plane counterpart of writing to f.Cells, and a component with an
// image calls it from Render exactly where a text component would write
// runes.
//
// It is a method rather than an appendable field because a placement has
// an OWNER. Under the Composer only dirty components re-render, so a
// placement list rebuilt from scratch each frame would lose the images of
// every component that did not repaint. Routing through here files each
// placement under the paint node that was executing, which is what lets
// the flush say "this component's images changed" and leave the rest
// alone — the same per-component damage rule the cell plane follows.
func (f *Frame) Place(p graphics.Placement) {
	// CLIPPED AGAINST THE SAME RECT AS THE CELLS (#357). A clip that
	// bounded text and not pictures would be worse than none, because it
	// would look like it works right up until a component with an image
	// overflows — and a sixel or kitty image is composited by the
	// terminal, so no cell-plane check can catch it.
	p, ok := clipPlacement(p, f.Cells.ClipRect())
	if !ok {
		return
	}
	if f.sink != nil {
		f.sink(p)
		return
	}
	f.placements = append(f.placements, p)
}

// clipPlacement trims a placement to the visible cells and crops its
// image to match, reporting false when nothing of it survives.
//
// Cropping rather than dropping a partly-visible image is what makes a
// viewport possible at all: a row scrolling off the top of a pane should
// lose its top half, not vanish. The image was rasterized for exactly
// Cols x Rows cells, so cells map to pixels by a plain ratio.
//
// An image that cannot be cropped is DROPPED rather than placed whole.
// Losing a picture is visible and local; letting it composite over a
// neighbour is the silent corruption this is here to prevent.
func clipPlacement(p graphics.Placement, clip render.Rect) (graphics.Placement, bool) {
	x0, y0 := max(p.Col, clip.X), max(p.Row, clip.Y)
	x1, y1 := min(p.Col+p.Cols, clip.X+clip.W), min(p.Row+p.Rows, clip.Y+clip.H)
	if x0 >= x1 || y0 >= y1 {
		return p, false
	}
	if x0 == p.Col && y0 == p.Row && x1 == p.Col+p.Cols && y1 == p.Row+p.Rows {
		return p, true // wholly inside: the common case, untouched
	}
	sub, ok := p.Img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok || p.Cols <= 0 || p.Rows <= 0 {
		return p, false
	}
	b := p.Img.Bounds()
	pxW, pxH := b.Dx(), b.Dy()
	crop := image.Rect(
		b.Min.X+(x0-p.Col)*pxW/p.Cols, b.Min.Y+(y0-p.Row)*pxH/p.Rows,
		b.Min.X+(x1-p.Col)*pxW/p.Cols, b.Min.Y+(y1-p.Row)*pxH/p.Rows,
	)
	p.Img = sub.SubImage(crop.Intersect(b))
	p.Col, p.Row, p.Cols, p.Rows = x0, y0, x1-x0, y1-y0
	return p, true
}

// Placements is this frame's pixel plane in paint order.
func (f *Frame) Placements() []graphics.Placement { return f.placements }

// LayoutFault reports a breach seen while composing THIS frame, or nil.
// It is the one-shot path's equivalent of Composer.LayoutFault: without
// it Compose had nowhere to put a fault, which is why it used to leave
// one in the package global for somebody else to find.
//
// Non-nil means some subtree was too deep to walk and was left unlaid.
// The frame is still valid, just missing that part.
func (f *Frame) LayoutFault() *LayoutFault { return f.fault }

// Compose lays out root into a fresh frame sized to caps — the one-shot
// path (full repaint). The damage-tracked path is Composer.
//
// IT PAINTS IN THE SAME Z-ORDER Composer does, and that sentence is the
// point rather than a pleasantry. "The one-shot path (full repaint)" is
// all this used to say, which reads as the same picture and was not:
// renderTree walked document order and never consulted Overlay, so #430
// reproduced here verbatim long after Composer was fixed — on the path
// that cmd/pixels, cmd/typeahead --dump and the test helpers across
// components/, markup/ and the root all use. A fixture asserted through
// it would have looked green while encoding the bug. Both paths now
// order through the one overlayOf rule (#438) and through the one
// appendByRank bucket pass, and TestBothPaintPathsAgree compares them
// rather than pinning each to a string, so they cannot drift together
// either.
//
// Z-ORDER, THOUGH, AND NOT THE PICTURE — the claim above is scoped on
// purpose, because two things this path does NOT do are easy to assume
// from a wider one:
//
//   - Composer brackets every Render with Cells.Clip(bounds)
//     (#357/#409); paintOne does not clip at all, so a component that
//     overruns its rect reaches a neighbour's cells here and is cut off
//     there.
//   - `covered` and everything downstream of it — restoreUnder, the
//     forced repaint of a filled container's subtree — is damage
//     bookkeeping, and a one-shot compose has no damage.
//
// THE PRE-CLEAR RULES THEMSELVES ARE MIRRORED, which this comment
// denied. It said they "have no counterpart here" while paintOne was
// already clearing leaves — the same round added the clear and left the
// sentence — and then the two remaining arms were built FROM the
// sentence, so a container whose background had been cleared painted
// nothing and a hidden container left its bounds alone. A doc that is
// wrong about its own function is worse than one that is silent: this
// one was read as a specification. All three arms are paintOne's now,
// spelled in the same order as composer.go's chain, and
// TestBothPaintPathsFillAContainerWhoseBackgroundIsCleared and
// TestBothPaintPathsBlankAHiddenContainersBounds compare them against
// Composer rather than against this paragraph.
//
// TestBothPaintPathsAgree compares two whole rendered rows, so it can
// see ANY picture difference and not only z-order — the wording this
// paragraph carried until review of #457, eight lines under an argument
// that a doc wrong about its own function is worse than a silent one.
//
// What no test in the suite pins is the Cells.Clip divergence, because
// every fixture fills exactly its own rect; a Render that overran b.W
// would split the paths immediately. Tracked as #493.
// Narrowed in review of #457, corrected in the round after.
//
// It BRACKETS the pass with TakeLayoutFault, and both halves are load
// bearing because layoutFault is package-level state.
//
// Taking on the way IN discards anything an earlier pass left behind, so
// the fault this Frame reports is this compose's own rather than one
// inherited from a tree it never saw.
//
// Taking on the way OUT is what stops the leak in the other direction.
// Measure, Arrange and renderTree can each record a fault; before this,
// none of them was drained here, so a cyclic tree composed once left the
// fault sitting in the global — and the next Composer picked it up at
// CONSTRUCTION (composer.go, where the same Take runs so a cycle is
// readable before the first frame). A clean tree then reported a fault
// naming a component from an unrelated one.
func Compose(root Component, caps term.Caps, enc graphics.Encoder) *Frame {
	TakeLayoutFault()
	f := &Frame{
		Cells:    render.NewBuffer(caps.Cols, caps.Rows),
		Graphics: enc,
		CellW:    caps.CellW,
		CellH:    caps.CellH,
		Caps:     caps,
	}
	root.Measure(Size{caps.Cols, caps.Rows})
	root.Arrange(Rect{0, 0, caps.Cols, caps.Rows})
	renderTree(root, f, 0)
	f.fault = TakeLayoutFault()
	return f
}

// renderTree paints the tree in Z-ORDER, which is document order with
// every Overlay subtree lifted to the end and ranked — the same answer
// Composer.paint carries, through the same overlayOf rule.
//
// COLLECT THEN PAINT, rather than painting during the walk, because a
// lifted subtree cannot be painted at the moment it is reached: its
// position depends on nodes the walk has not seen yet. That is the same
// reason Composer keeps c.nodes (structure) apart from c.paint (order).
// A tree with no Overlay in it collects one slice, buckets nothing, and
// paints in exactly the order it always did.
func renderTree(w Component, f *Frame, depth int) {
	var ordinary, lifted []paintItem
	collectPaint(w, depth, false, 0, render.Style{}, &ordinary, &lifted)
	// THE SAME BUCKET PASS THE RETAINED PATH USES, not a sort. Equal
	// ranks keep document order because they are appended in encounter
	// order — a consequence of the construction rather than a claim about
	// sort.SliceStable, which no mutation of this repo could falsify.
	// Ordering is shared for the same reason membership-and-rank is:
	// two implementations is the second copy the next change has to
	// find. Raised in review of #457.
	//
	// No reuse across calls here — Compose is one-shot by definition, so
	// the buckets are a local that dies with the frame.
	//
	// A SEPARATE DESTINATION, not lifted[:0]. Writing the result back
	// over its own input happens to be safe — every item is copied into
	// a bucket before the append loop starts — but appendByRank has
	// already shipped one aliasing bug (its own comment records it), and
	// Compose is one-shot, so a slice is the honest price for not being
	// clever twice in the same function.
	var buckets []rankBucket[paintItem]
	ordered := appendByRank(make([]paintItem, 0, len(lifted)), lifted,
		func(it paintItem) int { return it.rank }, &buckets)
	for _, it := range ordinary {
		paintOne(it.w, it.clear, f)
	}
	for _, it := range ordered {
		paintOne(it.w, it.clear, f)
	}
}

// paintItem is one component in paint order. rank is meaningless outside
// the lifted slice, where it is the subtree root's.
type paintItem struct {
	w    Component
	rank int
	// clear is the nearest paintable ancestor's declared background —
	// what this component pre-clears to if it is a leaf. It is the
	// one-shot equivalent of Composer.clearStyle, computed on the way
	// DOWN because Compose has no paint nodes to walk back up through.
	clear render.Style
}

// collectPaint walks the tree in depth-first pre-order and partitions it
// into the two layers, carrying the depth cap renderTree has always
// applied.
//
// AND NOT A Collapsed PRUNE, which this walk carried until review of
// #457 measured what it cost. Composer has no such prune — every
// component gets a paint node and only the Render inside it is gated —
// so the prune was the two paths' last picture difference.
//
// BELOW THE ROOT IT BOUGHT NOTHING, with one exception named below.
// ArrangeChild zeroes a Collapsed child's rect, and a zero rect makes
// every fill in paintOne a no-op and leaves a Render nothing to write;
// the subtree beneath it is arranged from that zero rect and is equally
// empty. The prune was a second belt on a rule the rects already
// enforce.
//
// THE EXCEPTION IS A Render THAT IGNORES ITS RECT, and it widens #493
// rather than adding a new difference. paintOne does not clip and
// Composer brackets every Render with Cells.Clip(bounds), so a component
// writing outside its own rect already splits the two paths anywhere in
// the tree. What the prune did was mask that ONE region of the input
// space: beneath a Collapsed container the one-shot walk never reached
// the overrunning Render at all, so the paths agreed there by not
// painting rather than by clipping. Removing it makes that region
// reachable like every other.
//
// It is not re-added for that, because the prune bought the agreement at
// the cost of the root divergence measured above — a blank frame against
// a painted one, reachable from any fixture — and #493 is the defect
// that actually needs closing. Raised in review of #456.
//
// AT THE ROOT IT DIVERGED, because Compose and Composer both call
// root.Arrange directly and bypass the ArrangeChild sandwich, so a
// collapsed root keeps full-screen bounds and its children keep theirs.
// Measured on a root with one child:
//
//	root Visible:    Compose="cccccccc"  Composer="cccccccc"  agree
//	root Hidden:     Compose="cccccccc"  Composer="cccccccc"  agree
//	root Collapsed:  Compose="        "  Composer="cccccccc"  DISAGREE
//
// A blank frame against a painted one, reachable from any fixture that
// composes a control the test marked Collapsed.
//
// THE Hidden ROW IS WHY THE PRUNE GOES rather than Composer gaining one.
// Neither path honours a visibility on the ROOT — a root gets no
// sandwich, so Hidden does not hide its children either — and Collapsed
// was the single exception to that. Removing the prune makes the two
// visibilities agree with each other as well as the two paths, and
// changes nothing on the retained path, which never had it.
// TestBothPaintPathsAgreeOnAVisibleHiddenOrCollapsedRoot pins all six
// cells.
func collectPaint(w Component, depth int, parentOverlay bool, parentRank int, parentClear render.Style, ordinary, lifted *[]paintItem) {
	if depth > MaxLayoutDepth {
		noteLayoutFaultAt("Render", w, depth)
		return
	}
	overlay, rank := overlayOf(w, parentOverlay, parentRank)
	// EVERY component becomes an item, hidden ones included, because
	// Composer gives every component a paint node and gates only the
	// Render inside it. Collecting only the paintable ones dropped the
	// hidden-container arm of the pre-clear chain entirely: a hidden
	// container must BLANK its bounds, which is a thing to paint, and a
	// path that never reaches paintOne cannot do it. paintOne asks
	// paintable() again for the Render.
	// Raised in review of #457.
	it := paintItem{w: w, rank: rank, clear: parentClear}
	if overlay {
		*lifted = append(*lifted, it)
	} else {
		*ordinary = append(*ordinary, it)
	}
	// What THIS node's children clear to. Same rule as
	// Composer.clearStyle walking up: the nearest PAINTABLE ancestor with
	// a background whose colour is Set. A hidden panel's background is
	// not on screen, so it does not count — matching clearStyle's
	// `if !paintable(p.w) { continue }`.
	childClear := parentClear
	if paintable(w) {
		if bp := backgroundProp(w); bp != nil {
			if col := bp.Get(); col.Set {
				childClear = render.Style{Bg: col}
			}
		}
	}
	if c, ok := w.(Container); ok {
		for _, ch := range c.ChildComponents() {
			collectPaint(ch, depth+1, overlay, rank, childClear, ordinary, lifted)
		}
	}
}

// paintOne is the per-component half renderTree used to do inline, and
// it is ONE if/else chain deliberately spelled in composer.go's order:
// leaf, hidden container, declared background, then the component's own
// Render. Reading the two side by side is the only check there is that
// they still say the same thing, so the shape is part of the code.
//
// LEAVES PRE-CLEAR, which they did not until #457's review. Composer
// clears every leaf's rect to the nearest ancestor's background
// (composer.go, via clearStyle) and components.Popup's own doc cites that
// as where popupSurface's opacity comes from: it writes a border and a
// title and leaves the middle to the clear. Without it here, a lifted
// popup rendered SEE-THROUGH under Compose while occluding under
// Composer — measured on an overlay leaf that writes two runes of a
// twelve-column rect:
//
//	gooey.Compose   "XX@@@@@@@@@@"
//	Composer.Frame  "XX          "
//
// which is position without occlusion, and exactly the kind of silent
// divergence between the two paths that #438 was filed about.
//
// A CHROME-ONLY container is excluded for the reason Composer excludes
// it: its bounds enclose children, so clearing would wipe siblings that
// have already painted. A container states its opacity by declaring a
// Background instead — and the arms either side of that are the two this
// function was missing until the round after, both for the same reason.
// Compose's doc said the pre-clear rules "have no counterpart here"
// while the leaf clear above was already in it, and the missing arms
// were written to match the sentence rather than composer.go:
//
//   - a declared background whose colour is UNSET still fills, with the
//     ancestor's background. That is HasBackground's own documented
//     contract, and without it a container that cleared its background
//     at runtime painted nothing at all here;
//   - a HIDDEN container blanks its bounds, as Composer.build's does.
//     That fill also erases an earlier overlapping sibling, a known
//     defect tracked as #591 (a hidden leaf has had no fill since
//     #508). This arm was not merely unwritten but unWRITABLE: collectPaint gated
//     COLLECTION on paintable(w), so the component never reached this
//     function. It gates Render, now, which is where Composer has always
//     had it.
//
// Neither is observable on a blank buffer, which is what a one-shot
// compose starts from — an overlapping earlier sibling is what makes
// "fill with the ancestor's background" and "do nothing" different
// answers, and it is what both fixtures put underneath.
func paintOne(w Component, clear render.Style, f *Frame) {
	if b, ok := w.(Bounded); ok {
		r := b.Bounds()
		switch {
		case !isContainer(w):
			// A hidden leaf clears nothing, as in Composer.build (#508):
			// it renders no content, so a clear would only erase what an
			// earlier sibling painted beneath it.
			if paintable(w) {
				fillRect(f.Cells, r, clear)
			}
		case !paintable(w):
			// A hidden container fills its bounds, as in
			// Composer.build. The fill erases an earlier overlapping
			// sibling: a known defect, tracked as #591.
			fillRect(f.Cells, r, clear)
		default:
			if bp := backgroundProp(w); bp != nil {
				// An UNSET colour still fills, with the ancestor's
				// background — the half this had missing. See
				// HasBackground's own doc: that is what makes clearing a
				// background at runtime erase the old fill.
				if col := bp.Get(); col.Set {
					fillRect(f.Cells, r, render.Style{Bg: col})
				} else {
					fillRect(f.Cells, r, clear)
				}
			}
			// A chrome-only container fills nothing, because its bounds
			// enclose its children's cells.
		}
	}
	if paintable(w) {
		w.Render(f)
	}
}

// isContainer is the one spelling of the question paintOne and
// Composer.build's pre-clear chain both open with. A bare type assertion
// reads the same and is no longer; naming it is what makes the two
// chains GREPPABLE as one rule, which is the same argument that put
// overlayOf and appendByRank in one place rather than two.
//
// collectPaint does NOT use it, and that is not an oversight — it needs
// the Container VALUE to walk ChildComponents, not the yes/no.
func isContainer(w Component) bool { _, ok := w.(Container); return ok }

// Flush writes the frame: cell plane first, then pixel placements. The
// whole sequence is one synchronized update — cells and the images that
// sit on top of them are a single frame, so the terminal must not
// present the gap between them.
func (f *Frame) Flush(w io.Writer) error {
	if _, err := io.WriteString(w, render.BeginSync); err != nil {
		return err
	}
	defer io.WriteString(w, render.EndSync)
	if err := render.FlushCells(w, f.Cells, f.Caps.Color, false); err != nil {
		return err
	}
	for _, p := range f.placements {
		// Position cursor at the placement cell (1-based), emit protocol bytes.
		var out []byte
		out = append(out, []byte(cursorTo(p.Col, p.Row))...)
		if err := f.Graphics.Encode(&out, p.Img, p.Cols, p.Rows, f.CellW, f.CellH); err != nil {
			return err
		}
		if _, err := w.Write(out); err != nil {
			return err
		}
	}
	return nil
}

func cursorTo(col, row int) string {
	return "\x1b[" + itoa(row+1) + ";" + itoa(col+1) + "H"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
