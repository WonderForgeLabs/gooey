package gooey

import (
	"io"

	"github.com/WonderForgeLabs/gooey/graphics"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// Composer is the retained, damage-tracked render path. Each component's
// paint is its own graph node: evaluating it runs Component.Render, so the
// properties a component reads while painting become its dependencies
// automatically — "AffectsRender" metadata is discovered, not declared.
// A property change dirties exactly the components that read it; Frame()
// re-paints only those into the persistent buffer.
//
// Layout (Measure/Arrange) runs unconditionally every frame — cheap at
// terminal scale, and it runs outside any evaluation context so layout
// reads record nothing. A component whose bounds changed is force-dirtied
// via its rev source and its old region cleared.
//
// The tree is mostly static: a Composer is rebuilt when the whole tree is
// replaced (hot reload). A container that changes its own child set
// implements Dynamic (dynamic.go) and the composition re-syncs its paint
// nodes and input tree in place, keeping the nodes of everything that
// stayed.
//
// Both planes are damage-tracked. Cells go out through a render.Flusher,
// which sends only the spans where this frame's buffer differs from the
// one the terminal is showing; pixel placements are stored per paint node
// and diffed the same way (placements.go).
//
// Z-order is document order IN TWO LAYERS. c.paint is the tree in
// depth-first pre-order — so children paint after (above) their parents
// and later siblings after earlier ones — with every Overlay subtree
// lifted to the end, because a dropdown or a toast is not at a position
// in the document, it is on top of it (orderPaint, and the Overlay
// interface for why that had to stop being "declare it last").
//
// WITHIN that second layer, document order is not the rule either: an
// OverlayRanker's rank orders it — popups, then toasts, then adornments
// — and equal ranks keep the order the walk met them in. appendByRank is
// the whole of it, and it is a bucket pass rather than a sort so that
// "equal ranks keep document order" is structural instead of being a
// comment the suite cannot check (review of #456).
//
// The paint loop keeps that order honest under partial
// repaints: when a node paints, every LATER node whose bounds intersect
// the painted rect is forced to repaint in the same frame — it was (or may
// have been) painted over, and it is above, so it must go down again on
// top. Three exemptions keep the damage counts tight: a chrome-only
// container never forces its own descendants (its chrome never covers
// their cells — that contract is why containers may skip pre-clearing),
// a hidden node writes no cells and so forces nothing (#508, #591),
// and cell-less overlays are never forced from below. A LiveDecorator is
// re-applied after an underlying repaint; a CellPassthrough is not — and
// "cell-less" is asked of the instance, since a container carrying a
// declared Background is filled by the framework and owns its bounds.
// This is what makes container backgrounds and overlapping Canvas
// children repaint correctly.
//
// The forward pass has a reverse half, restoreUnder: when a rect LEAVES
// the screen (a component turned non-visible, departed in a re-sync, or
// moved), everything that sat beneath it is force-dirtied from the
// sweeps, before the paint loop — a dismissed overlay's vacated cells
// repaint from what was underneath in the same frame.
type Composer struct {
	root       Component
	frame      *Frame
	cols, rows int
	nodes      []*paintNode
	// paint is c.nodes in PAINT order, which is document order with every
	// Overlay subtree lifted to the end (see the Overlay interface and
	// orderPaint). The two differ only when the tree holds an overlay, and
	// the split is deliberate: c.nodes stays the STRUCTURE — what the
	// sweeps, the re-sync and restoreUnder walk, none of which care about
	// order — and paint is the one answer to "what is in front of what".
	paint    []*paintNode
	nodeOf   map[Component]*paintNode
	focus    *FocusManager
	invalid  func()
	painted  int
	frameSeq int          // stamps which frame a node last painted in
	passSeq  int          // stamps which pass of a frame a node last painted in
	over     []*paintNode // nodes painted this pass, in z-order (reused)
	again    []*paintNode // nodes whose rect needs another pass, from the bottom
	damaged  []Rect       // the bounds of every node painted this frame
	// lifted is orderPaint's scratch: the overlay nodes held back while
	// the ordinary layer is collected, appended after it. Reused for the
	// same reason `over` is — walkNodes runs on every structural
	// re-sync, which for a Dynamic list is per-frame while scrolling.
	//
	// NOT named `over`: that field two lines up means "painted this
	// frame", a different set with a different lifetime, and a local
	// shadowing it made a reader work out which one they were looking
	// at. Found in review of #437.
	lifted []*paintNode
	// buckets is orderPaint's rank ordering, one entry per DISTINCT rank
	// in ascending order — three in the framework today, plus whatever an
	// app adds. Reused like `lifted`, inner slices included.
	// REUSED ACROSS FRAMES, which is what makes the pass allocation-free
	// and what made it RETAIN: items holds *paintNode, appendByRank does
	// bs := (*buckets)[:0], and a dead node stayed reachable in two
	// dimensions — bucket slots past the new len, and elements past each
	// inner slice's len. This one is worse than its neighbours because it
	// is a slice OF slices, so a large frame pinned one inner array per
	// rank rather than one overall.
	//
	// appendByRank clears to CAP before handing them back, which is the
	// fix: len is what the next call resets, cap is what the collector
	// sees. Measured at 18 items held without it. Raised in review of
	// #456; fixed and measured in #438.
	//
	// THE NEIGHBOURS RETAINED TOO, and this comment named two of them
	// while reading as though they had been considered and were fine.
	// Every reused slice in this file was reset with [:0] and never
	// cleared, so a Dynamic list shrinking from ten thousand rows to ten
	// pinned ~9,990 *paintNode — the same retention, one array instead of
	// one per rank, and reachable from an ordinary app rather than from a
	// five-rank frame. Two of them held decoded image.Image rather than
	// nodes. They go through clearToCap at their own resets now.
	//
	// HOW MANY is deliberately not written here, and neither are their
	// names: a list in a comment is what let the first round name two and
	// miss five. TestEveryReusedSliceInComposerClearsToCap reads this file
	// and fails on the next `x = x[:0]` added anywhere in it. Raised in
	// review of #456.
	//
	// AND THE ARGUMENT ABOVE IS NOT ABOUT THIS FILE. A shrinking list
	// pins components wherever the slice holding them is reused, which
	// is FocusManager's order, ItemsView's kids, AdornmentLayer's
	// filter and more. TestEveryReusedSliceThatHoldsAReferenceClearsToCap
	// asks the same question of the whole tree, deriving the exemption
	// from the element type rather than from a list. Raised in review of
	// #456, the round after.
	buckets []rankBucket[*paintNode]

	// The wire. flusher owns the previous cell buffer; the placement
	// fields own what the terminal is showing on the pixel plane.
	flusher        *render.Flusher
	gonePlacements []shownPlacement // owed removals, from nodes that left the tree
	nextPlaceID    int
	lastBytes      int
	gfxForced      bool

	// Structural change (see dynamic.go): a Dynamic container raises this
	// flag through the hook it was given, and Frame re-syncs after layout
	// and before painting — layout being exactly when a list decides which
	// rows exist.
	structDirty bool

	layingOut bool // Frame is before its re-sync, which takes structDirty
	forcing   bool // force is running

	startable []Startable          // discovered during the walk, started by Start
	disp      *Dispatcher          // remembered by Start, so a re-sync can start new arrivals
	stops     map[Startable]func() // one per started element, run by Close

	// fault is the FIRST walk that refused this tree, and it is sticky on
	// purpose: the frame that hit it is over by the time anyone can ask,
	// and a cycle repeats every frame anyway.
	//
	// First rather than latest, for two reasons. It is deterministic — a
	// cyclic tree trips Compose, then Focus, then Measure, then Arrange
	// in that order every frame, so "latest" would report whichever walk
	// happened to run last and change if the frame's internals were
	// reordered. And the first walk to meet a cycle is the most
	// actionable: Compose runs before layout exists, so it is the closest
	// report to the structural mistake that caused it.
	fault *LayoutFault
}

type paintNode struct {
	w       Component
	node    *prop.Property[int]
	rev     *prop.Property[int] // bumped when bounds change → forces repaint
	bounds  Rect
	vis     Visibility
	parent  *paintNode // ancestor chain: background lookup and z-order exemptions
	stamp   int        // frameSeq of the last frame this node painted in
	pass    int        // passSeq of the last pass this node painted in
	listed  int        // frameSeq of the last frame that put it in damaged
	covered bool       // last paint overwrote the node's whole rect (pre-clear or fill)

	// glass is whether the last paint blended a translucent color. Such a
	// node, and every node on a translucent ancestor's background, does
	// not pre-clear: it puts back the cells it found under it (back, for
	// the rect backAt) and paints over those, so what is beneath shows
	// and a repaint alone does not tint its own last tint. See backdrop.
	glass  bool
	back   []render.Cell
	backAt Rect
	// backNew is the pass in which this node takes every cell as found.
	backNew int

	// overlay is whether this node paints in the overlay layer — because
	// its component implements Overlay, or because an ancestor's does.
	// Inherited rather than asked per node so an overlay's SUBTREE is
	// lifted with it: an overlay that is a container would otherwise
	// leave its children behind in the ordinary layer, painting under the
	// very surface they belong to.
	overlay bool

	// rank orders this node WITHIN the overlay layer, and it belongs to
	// the subtree's lifting ROOT rather than to each node: a nested
	// Overlay inside an already-lifted subtree keeps the outer rank.
	// That is not a detail — ranks that varied inside one subtree would
	// let appendByRank separate a container from its children, and a
	// container that pre-clears would then paint over the very nodes it
	// lifted. Meaningless outside the overlay layer, where it is 0.
	rank int

	// visObs exists only for a component whose Layout binds Visibility:
	// a computed whose evaluation reads the bound source (recording the
	// dependency) and syncs the plain Layout field. It is not a paint
	// node — it never renders and never counts as damage. Its whole job
	// is to make a Set on the source schedule a frame; the per-frame
	// visibility sweep below then does what it always did.
	visObs *prop.Property[int]

	// frozenObs is the same two-part shape applied to Frozen, and it
	// exists only for a component that implements it: a computed whose
	// evaluation CALLS Frozen() (and FrozenAllow(), where the component
	// has one), so whatever properties the host reads to decide become
	// this observer's dependencies by the ordinary call-site rule. Like
	// visObs it is not a paint node — it never renders and never counts as
	// damage — and its OnInvalidate only schedules a frame. allow is the
	// answer as of the last sweep; the sweep comparing the two is what
	// raises structDirty.
	//
	// The observed type is Allow rather than bool because the question is
	// now "what still acts" rather than "does it act" — and Allow being a
	// comparable bitmask is what keeps the sweep's != a single comparison,
	// exactly as it was for the bool.
	frozenObs *prop.Property[Allow]
	allow     Allow

	// ptrObs is the same two-part shape applied to PointerFollower, and
	// it exists only for a component that implements it: a computed whose
	// evaluation CALLS FollowsPointer and, only when the answer is true,
	// reads the pointer. Both halves are subscriptions by the ordinary
	// call-site rule, and the short-circuit between them is the feature —
	// it is what makes a parked follower cost nothing per motion while a
	// following one wakes a frame per cell. Like visObs and frozenObs it
	// is not a paint node: it never renders and never counts as damage.
	ptrObs *prop.Property[int]

	// The pixel plane, per node: what this component recorded the last
	// time it painted, and what the terminal is currently showing for it.
	places []graphics.Placement
	shown  []shownPlacement
}

// Bounded is implemented by components that expose their arranged bounds
// (embedding element provides it); the Composer uses it for damage
// clearing and bounds-change detection.
type Bounded interface{ Bounds() Rect }

func NewComposer(root Component, cols, rows int) *Composer {
	c := &Composer{root: root, cols: cols, rows: rows,
		frame:   &Frame{Cells: render.NewBuffer(cols, rows)},
		flusher: render.NewFlusher(),
		stops:   map[Startable]func(){}}
	c.walkNodes()
	c.focus = NewFocusManager(root)
	return c
}

// SetCaps hands the composition the terminal's capabilities, which land
// on the Frame for components to read at Render, set the color depth
// Flush encodes at, and select the graphics protocol pixel content is
// emitted with. It is a setter rather than a constructor parameter
// because capabilities arrive from a probe that not every host runs —
// a composition without them keeps the truecolor, no-graphics defaults.
//
// Components that adapt to capabilities read them while painting, and
// nothing subscribes them to a change, so other capabilities than before
// (a size in cells aside, which is Resize's) repaint every component.
func (c *Composer) SetCaps(caps term.Caps) {
	was := c.frame.Caps
	was.Cols, was.Rows = caps.Cols, caps.Rows
	if caps != was {
		for _, n := range c.nodes {
			n.rev.Set(n.rev.Get() + 1)
		}
	}
	c.frame.Caps = caps
	c.frame.CellW, c.frame.CellH = caps.CellW, caps.CellH
	if !c.gfxForced {
		c.frame.Graphics = EncoderFor(caps)
	}
}

// SetGraphics pins the pixel protocol, overriding what SetCaps would pick
// from capabilities — a nil encoder forces the halfblock fallback, where
// pixel content degrades into cells. For a host that knows better than
// the probe, and for the demos that show the protocols side by side.
//
// Call it before the first Frame: unlike SetCaps it repaints nothing, and
// the protocol decides more than how a picture travels. A drawer may
// branch the PICTURE on the encoder's capabilities — apps/wysiwyg's panel
// asks graphics.OpaqueEncoder and draws its hairline in a different
// colour on a wire with no alpha (#254) — and
// c.frame.Graphics is a plain field, not a property, so swapping it
// neither subscribes nor invalidates. Already-clean paint nodes keep the
// previous protocol's drawing until something else damages them.
//
// Nothing in the tree can hit it today: App.attach sets it on a fresh
// Composer, and cmd/colors passes it as a start-up option. The caller
// that would is the one the paragraph above invites — a demo showing the
// protocols side by side.
func (c *Composer) SetGraphics(enc graphics.Encoder) {
	c.frame.Graphics = enc
	c.gfxForced = true
}

// Caps reports the capabilities this composition was given.
func (c *Composer) Caps() term.Caps { return c.frame.Caps }

// Graphics is the pixel protocol this composition emits with, or nil when
// pixel content degrades into cells.
func (c *Composer) Graphics() graphics.Encoder { return c.frame.Graphics }

// Focus is the input tree built from this composition: focus order,
// ancestor links, and declared key bindings.
func (c *Composer) Focus() *FocusManager { return c.focus }

// Root is the component this composition was built over — the entry point
// for anything that needs to walk the live tree (serialization,
// inspection, an automation surface). Call it on the UI goroutine: the
// components it leads to hold properties, and properties are confined
// there.
func (c *Composer) Root() Component { return c.root }

// Cells is the retained cell plane as of the LAST Frame — the buffer
// Flush writes, not a fresh composition. Reading it is how a caller
// screenshots the app without disturbing damage state: composing here to
// "refresh" it would mark every dirty node clean and steal the repaint
// from the app's own next frame, which is the damage count the framework
// guarantees.
//
// UI goroutine only, and read-only in practice: the Composer paints into
// this buffer every frame.
func (c *Composer) Cells() *render.Buffer { return c.frame.Cells }

// Placements is the pixel plane beside Cells: every image the composition
// shows, in paint order. It is live, not a snapshot, and stays empty when no
// graphics protocol is set, because an image is then half blocks in Cells.
func (c *Composer) Placements() []graphics.Placement { return c.frame.Placements() }

// Handle routes one input event — key, mouse or paste — through the tree.
func (c *Composer) Handle(ev input.Event) bool {
	// Routed on Kind, exhaustively, rather than as "mouse or else a
	// key" — and EventKey has its OWN arm, which is the half this
	// comment claimed and the code did not do.
	//
	// The default arm WAS the key arm, so a kind this switch did not
	// know about was dispatched as ev.Key: a zero KeyEvent, which is a
	// KeyRune of rune 0 — a plausible-looking key that matches nothing,
	// consumes nothing and reports nothing. That is exactly how a paste
	// would have been silently swallowed before EventPaste got its arm,
	// and leaving `default` pointing at Dispatch kept the trap armed for
	// whatever kind is added next. The comment describing the fix was
	// itself the thing that made the omission invisible. Found in the
	// review of #391 (issue #419).
	//
	// An unknown kind is REFUSED rather than guessed. There is no
	// runtime fault channel for a component-level surprise here —
	// LayoutFault answers a different question and widening it would
	// make one type answer two — so the honest report is "nobody
	// handled this", which is what a caller already knows how to read.
	// TestAnUnknownEventKindIsNotDispatchedAsAKey derives the kinds from
	// the input package rather than listing them, so an added kind with
	// no arm here fails rather than falls through.
	switch ev.Kind {
	case input.EventKey:
		return c.focus.Dispatch(ev.Key)
	case input.EventMouse:
		return c.focus.DispatchMouse(ev.Mouse)
	case input.EventPaste:
		return c.focus.DispatchPaste(ev.Paste)
	default:
		return false
	}
}

// HandleKey routes a key event through the tree. See FocusManager.Dispatch.
func (c *Composer) HandleKey(ev input.KeyEvent) bool { return c.focus.Dispatch(ev) }

// HandleMouse routes a pointer event. See FocusManager.DispatchMouse.
func (c *Composer) HandleMouse(ev input.MouseEvent) bool { return c.focus.DispatchMouse(ev) }

// orderPaint derives the paint order from the structural one: document
// order, with every Overlay subtree lifted to the end.
//
// Two layers, each internally in document order, and the lift is GLOBAL
// rather than within the overlay's parent. That is not a shortcut, it is
// the requirement: a MenuBar three containers deep still has to drop its
// menu over a dock that is a sibling of its great-grandparent, and
// "above my own siblings" would put the dropdown under it. An overlay is
// on top of the page, not on top of its neighbours.
//
// Membership is inherited down the tree rather than asked of each node,
// which is what moves an overlay's whole SUBTREE with it. c.nodes is
// depth-first pre-order, so a node's parent has already been visited and
// its answer is ready — one pass, no ancestor walk.
func (c *Composer) orderPaint() {
	// CLEARED TO CAP, not merely truncated. Both hold *paintNode, and a
	// tree that shrinks leaves the dead ones reachable past len until the
	// slot is reused — which for a list that never grows back is never.
	// orderPaint runs on structural re-sync rather than per frame, so the
	// clear is paid when the tree changes shape, which is exactly when
	// there is something dead to release.
	c.paint = clearToCap(c.paint)
	c.lifted = clearToCap(c.lifted)
	for _, n := range c.nodes {
		// THE SHARED RULE. overlayOf is the one implementation of
		// overlay membership and rank; gooey.Compose's collectPaint
		// asks the same function. #438 was these two disagreeing,
		// because the one-shot path had never implemented it at all —
		// so the repair was to extract the rule rather than write a
		// second copy of it. It is also where "the lifting ROOT owns
		// the rank" lives: a nested Overlay that answered for itself
		// could sort out of its parent's run.
		var parentOverlay bool
		var parentRank int
		if n.parent != nil {
			parentOverlay, parentRank = n.parent.overlay, n.parent.rank
		}
		n.overlay, n.rank = overlayOf(n.w, parentOverlay, parentRank)
		if n.overlay {
			c.lifted = append(c.lifted, n)
		} else {
			c.paint = append(c.paint, n)
		}
	}
	c.paint = appendByRank(c.paint, c.lifted, func(n *paintNode) int { return n.rank }, &c.buckets)
}

// rankBucket is one distinct overlay rank and the nodes carrying it, in
// the order the walk met them.
type rankBucket[T any] struct {
	rank  int
	items []T
}

// clearToCap truncates a reused slice to zero length AND releases what
// it still points at past that length.
//
// `s = s[:0]` is what every reuse here used to write, and it leaves the
// backing array holding every element the last pass put there. For
// []*paintNode that is a tree that no longer exists, held until the slot
// is written again — never, for a list that shrinks and stays small. len
// is what the next pass resets; cap is what the garbage collector sees.
//
// One function rather than the loop written out at four resets, because
// four copies is how the first three came to be missing it. Raised in
// review of #456.
func clearToCap[T any](s []T) []T {
	// THE BUILTIN, not a loop that does the same thing. appendByRank in
	// this file writes clear(items[…]) twice, so a grep for `clear(` in
	// composer.go found two of the three retention sites and missed the
	// function NAMED for the operation — which is the argument this
	// change makes for isContainer and overlayOf, one file over from
	// itself. Raised in review of #456.
	clear(s[:cap(s)])
	return s[:0]
}

// appendByRank appends lifted to dst in ascending rank, EQUAL RANKS IN
// ENCOUNTER ORDER — which is document order, the limit #437 documented
// and ranks do not lift. A subtree is contiguous in the walk and shares
// one rank, so it stays contiguous here.
//
// THIS IS A BUCKET PASS RATHER THAN A SORT, and the reason is that the
// stability was previously a COMMENT the suite could not check. Review
// of #456 replaced sort.SliceStable with sort.Slice — nothing else — and
// the whole root suite plus ./components stayed green: every fixture had
// at most three lifted nodes, and Go's pdqsort runs insertion sort below
// n=12 and short-circuits on sorted input, so no test in the tree could
// tell stable from unstable. Writing a 13-node fixture whose ranks
// alternate would have pinned it; making the property structural means
// there is nothing left to pin. That is the same trade the PR beneath
// this one took when it deleted an unfalsifiable clipCols guard.
//
// It also takes sort.Slice's reflect.Swapper off the structural path.
// Not a violation of "no reflection in core" by the letter — there is no
// reflect import, and this sentence deliberately does not spell one in
// double quotes, because that is the exact string CLAUDE.md tells a
// reader to `git grep` for to check the invariant, and a core file
// answering it is a false positive that costs somebody a 40-line read.
// Raised in review of #456 — but orderPaint runs on every structural
// re-sync,
// which for a Dynamic list is per frame while it scrolls, and the rule's
// motivation is the ahead-of-time gooey gen path (#59).
//
// The insertion is linear in the number of DISTINCT ranks, not in the
// number of nodes: three in the framework today. buckets is reused
// across calls, inner slices included.
//
// GENERIC BECAUSE THE ORDERING IS SHARED, not for reuse in the abstract.
// gooey.Compose lifts []paintItem where the Composer lifts []*paintNode,
// and the one-shot path originally ordered its own with
// sort.SliceStable — which put the unfalsifiable-stability claim back one
// file over, and reflect.Swapper back on a paint path, days after this
// function was written to remove both. Sharing membership-and-rank while
// leaving ORDERING as two implementations of different character is
// exactly the second copy #438 set out to retire. Raised in review of
// #457.
func appendByRank[T any](dst, lifted []T, rankOf func(T) int, buckets *[]rankBucket[T]) []T {
	// retains nothing: the buckets past len(bs) — the ones this call did
	// not reach — are cleared whole at the end of this function, which
	// is where that has to happen: the reuse below is the point of the
	// header, so clearing it here would throw away the arrays the pass
	// exists to keep.
	bs := (*buckets)[:0]
	for _, n := range lifted {
		r := rankOf(n)
		i := 0
		for i < len(bs) && bs[i].rank < r {
			i++
		}
		if i == len(bs) || bs[i].rank != r {
			// Grow by one, then open a gap at i.
			//
			// THE SPARE SLICE IS TAKEN BEFORE THE COPY, and that is the
			// whole subtlety. Reading bs[i].items AFTER the shift hands
			// back the array that now belongs to bs[i+1] — the two
			// buckets alias, and appending to one silently overwrites the
			// other's items. That is not hypothetical: it is the bug the
			// first version of this function shipped, and
			// TestAHigherRankPaintsOverALowerOneDeclaredLater caught it.
			//
			// The slot past the end is the safe one: whatever slice it
			// held is dropped by the shift, so nothing else refers to it.
			// Extending into spare capacity rather than appending is what
			// makes the reuse happen at all — append would zero the slot
			// and throw the array away.
			if len(bs) < cap(bs) {
				bs = bs[:len(bs)+1]
			} else {
				// APPEND ON A FULL SLICE REALLOCATES, and from here bs
				// and the caller's old header are different arrays. The
				// clear loop at the end is written not to care; the
				// comment there is where that is argued.
				bs = append(bs, rankBucket[T]{})
			}
			// retains nothing: every live bucket's tail is cleared at
			// the end of this function. Clearing here instead would
			// zero the array this reset is taking precisely because it
			// is spare.
			spare := bs[len(bs)-1].items[:0]
			copy(bs[i+1:], bs[i:])
			bs[i] = rankBucket[T]{rank: r, items: spare}
		}
		bs[i].items = append(bs[i].items, n)
	}
	for _, b := range bs {
		dst = append(dst, b.items...)
	}
	// DROP THE STALE REFERENCES BEFORE HANDING THE BUCKETS BACK.
	//
	// The reuse that makes this pass allocation-free is also what makes it
	// retain: items holds *paintNode on the Composer's path, and the
	// buckets outlive the frame. Two ways a dead node stays reachable —
	// a bucket this call did not reach (last frame had five ranks, this
	// one has two), and the TAIL of a bucket it did reach (last frame put
	// ten nodes in a rank, this one put three, and seven pointers sit
	// past len in the same backing array). Neither is overwritten until
	// the slot happens to be used again, which for a rank that stops
	// occurring is never.
	//
	// Clearing to cap rather than to len is the point: len is what the
	// next call resets, cap is what the garbage collector sees.
	// Pre-existing — the pass has always reused — and surfaced when it
	// became generic. Raised in review of #457.
	//
	// PAIRING prev[i] WITH bs[i] BY INDEX IS ONLY VALID WHILE THEY ARE
	// THE SAME ARRAY, and the first version of this loop did it
	// unconditionally. That is a PANIC, not a leak: once the bucket list
	// has grown, bs is a copy and prev no longer tracks it, so
	// `keep := len(bs[i].items)` is a length from one array applied to a
	// capacity from another. Three items where the previous frame put
	// one gives `items[3:1]` — slice bounds out of range, on the
	// retained paint path, every frame.
	//
	// It needs a rank REVISITED after the growth to fire, which is why
	// it survived the round that introduced it: grouping the ranks lets
	// every append happen before the list moves. Document order does not
	// group them — a popup, a toast, then more of the popup's subtree is
	// an ordinary page. TestTheBucketPassSurvivesGrowingItsBucketList is
	// that shape. Raised in review of #457.
	//
	// So: clear the tail of every LIVE bucket, which needs no pairing at
	// all — each bucket knows its own len and cap.
	for i := range bs {
		items := bs[i].items
		clear(items[len(items):cap(items)])
	}
	// And the buckets this call did not reach — last frame had five
	// ranks, this one has two — still hold last frame's items and have
	// to be emptied whole.
	//
	// This one DOES read the old header, and that is safe rather than
	// lucky. bs starts at (*buckets)[:0], so an append can only fire
	// once len(bs) has reached the capacity it inherited, which is at
	// least len(prev); a call that reallocated therefore ends with
	// len(bs) >= len(prev) and this range is empty. Guarding it on "did
	// it reallocate" would be a branch no input can take — an
	// unfalsifiable claim, which is the thing this package deleted a
	// clipCols guard over rather than ship.
	prev := *buckets
	for i := len(bs); i < len(prev); i++ {
		items := prev[i].items
		clear(items[:cap(items)])
	}
	*buckets = bs
	return dst
}

// walkNodes rebuilds the paint-node list from the current tree, REUSING
// the node of every component that was already there. Reuse is the whole
// point: a node carries the component's recorded dependencies and its
// clean/dirty flag, so a component that did not change does not repaint
// merely because something else in the tree appeared or vanished.
//
// Components that are gone have their last known rectangle cleared —
// nothing else will ever paint over those cells — and anything Startable
// among them is stopped. New arrivals are started if this composition was
// already started, so a row realized on frame 40 gets the same treatment
// as one that existed at frame 0. Departed startables stop BEFORE new
// ones start, so a replaced element never overlaps its replacement.
//
// A caveat worth stating plainly: this runs inside Frame(), so a stop
// that waits (components.Companion waits for its child, bounded by
// StopTimeout) blocks the UI goroutine mid-frame — no paint, no input,
// no signals until it returns. That is the price of "stopped means
// stopped" and it is paid on a structural re-sync, not only at teardown.
// A Startable whose stop cannot be made cheap should be removed by
// swapping the whole composition, where the wait happens between trees.
func (c *Composer) walkNodes() {
	prev := c.nodeOf
	c.nodeOf = make(map[Component]*paintNode, len(prev))
	c.nodes = clearToCap(c.nodes)
	c.startable = clearToCap(c.startable)
	c.build(c.root, prev, nil)
	c.orderPaint()
	// Taken here as well as in Frame, so a cycle in the tree a Composer is
	// CONSTRUCTED with is readable before the first frame is asked for.
	if f := TakeLayoutFault(); f != nil && c.fault == nil {
		c.fault = f
	}

	for w, n := range prev {
		if _, kept := c.nodeOf[w]; !kept {
			c.vacate(n, n.bounds)
			// A departed node may have been an overlay: whatever its rect
			// was covering has clean paint nodes that will never repaint
			// on their own, so they are force-dirtied here and the paint
			// loop lays them down again in z-order (a dismissed toast's
			// vacated cells repaint from what was beneath).
			c.restoreUnder(n.bounds)
			// Its cells will be overwritten by the clear above, but its
			// pixel placements are on a plane no clear reaches: the flush
			// has to be told to take them off the screen.
			c.gonePlacements = append(c.gonePlacements, n.shown...)
		}
	}
	if c.disp == nil {
		return
	}
	// STOP FIRST, THEN START. The order is load-bearing for anything whose
	// lifetime touches a resource outside the process: a <Companion>
	// replaced by another declaring the same service would otherwise have
	// two children alive at once for the whole outgoing StopTimeout — the
	// new one failing to bind a port the old one still holds, and
	// truncating the log the old one is still writing into.
	//
	// Nothing depends on the reverse order, and no Startable can be caught
	// out by it: live is computed from the COMPLETE new list before any
	// stop runs, and membership is pointer identity, so a component that
	// is present both before and after is neither stopped nor restarted —
	// there is no "departs and re-appears in the same pass" to lose.
	live := make(map[Startable]bool, len(c.startable))
	for _, s := range c.startable {
		live[s] = true
	}
	for s, stop := range c.stops {
		if !live[s] {
			stop()
			delete(c.stops, s)
		}
	}
	for _, s := range c.startable {
		if _, running := c.stops[s]; running {
			continue
		}
		if stop := s.Start(c.disp.Post); stop != nil {
			c.stops[s] = stop
		} else {
			c.stops[s] = func() {}
		}
	}
}

func (c *Composer) build(w Component, prev map[Component]*paintNode, parent *paintNode) {
	// A cycle reaches the STRUCTURAL walk before it ever reaches layout,
	// and it is worse here than a stack overflow: build/collect/build
	// allocates a paintNode and three property nodes per level, so a
	// cyclic tree does not die, it grows — the process wedges eating
	// memory, with no fatal error and no trace to read. MeasureChild's
	// depth cap cannot help, because NewComposer walks the tree before
	// Measure is called even once.
	//
	// The test here is identity, not depth, because identity is EXACT and
	// this map makes it free. nodeOf gives each component exactly one
	// paint node — that is the damage model's central assumption, not an
	// implementation detail — so a component reached twice in one walk is
	// either a cycle or the same instance placed in two parents, and
	// neither can be composed. Catching it on the second visit also means
	// a cycle costs two nodes rather than the 512 a depth bound would
	// allocate before noticing.
	if _, seen := c.nodeOf[w]; seen {
		noteIdentityFault("Compose", w)
		return
	}
	if n, ok := prev[w]; ok {
		n.parent = parent // a re-sync may have moved the subtree
		c.nodes = append(c.nodes, n)
		c.nodeOf[w] = n
		c.armVisibility(n)
		c.armFrozen(n)
		c.collect(w, prev, n)
		return
	}
	n := &paintNode{w: w, rev: prop.NewSource(0), parent: parent}
	n.node = prop.NewComputed(func() int {
		n.rev.Get()
		n.covered = false
		// A HIDDEN node writes no cells: no pre-clear, no fill, no
		// Render, and it stays uncovered, so it forces nothing above it.
		// A clear here would write blanks LAST over any EARLIER sibling
		// it overlaps, and forcing runs forward only, so nothing could
		// repaint that sibling — #508 for a leaf, #591 for a container.
		// The node's old cells leave the screen through Frame's
		// visibility sweep on the frame it turns Hidden: the sweep
		// clears the old rect, and restoreUnder repaints every paintable
		// node that intersects it — the earlier siblings, and a hidden
		// container's still-visible children.
		over := false
		if b, ok := w.(Bounded); ok && paintable(w) {
			r := b.Bounds()
			see := n.glass || c.onGlass(n)
			// clear is the pre-clear: opaque, or what is under this node.
			clear := func() {
				if !see {
					n.back = nil // what it hides from now on is not kept
				}
				if !see || !c.backdrop(n, r) {
					fillRect(c.frame.Cells, r, c.clearStyle(n))
				}
				n.covered = true
			}
			if !isContainer(w) {
				// Leaves pre-clear to the nearest ancestor's background,
				// not to the terminal default — a Text inside a colored
				// panel must not punch a default-colored hole when it
				// repaints alone. The read happens INSIDE this paint
				// node, so the ancestor's Background property becomes a
				// dependency: recoloring a panel repaints every leaf
				// that clears against it, automatically.
				clear()
			} else if bp := backgroundProp(w); bp != nil {
				// A container with a declared background fills its whole
				// bounds — including the gap cells no child owns — and
				// the z-ordered pass repaints its subtree on top. An
				// unset color still fills, with the ancestor's
				// background, so clearing a background at runtime erases
				// the old fill rather than stranding it. A translucent
				// one tints what is under it.
				if col := bp.Get(); !col.Set {
					clear()
				} else {
					if col.Translucent() {
						see = true
						clear()
					} else {
						n.back = nil
					}
					fillRect(c.frame.Cells, r, render.Style{Bg: col})
				}
				n.covered = true
			} else if see {
				// Chrome drawn in a translucent color would tint itself
				// again on every repaint, and chrome on glass has no one
				// color to go on, so it goes over a clean rect and its
				// children, above it, repaint.
				clear()
			} else {
				over = true
			}
			// A chrome-only container pre-clears nothing: its bounds
			// enclose its children's cells, and wiping those would blank
			// content whose own (clean) nodes won't repaint. It
			// overpaints its own chrome in place instead (over), and its
			// ink that names no ground goes on the ancestor's, as a
			// leaf's does.
		}
		// A repaint re-records this node's pixel placements from nothing,
		// which is what makes "painted no images this time" mean the
		// images are gone. The sink is saved and restored rather than
		// cleared: a Render that evaluates another node would otherwise
		// hand its placements to the wrong owner.
		outer := c.frame.sink
		n.places = clearToCap(n.places)
		c.frame.sink = func(p graphics.Placement) { n.places = append(n.places, p) }
		// The clip is bracketed exactly like the sink, and for the same
		// reason: both are "which component is painting right now", and a
		// Render that evaluates another node would otherwise leave the
		// wrong answer installed. Saved and restored rather than reset to
		// the screen, so a nested evaluation cannot widen past its host.
		//
		// This is what makes a component unable to write a neighbour's
		// cells (#357). It bounds the CELL plane; Frame.Place bounds the
		// pixel plane against the same rect.
		prevClip := c.frame.Cells.Clip(render.Rect(n.bounds))
		c.frame.Cells.TakeBlended() // the pre-clear's or fill's own
		var ground render.Color
		if over {
			ground = c.clearStyle(n).Bg
		}
		prevOver := c.frame.Cells.PaintOver(over, ground)
		if paintable(w) {
			w.Render(c.frame)
		}
		c.frame.Cells.Resume(prevOver)
		if !paintable(w) {
			n.back = nil // what is under it now can change unseen
		} else if blended := c.frame.Cells.TakeBlended(); blended != n.glass {
			// Painted for the other case: see Frame's second pass.
			n.glass = blended
			c.again = append(c.again, n)
		}
		c.frame.Cells.Unclip(prevClip)
		c.frame.sink = outer
		c.painted++
		n.stamp, n.pass = c.frameSeq, c.passSeq
		return c.painted
	})
	n.node.OnInvalidate(c.request)
	c.nodes = append(c.nodes, n)
	c.nodeOf[w] = n
	c.armVisibility(n)
	c.armFrozen(n)
	c.armPointer(n)
	if d, ok := w.(Dynamic); ok {
		d.SetStructureHook(c.structureChanged)
	}
	c.collect(w, prev, n)
}

// armVisibility gives a component with bound Visibility its observer —
// the composition-side half of Layout.BindVisibility. The observer's
// evaluation is where the source read becomes a SUBSCRIPTION (the
// call-site rule, applied deliberately): a Set on the source dirties the
// observer, whose OnInvalidate schedules a frame, and Frame's sweep —
// which only ever needed to be woken — sees the synced field and runs
// the same erase/restore/relayout a literal flip takes. The observer is
// not a paint node: painted counts and damage rectangles are identical
// to the literal path's.
//
// Called from build (new and reused nodes both, so a Dynamic re-sync
// arms arrivals) and from Frame's re-arm pass, which also catches a
// binding made after the composition was built.
func (c *Composer) armVisibility(n *paintNode) {
	if n.visObs != nil {
		return
	}
	l := LayoutOf(n.w)
	if l == nil || l.visSrc == nil {
		return
	}
	n.visObs = prop.NewComputed(func() int {
		if src := l.visSrc; src != nil {
			l.Visibility = src()
		}
		return 0
	})
	n.visObs.OnInvalidate(c.request)
	n.visObs.Get() // arm: record the dependency and sync the field
}

// armFrozen is armVisibility's twin, and it is what turns Frozen from a
// value sampled at re-sync into one that re-routes input in the frame it
// changes.
//
// THE OBSERVER TAKES NO NEW INTERFACE. Its evaluation calls Frozen()
// itself, so any property the host reads to decide becomes a dependency of
// this node by the ordinary call-site rule — the same discovery that makes
// a Render's reads its damage declaration. A host whose Frozen() returns a
// constant reads nothing, records nothing, is never invalidated, and costs
// one dead computed; a host whose answer is `p.Get()` or
// `mode.Get() && !sel.Get()` is observed with no declaration at all. The
// alternative considered was a second method returning a
// *prop.Property[bool] for the framework to watch, which would have been
// two statements of one fact that can disagree, and would have forbidden a
// host whose frozen-ness is DERIVED unless it maintained a mirror source —
// and prop.Set does not compare values, so that mirror would re-dirty the
// composition on every no-op write.
//
// WIDENING THE ANSWER TO A SET CHANGED NOTHING HERE, and that is the
// point worth recording. frozenAllow calls Frozen() and, where the
// component has one, FrozenAllow() — both from inside this computed — so
// a host whose allow set is `parseAllow(p.Get())` subscribes to p by the
// same call-site rule that a bool `p.Get()` did. Had the allow set been
// handed over as a *prop.Property[Allow] for the framework to watch, or
// as a slice the framework diffed, the subscription would have come from
// the DECLARATION rather than from the read, and a host whose permissions
// are derived from two properties would have had to maintain a mirror
// source — the same defect this design already rejected for the bool.
//
// The observer only ever SCHEDULES a frame. It deliberately does not raise
// structDirty itself: an invalidation says "something Frozen() read
// changed", not "the answer changed", and a re-sync that walks the tree,
// stops and restarts Startables and rebuilds the focus order is far too
// expensive to run for an answer that came back the same. Frame's sweep
// compares against n.allow and raises the flag only on a real change —
// exactly the division of labour between visObs and the visibility sweep.
// With a set, "a real change" is any change to the SET and not only the
// frozen/not flip, because a subtree that starts allowing Hover really
// does need its watcher registrations rebuilt.
//
// Arming lives here rather than in the FocusManager, which is the other
// consumer, because the FocusManager owns neither an invalidate hook nor
// per-component storage, and because freezing has TWO consumers: the input
// tree and the Startable set. One observer in the Composer wakes both; one
// in the FocusManager would have left Startables sampled.
//
// Called from build for new and reused nodes alike. There is no late-arm
// pass like Frame's for visObs: whether a component implements Frozen is
// fixed at compile time, so a node that did not arm here never will.
func (c *Composer) armFrozen(n *paintNode) {
	if n.frozenObs != nil {
		return
	}
	if _, ok := n.w.(Frozen); !ok {
		return
	}
	n.frozenObs = prop.NewComputed(func() Allow { return frozenAllow(n.w) })
	n.frozenObs.OnInvalidate(c.request)
	n.allow = n.frozenObs.Get() // arm: record the dependency and seed the sweep
}

// collect gathers the lifetime-bearing parts of one component and
// recurses. Non-visual attachments (KeyBinding, Timer) never get a paint
// node, but a Timer owns a goroutine, so the walk has to notice it. This
// is the same walk the FocusManager makes for bindings — collected here
// so the Composer, which owns the composition's lifetime, also owns the
// lifetime of anything running inside it.
// Nothing inside a Frozen subtree is started unless it says AllowStart.
// That is the widest part of freezing and the one with a safety argument
// rather than a UX one: Companion.Start spawns a child process, so a
// frozen tree that still started its Startables would launch a subprocess
// the moment a design surface was handed one — an effect outside this
// process, from an editing gesture, outliving the editor that caused it.
// Declining to start a subtree is this walk's existing responsibility
// taking a new input, not a new mechanism. AllowStart is the one category
// nothing else implies, precisely because of that argument: a host asking
// for a live clock inside its picture has to say so by name.
func (c *Composer) collect(w Component, prev map[Component]*paintNode, n *paintNode) {
	// The frozen COMPONENT is not itself frozen — its subtree is — so the
	// test is on ancestors. A design surface's own gestures keep working
	// while nothing it contains does.
	starts := ancestorAllow(n).Has(AllowStart)
	if a, ok := w.(Attacher); ok {
		for _, at := range a.Attachments() {
			if s, ok := at.(Startable); ok && starts {
				c.startable = append(c.startable, s)
			}
		}
	}
	if s, ok := w.(Startable); ok && starts {
		c.startable = append(c.startable, s)
	}
	if ct, ok := w.(Container); ok {
		for _, ch := range ct.ChildComponents() {
			c.build(ch, prev, n)
		}
	}
}

// ancestorAllow is what n's STRICT ancestors between them permit: the
// intersection of every frozen ancestor's allow set, AllowAll when there
// is none.
//
// Intersection rather than "the outermost one wins" because with a set
// those are different answers, and intersection is the one that cannot be
// used to escape: a frozen host nested inside a stricter one must not be
// able to hand out permission its container withheld. It degenerates to
// the old boolean behaviour exactly — AllowNone intersected with anything
// is AllowNone.
//
// The paint-node chain is walked rather than a flag threaded through
// build/collect: Startables are rare and trees are a dozen levels deep,
// and a parameter would have to be kept correct through the reused node
// path as well, where n.parent is reassigned on every re-sync.
func ancestorAllow(n *paintNode) Allow {
	allow := AllowAll
	if n == nil {
		return allow
	}
	for p := n.parent; p != nil; p = p.parent {
		allow = allow.Intersect(frozenAllow(p.w))
	}
	return allow
}

// armPointer is armVisibility's and armFrozen's third sibling, and it is
// what turns a pointer-followed position from something the app has to
// remember to invalidate into something the framework wakes on its own.
//
// The evaluation is two reads and the ORDER IS THE DESIGN. It calls
// FollowsPointer first, unconditionally — so whatever the component reads
// to decide (a `dragging` bool, a mode property) becomes a dependency of
// this observer, and STARTING to follow schedules the frame that
// re-evaluates this and subscribes to the rest. Only then, and only while
// the answer is true, does it read the pointer. That short-circuit is the
// bounded-wakeup guarantee in one line: ?1003h delivers a motion report
// per cell crossed, and a parked follower has no edge from the pointer, so
// those reports invalidate nothing, schedule nothing and paint nothing.
// Swapping the two reads, or hoisting the pointer read above the branch,
// still compiles and still passes every placement test — it just silently
// buys a frame per cell for the life of the app.
//
// Not a paint node, deliberately: the alternative was to have the layer or
// the follower read the pointer from its own Render, which would have made
// the wake a REPAINT. On the layer that is a full-page damage rect per
// motion (the exact bug DecoratesCells was added to remove); on the
// follower it works, but it is a rule the author has to remember, and a
// forgotten read is a component that goes silently deaf — the failure mode
// this framework has the most scar tissue about. The observer takes the
// obligation off the author entirely: implement the interface, get the
// wake.
//
// Called from build for NEW nodes only — the reused branch arms
// armVisibility and armFrozen and deliberately not this — and late-armed
// from Frame's sweep, which is where every other node gets it.
//
// That asymmetry is the design, not an omission, and Frame's sweep is
// load-bearing rather than belt-and-braces the way it is for visObs:
// NewComposer runs walkNodes BEFORE it builds the FocusManager, so
// armPointer's `c.focus == nil` guard declines for every node present at
// construction. They genuinely cannot arm in build and are picked up on
// the first Frame instead.
//
// Adding the call to the reused branch would be harmless — the nil-ptrObs
// guard above makes it idempotent — but it would also erase the reason
// the sweep has to exist, which is the thing worth keeping.
func (c *Composer) armPointer(n *paintNode) {
	if n.ptrObs != nil {
		return
	}
	if _, ok := n.w.(PointerFollower); !ok {
		return
	}
	if c.focus == nil {
		return
	}
	n.ptrObs = prop.NewComputed(func() int {
		if p, ok := n.w.(PointerFollower); ok && p.FollowsPointer() {
			c.focus.Pointer()
		}
		return 0
	})
	n.ptrObs.OnInvalidate(c.request)
	n.ptrObs.Get() // arm: record the dependencies
}

// structureChanged is the hook handed to every Dynamic container. It only
// raises a flag: the sync itself has to happen at a defined point in the
// frame (after layout, before painting), and the caller is typically in
// the middle of arranging its children when it notices.
func (c *Composer) structureChanged() {
	if c.structDirty {
		return
	}
	c.structDirty = true
	if !c.layingOut { // else this Frame re-syncs, right after layout
		c.request()
	}
}

// request asks the scheduler for a frame. A request made during Frame is
// for ANOTHER one, so Frame's own forced repaints, which it draws itself,
// must not make any: see force.
func (c *Composer) request() {
	if c.invalid != nil && !c.forcing {
		c.invalid()
	}
}

// force makes n repaint in the Frame that is running.
func (c *Composer) force(n *paintNode) {
	c.forcing = true
	n.rev.Set(n.rev.Get() + 1)
	c.forcing = false
}

// InvalidateStructure tells the composition that the tree's SHAPE changed
// under it from outside — a child replaced or inserted by something other
// than a Dynamic container raising its own hook (the markup patch path is
// the motivating caller). The next Frame re-syncs paint nodes and the
// input tree exactly as it does for a Dynamic container: components still
// present keep their nodes with clean/dirty state intact, departed nodes
// have their cells cleared and their startables stopped, and new arrivals
// get nodes, focus-order entries, and a Start if the composition is
// running. UI goroutine only, like every other structural operation.
func (c *Composer) InvalidateStructure() { c.structureChanged() }

// Start brings the composition's background elements to life, delivering
// their work onto the UI goroutine through d. Timers do not run until
// this is called, which is what makes "started" a property of the
// composition rather than of the component: a tree that was built but never
// composed never ticks.
//
// Calling Start twice stops the previous run first, so it is safe in an
// attach/swap helper.
func (c *Composer) Start(d *Dispatcher) {
	c.stopAll()
	c.disp = d
	if d == nil {
		return
	}
	for _, s := range c.startable {
		if stop := s.Start(d.Post); stop != nil {
			c.stops[s] = stop
		} else {
			c.stops[s] = func() {}
		}
	}
}

// Close stops everything Start started. Hot reload replaces a whole
// composition, so the OLD Composer must be closed before the new one
// takes over — otherwise the dead tree's timers keep ticking against a
// viewmodel nobody is showing. Close is idempotent.
func (c *Composer) Close() { c.stopAll() }

func (c *Composer) stopAll() {
	for _, stop := range c.stops {
		stop()
	}
	c.stops = map[Startable]func(){}
}

// OnInvalidate registers the scheduler hook: fired when any component's
// paint node goes dirty.
func (c *Composer) OnInvalidate(fn func()) { c.invalid = fn }

// LayoutFault reports the first fault that any walk recorded, or nil.
// Non-nil means some subtree repeats or is too deep, and was not walked —
// the frame is still valid, just missing that part. See gooey.LayoutFault.
func (c *Composer) LayoutFault() *LayoutFault { return c.fault }

// Frame lays out, repaints dirty components only, and reports how many
// components painted.
func (c *Composer) Frame() (*Frame, int) {
	c.painted = 0
	c.layingOut = true
	c.passSeq++
	c.frame.Cells.Tick()
	// Bound visibility first: re-evaluate each dirty observer (syncing
	// the Layout field and re-recording its subscription) so the layout
	// pass and the sweeps below see the bound value. These Gets happen
	// outside any evaluation — plain re-arms, not reads that subscribe
	// this frame to anything. The nil check doubles as late arming for a
	// binding made after the composition was built.
	//
	// The frozen sweep rides in the same loop, and it has to be BEFORE the
	// structDirty block below rather than beside the bounds/visibility
	// sweeps that come after it: raising the flag is the whole point, and
	// the block that consumes it runs between the two. Re-Getting the
	// observer is not optional bookkeeping either — a dirty computed stays
	// dirty until read, so a node left unread would go deaf to the NEXT
	// flip.
	for _, n := range c.nodes {
		if n.visObs != nil {
			n.visObs.Get()
		} else {
			c.armVisibility(n)
		}
		if n.ptrObs != nil {
			n.ptrObs.Get()
		} else {
			c.armPointer(n)
		}
		if n.frozenObs != nil {
			if a := n.frozenObs.Get(); a != n.allow {
				// A change is a STRUCTURAL change, because what it changes is
				// what the tree's shape means: walkNodes re-derives the
				// Startable set through ancestorAllow, and Resync re-derives
				// the focus order, the scoped bindings, the mnemonics and the
				// hover watchers. Both already run off this flag for a
				// Dynamic container, and neither needed a new input.
				//
				// ANY change to the set, not only the frozen/not flip: a
				// subtree that goes from AllowNone to AllowHover has the same
				// picture and a different set of registrations, so comparing
				// only "is anything withheld" here would leave the watchers
				// stale. The
				// cost of being conservative is a re-sync for a change that
				// happens not to move any registration — a key class, say —
				// and that is the right side to err on, because the sweep
				// cannot know which categories a walk consults.
				n.allow = a
				c.structureChanged()
			}
		}
	}
	// Unconditional layout, outside any eval context: reads here are
	// not recorded as dependencies.
	//
	// There is deliberately no reset of layoutPath here. It looks like
	// prudent belt-and-braces and is dead code: MeasureChild and
	// ArrangeChild leave the path with a defer, and a deferred call runs
	// during panic unwinding too, so the path is already empty on every
	// path out — including the one a reset would supposedly cover. No edit
	// to the reset can fail a test, which is the definition of a line that
	// should not be here.
	layoutTree(c.root, c.cols, c.rows)
	if f := TakeLayoutFault(); f != nil && c.fault == nil {
		c.fault = f
	}
	// A Dynamic container decides which children exist while it is being
	// arranged, so the sync lands here: after layout, before the bounds
	// sweep (which then gives new nodes their first remembered bounds) and
	// before painting (so a row realized this frame is painted this
	// frame, not next).
	c.layingOut = false
	if c.structDirty {
		c.structDirty = false
		c.walkNodes()
		c.focus.Resync()
	}
	for _, n := range c.nodes {
		old := n.bounds
		if b, ok := n.w.(Bounded); ok {
			if nb := b.Bounds(); nb != n.bounds {
				// Vacated region, cleared to the ancestor background so a
				// component shrinking inside a colored panel does not
				// leave a default-colored scar. Outside any evaluation:
				// the property reads record nothing. Whatever sat BENEATH
				// the old rect is force-repainted — an overlay that moved
				// (a menu switching titles) must not leave a scar where
				// the content it covered used to show through.
				c.vacate(n, n.bounds)
				n.bounds = nb
				c.force(n) // bounds moved → must repaint
				c.restoreUnder(old)
			}
		}
		// The Visibility FIELD is plain, so flipping it from code dirties
		// nothing on its own (a bound Visibility reaches this same sweep
		// through its observer: the Set schedules the frame, the observer
		// pass above synced the field). Collapsed is covered by the bounds
		// check above (it arranges to zero size), but Hidden↔Visible
		// keeps its bounds and would otherwise leave the old pixels on
		// screen forever. Catching the delta here is the same trick the
		// bounds sweep uses: notice the change, act outside any evaluation.
		//
		// BECOMING visible dirties the node: it must paint again. LEAVING
		// the screen is handled here in the sweep, not by the node's own
		// paint: its rect is cleared (to the ancestor background) and
		// everything that sat beneath it is force-repainted — the z-order
		// pass below can only force nodes ABOVE a painter, so a vanished
		// overlay's vacated cells have to be restored from this side. The
		// vanished node itself paints nothing: erasure is a sweep, the
		// same as a vacated bounds, and costs zero paint nodes.
		if v := visibilityOf(n.w); v != n.vis {
			was := n.vis
			n.vis = v
			if was == Visible && v != Visible {
				c.vacate(n, old)
				// The cell clear cannot reach the pixel plane: dropping
				// the node's recorded placements is what makes the next
				// placement diff take its images off the screen.
				n.places = clearToCap(n.places)
				c.restoreUnder(old)
			} else {
				c.force(n)
			}
		}
	}
	c.focus.leaveCollapsed()
	// Paint in z-order — c.paint, which is depth-first pre-order followed
	// by the lifted overlay layer, rank-bucketed within it — forcing the
	// repaint of anything that sits ABOVE a rect somebody below just
	// painted. Both halves are load-bearing here: this parenthetical said
	// "(depth-first pre-order)" and named only the first, while the
	// forward-pass argument four lines down is sound precisely BECAUSE
	// the lifted tail comes last. The
	// forcing happens here in the loop — a Set between evaluations, never
	// inside one — so the evaluation-only-reads discipline holds. One
	// forward pass is enough: paint can only damage nodes later in
	// z-order, and by the time the loop reaches them every painter below
	// is already in c.over.
	c.frameSeq++
	c.again = clearToCap(c.again)
	c.damaged = c.damaged[:0] // retains nothing: a Rect holds no pointer
	c.paintPass()
	// A node that sees through its rect needs the cells under it as they
	// are without it. One that finds that out while painting, or that has
	// moved, was painted opaque just now; its rect is laid down again from
	// the bottom, and this time it keeps what it finds there. Bounded
	// because a pass can only add nodes whose Render changed its colors.
	for pass := 0; len(c.again) > 0 && pass < 3; pass++ {
		again := append([]*paintNode(nil), c.again...)
		c.again = clearToCap(c.again)
		c.frame.Cells.Tick()
		c.passSeq++
		for _, n := range again {
			n.back, n.backAt, n.backNew = nil, n.bounds, c.passSeq
			fillRect(c.frame.Cells, n.bounds, c.clearStyle(n))
		}
		for _, n := range again {
			c.restoreUnder(n.bounds)
		}
		c.paintPass()
	}
	// Republish the pixel plane in paint order, so the Frame handed back
	// describes the whole composition and not just what repainted. The
	// incremental emission works off the per-node lists; this is for
	// anyone holding the Frame — Frame.Flush, a test, a screenshot.
	c.frame.placements = clearToCap(c.frame.placements)
	for _, n := range c.paint {
		c.frame.placements = append(c.frame.placements, n.places...)
	}
	return c.frame, c.painted
}

// paintPass evaluates every dirty paint node once, in z-order.
func (c *Composer) paintPass() {
	// Per FRAME rather than per re-sync, so this one is not free — but it
	// is the same order as the loop immediately below that fills it, and
	// the alternative is holding every node a shrunk tree used to have
	// until the frame after it grows back.
	c.over = clearToCap(c.over)
	for _, n := range c.paint {
		// A non-paintable node is never forced from below: it has nothing
		// on screen to restore (a Hidden overlay keeps its bounds but
		// owns no pixels).
		if n.pass != c.passSeq && n.bounds.W > 0 && n.bounds.H > 0 && paintable(n.w) {
			if !cellPassthrough(n.w) && !idleDecorator(n.w) {
				for _, p := range c.over {
					if !intersects(p.bounds, n.bounds) {
						continue
					}
					// A chrome-only container's paint never touches its
					// descendants' cells — that contract is why it may
					// skip pre-clearing — so it does not force them.
					// Covered painters (leaves and containers with a
					// declared background) force everything above them.
					// A hidden node is never covered.
					if !p.covered && isAncestorOf(p, n) {
						continue
					}
					// A hidden node's evaluation writes no cells at all
					// (#508 for a leaf, #591 for a container): no
					// pre-clear, no fill and no Render, so there is
					// nothing above it to restore.
					if !paintable(p.w) {
						continue
					}
					c.force(n)
					break
				}
			}
		}
		n.node.Get() // only dirty (or just-forced) nodes execute
		if n.pass == c.passSeq {
			c.over = append(c.over, n)
			if n.listed != c.frameSeq {
				n.listed = c.frameSeq
				c.damaged = append(c.damaged, n.bounds)
			}
		}
	}
}

// onGlass reports whether n sits on a translucent background: the nearest
// visible ancestor that declares one has an alpha.
func (c *Composer) onGlass(n *paintNode) bool {
	for p := n.parent; p != nil; p = p.parent {
		if !paintable(p.w) {
			continue
		}
		if bp := backgroundProp(p.w); bp != nil {
			if col := bp.Get(); col.Set {
				return col.Translucent()
			}
		}
	}
	return false
}

// backdrop puts the cells under n back into r, as they are without n, and
// keeps them. A cell written since the frame began was written by
// something beneath n, which paints before it, so it is the new backdrop;
// every other cell still holds n's last paint and gets the kept one.
//
// It returns false, having asked for another pass, when it has nothing
// kept for r: the rect then has to be laid down from the bottom first.
func (c *Composer) backdrop(n *paintNode, r Rect) bool {
	b := c.frame.Cells
	b.TrackWrites()
	at := r
	if x1, y1 := min(r.X+r.W, b.W), min(r.Y+r.H, b.H); true {
		r.X, r.Y = max(r.X, 0), max(r.Y, 0)
		r.W, r.H = max(0, x1-r.X), max(0, y1-r.Y)
	}
	found := n.backNew == c.passSeq
	if n.backAt != at || (n.back == nil && !found) {
		n.back = nil
		c.again = append(c.again, n)
		return false
	}
	if found {
		n.back = make([]render.Cell, r.W*r.H)
	}
	for y := range r.H {
		row := n.back[y*r.W : (y+1)*r.W]
		for x := range r.W {
			if found || b.WrittenThisTick(r.X+x, r.Y+y) {
				row[x] = b.At(r.X+x, r.Y+y)
			} else {
				b.Restore(r.X+x, r.Y+y, row[x])
			}
		}
		// The two kinds of cell can meet inside a wide glyph.
		for x := range r.W + 1 {
			b.HealSeam(r.X+x, r.Y+y)
		}
		for x := range r.W {
			row[x] = b.At(r.X+x, r.Y+y)
		}
	}
	return true
}

// Size reports the cell dimensions this composition lays out into.
func (c *Composer) Size() (cols, rows int) { return c.cols, c.rows }

// Damage reports the arranged bounds of the components the most recent
// Frame repainted, in z-order — the damage-discipline number made
// visible as rectangles, one per repainted component. The slice is a
// fresh copy each call.
//
// UI goroutine only, and read it between frames (an AfterFrame hook is
// the natural place): the next Frame overwrites it. Reading it composes
// nothing and dirties nothing — it is plain bookkeeping about the frame
// that already happened.
func (c *Composer) Damage() []Rect {
	return append(make([]Rect, 0, len(c.damaged)), c.damaged...)
}

// Resize re-targets the composition at a new terminal size: a new buffer
// of that size and a forced full repaint.
//
// Everything else follows from the machinery already here. Layout runs
// unconditionally every frame, so the tree re-measures against the new
// bounds by itself; what layout cannot do is repaint clean nodes, and
// after a resize EVERY node is stale because the buffer it painted into
// is gone. Dirtying all of them through their rev sources is the same
// force-repaint the bounds sweep uses, and clearing the remembered
// bounds keeps that sweep from clearing rectangles in the new buffer
// that describe the old one.
func (c *Composer) Resize(cols, rows int) {
	if cols <= 0 || rows <= 0 || (cols == c.cols && rows == c.rows) {
		return
	}
	c.cols, c.rows = cols, rows
	c.frame.Cells = render.NewBuffer(cols, rows)
	c.frame.Caps.Cols, c.frame.Caps.Rows = cols, rows
	for _, n := range c.nodes {
		n.bounds = Rect{}
		n.back = nil // cells of the old buffer
		n.rev.Set(n.rev.Get() + 1)
	}
}

// Flush sends this frame to w: the cell spans that changed since the last
// flush, then the pixel placements that changed, all inside one
// synchronized-output bracket so the terminal presents cells and the
// images over them as a single update.
//
// A frame where nothing changed on either plane writes NOTHING — not even
// the bracket. That is the point of the whole path: an idle app costs
// zero bytes, and a keystroke costs a row.
//
// Color is encoded at the depth from SetCaps.
func (c *Composer) Flush(w io.Writer) error {
	ops, kept := c.placementOps() // before the cell flush: removals damage cells
	cells := c.flusher.Encode(nil, c.frame.Cells, c.frame.Caps.Color)
	pix, err := c.encodePlacements(c.refresh(ops, kept))

	c.lastBytes = 0
	if len(cells) == 0 && len(pix) == 0 {
		return err
	}
	out := make([]byte, 0, len(render.BeginSync)+len(cells)+len(pix)+len(render.EndSync))
	out = append(out, render.BeginSync...)
	out = append(out, cells...)
	out = append(out, pix...)
	out = append(out, render.EndSync...)
	c.lastBytes = len(out)
	if _, werr := w.Write(out); werr != nil {
		return werr
	}
	return err
}

// FlushBytes is how many bytes the last Flush wrote. It is the damage
// guarantee made countable on the wire, the way PaintedLastFrame makes it
// countable in components, and the number the byte-budget tests assert.
func (c *Composer) FlushBytes() int { return c.lastBytes }

// Invalidate forces the next Flush to repaint the whole screen and
// re-emit every placement.
//
// Call it whenever something other than this Composer may have written to
// the terminal: the alternate screen comes back blank after a child
// process has had it, so the retained buffer is right and the screen is
// wrong, and only the flush needs redoing — no component repaints.
func (c *Composer) Invalidate() { c.flusher.Invalidate() }

// Snapshot writes the ENTIRE retained buffer to w — every cell, in one
// synchronized update — without touching the incremental flush state.
//
// Flush sends differences, which is right for a terminal and useless for
// anyone asking "what does the screen look like": an automation client
// taking a styled screenshot wants the picture, not the delta since the
// last one. Pixel placements are not included; they are not cells.
func (c *Composer) Snapshot(w io.Writer) error {
	return render.Flush(w, c.frame.Cells, c.frame.Caps.Color)
}

func fillRect(b *render.Buffer, r Rect, s render.Style) {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			b.Set(x, y, ' ', s)
		}
	}
}

