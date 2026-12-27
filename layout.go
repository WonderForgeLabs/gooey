package gooey

// The FrameworkElement layer: every component that embeds Base carries
// Layout — margin, explicit size, alignment, visibility, and grid
// attachments. Parents never call child.Measure/Arrange directly; they
// go through MeasureChild/ArrangeChild, which implement the XAML
// measure/arrange sandwich: subtract margin, honor explicit size,
// cache DesiredSize, then align the child inside its slot.

import (
	"fmt"
	"slices"

	"github.com/WonderForgeLabs/gooey/prop"
)

// Thickness is margin in cells: left, top, right, bottom.
type Thickness struct{ L, T, R, B int }

// M is a uniform thickness; MH/MV set horizontal/vertical pairs.
func M(all int) Thickness   { return Thickness{all, all, all, all} }
func MH(h, v int) Thickness { return Thickness{h, v, h, v} }

// within is what t leaves of r: never less than nothing.
func (t Thickness) within(r Rect) Rect {
	return Rect{X: r.X + t.L, Y: r.Y + t.T, W: max(0, r.W-t.L-t.R), H: max(0, r.H-t.T-t.B)}
}

type Align uint8

const (
	AlignStretch Align = iota // fill the slot (default)
	AlignStart
	AlignCenter
	AlignEnd
)

type Visibility uint8

// Visible, Hidden and Collapsed are the three ways a component can
// occupy the tree: painted and hittable, present but neither, or absent
// entirely. The per-value comments below are the contract.
const (
	Visible Visibility = iota
	// Hidden's wording travels, so changing it is not a local edit:
	// docs/architecture/composition.md restates it, and apps/wysiwyg's dock.go
	// quotes THAT file by name and in quotation marks. The prose this
	// replaced said dock.go quotes this declaration; it does not — it
	// cites docs/architecture/composition.md, which is the sentence to keep in
	// step.
	//
	// Hidden renders no content and is NOT HIT-TESTED, rather than
	// "does not paint", which is what this said. A hidden node writes
	// no cells of its own: a hidden LEAF since #508 removed its
	// pre-clear, a hidden CONTAINER since #591 removed its fill. But a
	// hidden container's Visible children still paint, and the frame a
	// node turns Hidden clears its old rect. And since #465
	// FocusManager.HitTest skips a hidden NODE, so a press over a
	// hidden button lands on whatever is beneath it. Only the node —
	// a Visible child of a Hidden parent is still hittable.
	Hidden
	// Collapsed occupies nothing and the subtree is skipped entirely.
	Collapsed
)

// Layout is the per-element layout state — the XAML FrameworkElement
// properties plus grid attached properties (Grid.Row etc. live here
// because Go has no attached-property store; the element itself is it).
type Layout struct {
	Width, Height  int // explicit size in cells; 0 = auto
	Margin         Thickness
	HAlign, VAlign Align
	Visibility     Visibility

	// Grid attached properties.
	Row, Col         int
	RowSpan, ColSpan int // 0 means 1

	// Canvas attached properties: the child's offset from the Canvas's
	// top-left corner, in cells.
	Left, Top int

	desired Size // cached by MeasureChild, margin included

	// visSrc, when non-nil, is the bound source of Visibility: the plain
	// field above becomes a per-frame cache of visSrc(). Layout and the
	// Composer's sweeps keep reading the field (plain reads, outside any
	// evaluation — exactly as before); the framework syncs it from the
	// source at defined points (MeasureChild, and the Composer's
	// visibility observers before layout). See BindVisibility.
	visSrc func() Visibility

	// styleName, when non-nil, reports the name of the element's style.
	// See BindStyleName.
	styleName func() string
}

// BindVisibility makes p the source of this element's Visibility —
// markup's Visibility="{{.ShowDetails}}" lands here, and code-behind may
// call it directly with a source or a computed. A Set on p (or on any
// dependency of a computed p) schedules a frame through the Composer's
// visibility observer, and the existing per-frame sweep then erases,
// restores, and relayouts exactly as a literal flip does; while bound,
// direct writes to the Visibility field are overwritten each frame.
//
// Bind before the tree is composed (markup does). Rebinding a composed
// element is not supported: the observer subscribed to the first source.
func (l *Layout) BindVisibility(p *prop.Property[Visibility]) {
	l.BindVisibilityFunc(p.Get)
}

// BindVisibilityBool binds Visibility to a bool property: true is
// Visible, false is Collapsed — the XAML BooleanToVisibilityConverter
// default, chosen because show/hide state in a viewmodel is almost
// always a bool. An element that should reserve its space when hidden
// binds a *prop.Property[Visibility] instead.
func (l *Layout) BindVisibilityBool(p *prop.Property[bool]) {
	l.BindVisibilityFunc(func() Visibility {
		if p.Get() {
			return Visible
		}
		return Collapsed
	})
}

// BindVisibilityFunc is the general form behind both Bind variants: get
// becomes the source of Visibility. Whether a call to get subscribes is
// decided by the CALL SITE, like every property read — the Composer's
// observer evaluates it (subscription), layout calls it plain (read).
// The field is synced immediately so a tree inspected before its first
// frame is already right.
func (l *Layout) BindVisibilityFunc(get func() Visibility) {
	l.visSrc = get
	if get != nil {
		l.Visibility = get()
	}
}

// VisibilitySource reports the bound source of Visibility, nil when the
// plain field is the whole story. The markup patch path uses it to carry
// a binding onto a rebuilt element that did not restate the attribute.
func (l *Layout) VisibilitySource() func() Visibility { return l.visSrc }

// BindStyleName records the NAME of the element's style beside the look
// the component holds: markup's Style="warn" lands here. A component draws
// a render.Style, which says how it looks and no longer why. A semantic
// client has its own look and needs the why (package serve sends it as the
// node's style token).
//
// get is a plain read: a name takes part in no layout and no paint.
func (l *Layout) BindStyleName(get func() string) { l.styleName = get }

// StyleName is the name of the element's style, or "" when it has none or
// was given a look with no name.
func (l *Layout) StyleName() string {
	if l.styleName == nil {
		return ""
	}
	return l.styleName()
}

// HasLayout is implemented by anything embedding Base.
type HasLayout interface{ LayoutProps() *Layout }

// LayoutOf returns w's Layout, or nil if it does not carry one (only
// components embedding Base do). Container authors outside this package
// need it to read a child's Visibility and attached properties, which is
// why it is exported: a panel in gooey/components has no other way to ask.
func LayoutOf(w Component) *Layout {
	if hl, ok := w.(HasLayout); ok {
		return hl.LayoutProps()
	}
	return nil
}

// L applies layout to a component in-place and returns it — the literal-
// friendly way to set layout in Go composition:
//
//	gooey.L(&Text{...}, gooey.Layout{Margin: gooey.M(1), HAlign: gooey.AlignCenter})
func L(w Component, l Layout) Component {
	if hl, ok := w.(HasLayout); ok {
		*hl.LayoutProps() = l
	}
	return w
}

// MaxLayoutDepth bounds how deep one Measure or Arrange pass will walk
// before it stops and records a LayoutFault instead of recursing.
//
// # Where the number comes from
//
// It is not a round number someone liked. Two measurements bracket it,
// both taken on this tree (issue #216):
//
// Below: the deepest component tree anything in this repository actually
// produces is 7. That is instrumented MeasureChild depth, not a reading
// of the markup — the whole test corpus of every module tops out at 7
// (apps/wysiwyg and the root module), and the deepest screen of a real
// app driven under a pty reaches 6 (apps/store). The deepest .gooey
// document in the tree nests 10 XML elements, several of which
// (<Gooey>, <Grid.Rows>, <Gooey.Resources>) are not layout nodes at all,
// which is why the static figure is the larger one. 512 is 73x the
// deepest tree that has ever been laid out here.
//
// Above: what the stack survives. An uncapped cycle through three real
// containers (Border/VStack/Grid) dies with "goroutine stack exceeds
// 1000000000-byte limit", and its own crash trace gives the cost: 688
// bytes of stack per Border+VStack+Grid turn, i.e. 229 bytes per
// MeasureChild level. So the process dies at roughly 4.4 million levels,
// and 512 levels costs about 117KB — four orders of magnitude of margin.
//
// The cap therefore does not exist to keep the stack alive; anything
// under a million would do that. It exists to make a cycle cost one
// frame instead of a gigabyte, while sitting far enough above every real
// tree that it cannot reject a document that works today.
const MaxLayoutDepth = 512