// vacate clears r, which n has left, to what is under it: the background of
// the nearest ancestor that still covers the cell. An ancestor that moved
// away with n does not, and painting its color there would become the
// backdrop of whatever sees through that cell.
func (c *Composer) vacate(n *paintNode, r Rect) {
	type cover struct {
		at    Rect
		style render.Style
	}
	var covers []cover
	for p := n.parent; p != nil; p = p.parent {
		if bp := backgroundProp(p.w); bp != nil && paintable(p.w) {
			b, ok := p.w.(Bounded)
			if col := bp.Get(); ok && col.Set && !col.Translucent() {
				covers = append(covers, cover{b.Bounds(), render.Style{Bg: col}})
			}
		}
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			var s render.Style
			for _, k := range covers {
				if x >= k.at.X && x < k.at.X+k.at.W && y >= k.at.Y && y < k.at.Y+k.at.H {
					s = k.style
					break
				}
			}
			c.frame.Cells.Set(x, y, ' ', s)
		}
	}
}

// restoreUnder is the reverse half of the z-ordered repaint. The forward
// pass in Frame restores what sits ABOVE a rect somebody painted; this
// restores what sat BENEATH a rect that just left the screen — a
// component turned Hidden/Collapsed, departed in a re-sync, or moved.
// Every still-visible node whose bounds intersect the vacated rect is
// force-dirtied, and the ordinary paint loop then lays them down again
// in z-order, with the forward pass keeping everything above them
// honest. CellPassthrough nodes are skipped: they neither own nor
// re-style cells, so there is nothing for the restore pass to put back.
//
// Runs outside any evaluation (from the sweeps), so the Sets here are
// the same legality as the bounds sweep's.
func (c *Composer) restoreUnder(r Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	for _, n := range c.nodes {
		if n.bounds.W <= 0 || n.bounds.H <= 0 || !paintable(n.w) {
			continue
		}
		if cellPassthrough(n.w) {
			continue
		}
		if intersects(r, n.bounds) {
			c.force(n)
		}
	}
}