// LayoutFault is what the framework records instead of dying when a tree
// cannot be walked. It is a report, not a panic: the walk stops, the
// subtree below is left alone, and everything above it lays out and
// paints — a localized hole rather than a dead process, at the price that
// layoutPath states. Read it with Composer.LayoutFault or App.LayoutFault.
//
// A crash is the one failure this framework cannot report through its own
// error path: a stack overflow is fatal, unrecoverable, and skips
// Screen.Restore, so it takes the user's terminal modes and their unsaved
// work with it. That is why this is prevented rather than caught.
//
// A cycle is not one walk but SEVERAL, and the issue that asked for this
// (#216) named only one of them. Each of these recurses over
// ChildComponents independently, each one died on a cyclic tree, and
// every one runs on an ordinary frame or an ordinary mouse event:
//
//	Compose   — Composer.build, which runs before any layout at all.
//	Focus     — FocusManager.walk, in the same frame as Compose.
//	Measure   — MeasureChild.
//	Arrange   — ArrangeChild.
//	HitTest   — hitTest, per mouse motion event.
//	Focusable — firstFocusable, per click.
//	Render    — renderTree, the one-shot Compose path.
//
// A cycle is detected by IDENTITY and reports Depth 0. Compose, Focus,
// Focusable and Render refuse a component that the walk has already met.
// Measure and Arrange refuse one that is its own ancestor; they also count
// depth against MaxLayoutDepth, for a tree that is too deep without a repeat.
// HitTest counts depth only, and gives up the whole walk at the cap.
type LayoutFault struct {
	Phase string    // which walk stopped; see above
	At    Component // the component the walk refused to descend into
	Depth int       // the depth at which it stopped, or 0 when detected by identity
}

func (f *LayoutFault) Error() string {
	why := "this component appears more than once in the tree — a cycle, or one instance placed under two parents."
	if f.Depth > 0 {
		why = fmt.Sprintf("the component tree is deeper than MaxLayoutDepth (%d), at depth %d, and no component repeats on the way down.", MaxLayoutDepth, f.Depth)
	}
	effect := "Every component gets exactly one paint node, so its subtree was skipped here."
	switch f.Phase {
	case "Measure", "Arrange":
		effect = "Its subtree was not laid out here. Until this is fixed, a component beside it that is measured or arranged twice in one pass keeps the first result."
	case "Focus":
		effect = "Focus can reach it at its first place only, so this one is not in the focus order."
	case "Focusable":
		effect = "The search for what a click should focus had been through it already, and skipped it here."
	case "HitTest":
		why = fmt.Sprintf("the component tree is deeper than MaxLayoutDepth (%d), at depth %d: too deep, or a cycle.", MaxLayoutDepth, f.Depth)
		effect = "The whole walk was given up, so the pointer hits nothing."
	}
	return fmt.Sprintf("gooey: the %s walk stopped at %T: %s %s", f.Phase, f.At, why, effect)
}

// layoutPath is the chain of MeasureChild and ArrangeChild calls that are
// running, outermost first, and layoutFault holds the first fault since it
// was last taken.
//
// THREE BOUNDS, because each one alone leaves a hang (#506). The length is
// capped at MaxLayoutDepth, which ends each line of descent; a container that
// is its own child twice has 2^MaxLayoutDepth of them. A component that is on
// the path already is its own descendant, a cycle, and is refused there; K
// containers that all hold each other still have about e*(K-1)! paths with no
// repeat. So from the first fault until the outermost call returns,
// layoutAfterFault keeps each finished step and answers a repeat from it.
// Not before a fault: a container may measure a child twice, with different
// room, and has to get the second answer. After a fault it gets the first one,
// whatever the room, and a second Arrange is skipped. So a component beside
// the cycle can have a wrong size until the cycle is gone. The room is not in
// the key, because a cycle that changes it on each turn would never repeat.
//
// Package-level and unlocked, like every property in the framework, and
// for the same reason: layout runs on the UI goroutine and nowhere else
// (see App.Run). The normal path allocates nothing, and the scan is as long
// as the tree is deep, which is 7 for the deepest one in this repo.
var (
	layoutPath       []layoutStep
	layoutAfterFault map[layoutStep]Size // nil until a fault
	layoutFault      *LayoutFault
)

// layoutStep is one call. The phase is part of it, because a container can
// measure during Arrange, also a component that is being arranged.
type layoutStep struct {
	w       Component
	arrange bool
}

// enterLayout puts a call on the path, or refuses it with the size to answer.
// The caller defers leaveLayout only when ok is true.
func enterLayout(phase string, w Component) (answer Size, ok bool) {
	step := layoutStep{w, phase == "Arrange"}
	if layoutAfterFault != nil { // a lookup in a nil map is not free
		if answer, done := layoutAfterFault[step]; done {
			return answer, false
		}
	}
	if slices.Contains(layoutPath, step) {
		noteIdentityFault(phase, w)
	} else if len(layoutPath) >= MaxLayoutDepth {
		noteLayoutFaultAt(phase, w, len(layoutPath)+1)
	} else {
		layoutPath = append(layoutPath, step)
		return Size{}, true
	}
	if layoutAfterFault == nil {
		layoutAfterFault = make(map[layoutStep]Size)
	}
	return Size{}, false
}

// leaveLayout takes the innermost call off the path. size is what it
// answered, for a Measure.
func leaveLayout(size *Size) {
	last := len(layoutPath) - 1
	if layoutAfterFault != nil {
		layoutAfterFault[layoutPath[last]] = *size
	}
	layoutPath[last] = layoutStep{}
	layoutPath = layoutPath[:last]
	if last == 0 {
		layoutAfterFault = nil
	}
}

// TakeLayoutFault returns the fault recorded since the last call and
// clears it, so a runaway reports once rather than once per level.
// Composer.Frame calls it; app code reads Composer.LayoutFault instead.
func TakeLayoutFault() *LayoutFault {
	f := layoutFault
	layoutFault = nil
	return f
}

// noteIdentityFault is the identity-detected half: a walk met a component
// that it had already met. Depth is 0, see LayoutFault.
//
// Both keep the FIRST fault of a pass. A later one is no more informative,
// and a runaway then allocates one record, not one per level.
func noteIdentityFault(phase string, w Component) {
	if layoutFault == nil {
		layoutFault = &LayoutFault{Phase: phase, At: w}
	}
}

// noteLayoutFaultAt is the half detected by depth.
func noteLayoutFaultAt(phase string, w Component, depth int) {
	if layoutFault == nil {
		layoutFault = &LayoutFault{Phase: phase, At: w, Depth: depth}
	}
}

// LateArranger is a component whose placement depends on the bounds of
// components that are not its children, so on siblings that layout may not
// have reached yet. It calls DeferArrange from its Arrange and places its
// children in ArrangeLate, when the whole tree has bounds.
//
// AdornmentLayer and ToastHost are the two. Before this they read those
// bounds in Arrange itself, and a host declared before its target read the
// bounds of the previous frame, or none (#514).
type LateArranger interface {
	Component
	ArrangeLate()
}

// lateArrange is the pass in progress's queue. Package-level like
// layoutPath, and for the same reason.
var lateArrange []LateArranger

// DeferArrange asks for w.ArrangeLate at the end of the layout pass in
// progress: the same frame, before anything paints. Late arrangers run in
// the order they asked, and asking twice in one pass is asking once.
func DeferArrange(w LateArranger) {
	for _, q := range lateArrange {
		if q == w {
			return
		}
	}
	lateArrange = append(lateArrange, w)
}

// layoutTree is one whole layout pass, for both paint paths.
func layoutTree(root Component, cols, rows int) {
	// A pass that panicked and was recovered (serve closes one session and
	// keeps the others) leaves its queue behind, and those components are
	// not in this tree.
	lateArrange = clearToCap(lateArrange)
	slot := rootSlot(root, cols, rows)
	root.Measure(Size{slot.W, slot.H})
	root.Arrange(slot)
	for i := 0; i < len(lateArrange); i++ { // ArrangeLate may add to it
		lateArrange[i].ArrangeLate()
	}
	lateArrange = clearToCap(lateArrange)
}

// rootSlot is the rect a tree's root is measured and arranged in: the
// screen, less the root's own margin (#808).
//
// The margin is ALL the root gets of what MeasureChild and ArrangeChild do.
// It has no parent whose slot it could be a part of, so it fills the
// screen: an explicit size, an alignment and a visibility on it still do
// nothing (collectPaint has the visibility half).
func rootSlot(root Component, cols, rows int) Rect {
	screen := Rect{0, 0, cols, rows}
	if l := LayoutOf(root); l != nil {
		return l.Margin.within(screen)
	}
	return screen
}