// idleDecorator reports a Decorator that has nothing to put back over a
// repaint beneath it. See LiveDecorator.
func idleDecorator(w Component) bool {
	if d, ok := w.(LiveDecorator); ok {
		return !d.DecoratesNow()
	}
	_, ok := w.(Decorator)
	return ok
}

// cellPassthrough reports whether w's paint node puts nothing on the
// cell plane — the test both z-order passes use to skip a node that has
// nothing to restore and nothing to be restored.
//
// Declaring the interface is necessary but NOT sufficient, and the
// difference is not academic: a container that also declares a
// Background is FILLED by its own paint node (the backgroundProp branch
// in build, which is also what marks it `covered`), so it owns every
// cell in its bounds. Canvas is exactly that shape — a transparent
// positioning surface until an author gives it a colour — so the
// question has to be put to the INSTANCE, not to the type.
//
// Skipping a filled container leaves a permanent scar. An overlay that
// is its SIBLING clears to the nearest ancestor's background, which is
// not the filled container's, and with the container exempt from
// restoreUnder nothing repaints the vacated cells at all — zero
// components painted, the fill gone for good.
// TestCellPassthroughStopsAtADeclaredBackground pins it.
func cellPassthrough(w Component) bool {
	if _, ok := w.(CellPassthrough); !ok {
		return false
	}
	return backgroundProp(w) == nil
}

// clearStyle is what a node's rect clears TO: blank cells styled with the
// nearest visible ancestor's set background, or the terminal default when
// no ancestor declares one. Call site decides what the reads mean, as
// always: from inside a paint node's evaluation the ancestor Background
// properties become dependencies of that node; from the sweeps (vacated
// bounds, departed nodes) they are plain reads.
func (c *Composer) clearStyle(n *paintNode) render.Style {
	for p := n.parent; p != nil; p = p.parent {
		if !paintable(p.w) {
			continue // a hidden panel's background is not on screen
		}
		bp := backgroundProp(p.w)
		if bp == nil {
			continue
		}
		// A translucent one is not a color to clear to: it tints what an
		// opaque one, or the terminal, put there.
		if col := bp.Get(); col.Set && !col.Translucent() {
			return render.Style{Bg: col}
		}
	}
	return render.Style{}
}

func intersects(a, b Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func isAncestorOf(p, n *paintNode) bool {
	for a := n.parent; a != nil; a = a.parent {
		if a == p {
			return true
		}
	}
	return false
}

func visibilityOf(w Component) Visibility {
	if l := LayoutOf(w); l != nil {
		return l.Visibility
	}
	return Visible
}