// MeasureChild measures w within avail, applying margin, explicit
// size, and visibility, and caches the resulting desired size
// (margin included) — the XAML Measure pass.
//
// It refuses a component that is already being measured further up, which is
// a cycle, and a depth past MaxLayoutDepth. It then records a LayoutFault and
// returns a zero size. See layoutPath.
//
// leaveLayout is DEFERRED rather than written at each return, and that
// is a priced decision, not a reflex. A deferred call runs during panic
// unwinding, so a container that panics mid-measure cannot leave its
// step on the path and make every later frame report a phantom fault —
// and that path is reachable rather than theoretical: Bridge.round
// (control/bridge.go) recovers a panic from a control-plane closure and
// lets the process keep running, and ItemsView.Validate measures a
// throwaway row from exactly there. App.Run's recover re-panics, so it
// is not the one that matters.
//
// The price, measured by BenchmarkMeasureChildDepth7: about 13ns per call, 0
// allocations. Keeping the path costs 7ns of that over a bare counter. On a
// 200-component tree it is under 3 microseconds per frame.
func MeasureChild(w Component, avail Size) (size Size) {
	if answer, ok := enterLayout("Measure", w); !ok {
		return answer
	}
	defer leaveLayout(&size)
	l := LayoutOf(w)
	if l == nil {
		return w.Measure(avail)
	}
	if l.visSrc != nil {
		// Sync the field from the bound source. Layout runs outside any
		// evaluation context, so this records no dependency — change
		// notification is the Composer's visibility observer's job; this
		// keeps the one-shot Compose path and every direct field reader
		// (panels, focus, hit-testing) correct without touching them.
		l.Visibility = l.visSrc()
	}
	if l.Visibility == Collapsed {
		l.desired = Size{}
		return Size{}
	}
	inner := Size{
		W: max(0, avail.W-l.Margin.L-l.Margin.R),
		H: max(0, avail.H-l.Margin.T-l.Margin.B),
	}
	if l.Width > 0 {
		inner.W = min(l.Width, inner.W)
	}
	if l.Height > 0 {
		inner.H = min(l.Height, inner.H)
	}
	m := w.Measure(inner)
	if l.Width > 0 {
		m.W = l.Width
	}
	if l.Height > 0 {
		m.H = l.Height
	}
	l.desired = Size{
		W: min(m.W+l.Margin.L+l.Margin.R, avail.W),
		H: min(m.H+l.Margin.T+l.Margin.B, avail.H),
	}
	return l.desired
}

// ArrangeChild places w inside slot, applying margin and alignment —
// the XAML Arrange pass. Stretch fills the slot; other alignments use
// the measured desired size.
//
// It carries the same two bounds as MeasureChild. The issue
// filed for this asked whether Arrange needed it too, having only
// observed the crash in Measure; it does — a cycle arranges exactly as
// far as it measures, and an Arrange-only cycle (a container that
// arranges a child it never measured, which components.go documents as
// reachable) dies the same way.
func ArrangeChild(w Component, slot Rect) {
	if _, ok := enterLayout("Arrange", w); !ok {
		return
	}
	defer leaveLayout(&Size{})
	l := LayoutOf(w)
	if l == nil {
		w.Arrange(slot)
		return
	}
	if l.Visibility == Collapsed {
		w.Arrange(Rect{slot.X, slot.Y, 0, 0})
		return
	}
	content := l.Margin.within(slot)
	dw := max(0, l.desired.W-l.Margin.L-l.Margin.R)
	dh := max(0, l.desired.H-l.Margin.T-l.Margin.B)
	final := content
	if l.HAlign != AlignStretch || l.Width > 0 {
		final.W = min(dw, content.W)
		switch l.HAlign {
		case AlignCenter:
			final.X += (content.W - final.W) / 2
		case AlignEnd:
			final.X += content.W - final.W
		}
	}
	if l.VAlign != AlignStretch || l.Height > 0 {
		final.H = min(dh, content.H)
		switch l.VAlign {
		case AlignCenter:
			final.Y += (content.H - final.H) / 2
		case AlignEnd:
			final.Y += content.H - final.H
		}
	}
	w.Arrange(final)
}

// paintable reports whether w's Render runs (Visible only). The
// pre-clear and the fill are gated on it too, so a non-Visible node's
// own paint node writes no cells: #508 gated a hidden LEAF's clear, and
// #591 a hidden CONTAINER's fill. The cells a node leaves behind when it
// turns Hidden are the visibility sweep's job, not its paint node's.
// Review of #458 round 14 found an older form of this sentence false,
// because the composer then cleared a hidden leaf and filled a hidden
// container. Collapsed contributes nothing, because its bounds are
// zero. See Hidden's own
// contract in the Visibility const block; this function is what hitTest
// reads, so the two planes ask the visibility question the same way.
func paintable(w Component) bool {
	l := LayoutOf(w)
	return l == nil || l.Visibility == Visible
}
