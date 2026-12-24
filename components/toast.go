package components

import (
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// DefaultToastDuration is how long a toast stays up when neither the
// host nor the Show call says otherwise.
const DefaultToastDuration = 3 * time.Second

const (
	// ToastTextKey is the value Show and ShowFor fill with their message,
	// so one template serves both entry points: a template that binds
	// {{.Text}} shows a Show(msg) toast the same way it shows a ShowWith
	// toast that supplied Text.
	ToastTextKey = "Text"
	// ToastDismissKey is the built-in command every toast's values carry:
	// running it takes that toast down. It is reserved — a value supplied
	// under this key is replaced — so a template's close button can bind
	// Click="{{._dismiss}}" and trust what it gets.
	ToastDismissKey = "_dismiss"
	// ToastUnfocusKey is the built-in command that gives focus back to
	// whatever had it before focus entered the toasts, and leaves the
	// toast up. Reserved like ToastDismissKey. It is not bound to any key:
	// a template that wants esc to leave the toast says so with a scoped
	// binding, <KeyBinding Gesture="esc" Command="{{._unfocus}}"/>, which
	// fires only while focus is inside that toast. Binding esc to
	// {{._dismiss}} instead closes the toast; the choice is the template's.
	ToastUnfocusKey = "_unfocus"
)

// ToastCorner is the corner of the host's rectangle the toasts stack in.
// The zero value is the top-right corner, which is where toasts went
// before the host could be told otherwise.
type ToastCorner uint8

const (
	ToastTopRight ToastCorner = iota
	ToastTopLeft
	ToastBottomRight
	ToastBottomLeft
)

// ToastCornerNames are the markup spellings of the corners, in constant
// order.
var ToastCornerNames = []string{"TopRight", "TopLeft", "BottomRight", "BottomLeft"}

// ParseToastCorner reads a markup corner name.
func ParseToastCorner(s string) (ToastCorner, bool) {
	for i, n := range ToastCornerNames {
		if n == s {
			return ToastCorner(i), true
		}
	}
	return 0, false
}

func (c ToastCorner) bottom() bool { return c == ToastBottomRight || c == ToastBottomLeft }
func (c ToastCorner) left() bool   { return c == ToastTopLeft || c == ToastBottomLeft }

// ToastStack is the order of the toasts within their stack. The stack
// itself is always anchored to the corner's edge; this says which end of
// it the newest toast is at.
type ToastStack uint8

const (
	// ToastStackDown puts each new toast BELOW the ones already up — the
	// oldest at the top. At a top corner the stack grows away from the
	// edge, which is what the host always did; at a bottom corner the
	// newest sits on the bottom edge and pushes the older ones up.
	ToastStackDown ToastStack = iota
	// ToastStackUp puts each new toast ABOVE the ones already up.
	ToastStackUp
)

// ToastStackNames are the markup spellings of the stack orders.
var ToastStackNames = []string{"Down", "Up"}

// ParseToastStack reads a markup stack order.
func ParseToastStack(s string) (ToastStack, bool) {
	for i, n := range ToastStackNames {
		if n == s {
			return ToastStack(i), true
		}
	}
	return 0, false
}

// ToastFactory builds one toast's content from that toast's own values.
// It is the toast's counterpart of ItemFactory, and a markup
// <ToastHost.ToastTemplate> becomes one through the same row machinery an
// <ItemsView.ItemTemplate> does.
//
// The values are a copy of the caller's with ToastDismissKey and
// ToastUnfocusKey added; their actions are passed through unwrapped.
// wrap makes an action dismiss the toast after it runs. The factory
// applies it where the user INVOKES something — a button's Click, a key
// binding — and not where a component reports a change or a tick: a
// TextBox's Changed fires on every keystroke and a Timer's Tick on its
// own, and wrapping those would close the toast before anyone could use
// it. A markup <ToastHost.ToastTemplate> does exactly this through
// Context.InvokeCommand. Wrapping an action twice wraps it once.
type ToastFactory func(values map[string]any, wrap func(gooey.Action) gooey.Action) (gooey.Component, error)

// ToastHost is the notification layer: a transparent overlay that paints
// above the page and above any open popup, wherever it is declared. Show
// stacks a transient message in a corner of the host (the top-right one
// unless Corner says otherwise); an auto-dismiss timer takes it down
// again, and the Composer's restore pass repaints whatever the toast was
// covering.
//
// "PLACE IT AS THE LAST CHILD OF THE ROOT" is what this used to say, and
// it stopped being either necessary or sufficient. #437 lifted overlays
// out of document order into a layer of their own, so position no longer
// decides; and because only popup surfaces adopted the marker, a
// ToastHost declared last still landed BENEATH every open dropdown —
// #439, where a toast raised while a menu was open was simply not seen.
// It is an OverlayRanker now, at OverlayRankToast, which is above popups
// unconditionally. Declaration position is free.
//
// The host paints nothing and declares no background, so a page that
// never shows a toast pays nothing for hosting the layer. Each toast is
// an ordinary child, realized through the same Dynamic re-sync a list
// uses: showing one paints it, dismissing one repaints exactly the
// components its rectangle was covering.
//
// A TOAST CAN BE SHAPED. Without a Template a toast is the one-row
// reverse-video bar it always was. With one — <ToastHost.ToastTemplate>
// in markup — each toast is the template built against that toast's own
// values (ShowWith), and those values carry the toast's commands: the
// built-in ToastDismissKey, plus whatever actions the caller passed, each
// of which takes the toast down after it runs. The decision record is
// docs/specs/2026-12-21-actionable-toasts.md.
//
// Auto-dismiss is the Timer discipline. The host is a Startable; its
// goroutines never touch the property graph — they post the dismissal
// to the UI loop and exit — and the stop func closes AND joins them, so
// after Composer.Close no post can ever arrive. A host that was never
// started (no dispatcher) still shows toasts; they simply do not expire
// on their own. A toast's timer PAUSES while the pointer is on it or
// focus is inside it, and resumes with the time it had left.
type ToastHost struct {
	gooey.Base
	// Duration is the default lifetime Show and ShowWith use. Zero means
	// DefaultToastDuration; negative means sticky — toasts stay until
	// Dismiss.
	Duration time.Duration
	// Style is applied to the plain bar toasts this host shows. The zero
	// value paints reverse-video, which reads as a toast at any color
	// depth. A templated toast draws its own chrome and ignores it.
	Style render.Style
	// Template, when set, builds every toast's content from its values.
	// Nil keeps the plain bar.
	Template ToastFactory
	// Corner is where the stack sits; the zero value is the top-right.
	Corner ToastCorner
	// Inset is the gap between the stack and the host's edges, in cells.
	// The two edges that meet at Corner move the stack; the other two
	// narrow the room a toast may take.
	Inset gooey.Thickness
	// Stack orders the toasts within the stack; the zero value puts the
	// newest below the rest.
	Stack ToastStack
	// MaxVisible caps how many toasts are up at once: showing one more
	// dismisses the oldest first. Zero means no cap.
	MaxVisible int

	toasts    []*Toast
	structure func()
	// One dismissal per running stretch of each toast, all cancelled
	// together — gooey.Delays owns the close-and-join contract this used
	// to spell out by hand. A pause cannot cancel one delay, so it bumps
	// the toast's generation instead and the stale delay posts a no-op:
	// Tooltip's shape for the same problem.
	delays gooey.Delays

	// Arrange's scratch for pinned toasts (see splitPinned), kept on the
	// host because layout runs every frame and a sticky pinned toast
	// would otherwise allocate on every one. Each is refilled per
	// Arrange; the slices are cleared to cap and the maps emptied, so a
	// dismissed toast or a removed target is not kept alive.
	pinStack   []*Toast
	pinned     []*Toast
	pinPlaced  []gooey.Rect
	pinBase    map[gooey.Component]gooey.Rect // pinnable targets, as found
	pinAnchors map[gooey.Component]gooey.Rect // grown by each toast placed
	pinRefused map[gooey.Component]bool       // unpinnable targets

	mgr *gooey.FocusManager
	// returnTo is what held focus before it entered the layer; inside is
	// whether focus was in the layer at the last notification, and last
	// is what held it then. last is how a focus MOVE is told apart from
	// focus that LANDED — see InputStateChanged.
	returnTo gooey.Component
	inside   bool
	last     gooey.Component
	jumping  bool

	// The conditions FocusCommand and DismissAllCommand are gated on,
	// kept current by refresh on every show and dismissal. Created on
	// first use, so a host nobody asks for a command pays nothing.
	canFocus *prop.Property[bool]
	anyUp    *prop.Property[bool]

	now func() time.Time // nil means time.Now; a seam for tests
	// kids is ChildComponents' answer, kept because the hit walk asks on
	// every uncaptured motion event (#513). A change to toasts drops it and
	// never edits it, so a walk that holds the old one is not disturbed.
	kids []gooey.Component
}

// OverlaysPage and OverlayRank put the host above the page and above any
// open popup.
//
// ABOVE POPUPS SPECIFICALLY, and that is the whole ranking argument in
// one case: a toast is a notification the user did not ask for and
// cannot re-request. Hidden behind a dropdown they opened, it is not
// merely delayed — nothing will tell them it happened. A dropdown, by
// contrast, is something they are looking at on purpose and can dismiss.
func (h *ToastHost) OverlaysPage()    {}
func (h *ToastHost) OverlayRank() int { return gooey.OverlayRankToast }

func (h *ToastHost) ChildComponents() []gooey.Component {
	if h.kids == nil && len(h.toasts) > 0 {
		h.kids = make([]gooey.Component, len(h.toasts))
		for i, t := range h.toasts {
			h.kids[i] = t.surface()
		}
	}
	return h.kids
}

// SetStructureHook receives the composition's structural-change hook —
// showing and dismissing are child-set changes, the same seam a
// virtualized list uses (see gooey.Dynamic).
func (h *ToastHost) SetStructureHook(fn func()) { h.structure = fn }

// SetFocusManager receives the input tree the host is in: jumping into a
// toast and giving focus back are both SetFocus calls on it.
func (h *ToastHost) SetFocusManager(m *gooey.FocusManager) { h.mgr = m }

// Start arms auto-dismissal: post is the only path back to the UI loop,
// and the returned stop closes the gate and joins every timer goroutine
// still in flight — once stop returns, no further dismissals arrive.
func (h *ToastHost) Start(post func(func())) func() { return h.delays.Start(post) }

func (h *ToastHost) defaultDuration() time.Duration {
	if h.Duration == 0 {
		return DefaultToastDuration
	}
	return h.Duration
}

func (h *ToastHost) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

// ToastOption adjusts one toast at Show time. Near is the one there is.
type ToastOption func(*Toast)

// Near pins the toast to target instead of stacking it in the host's
// corner (#642). It goes below target, left-aligned with it, or above
// when there is no room below (PlacePopup), and follows target as it
// moves. Toasts pinned to one target do not overlap: each goes beyond
// the ones already there. Pinned toasts are placed after the corner
// stack, oldest first, and one that would cover a toast already placed
// (in the stack, or pinned to another target) goes above its target
// instead when that side is free. The host only flips: with both sides
// taken the toast stays below and overlaps, and a later toast paints
// over an earlier one.
//
// Only placement differs. A pinned toast has the same template, timer,
// pause, focus and pointer rules as any other, and counts toward
// MaxVisible.
//
// While target cannot be pinned to — it left the tree, it or an
// ancestor is Hidden or Collapsed, or it is arranged to nothing — the
// toast is in the corner stack, and it pins again when target is back.
// Asked every frame, when the whole tree has bounds (ArrangeLate), so the
// host can be declared before or after target. Near(nil) is the
// corner, so a caller with an optional target needs no branch.
func Near(target gooey.Component) ToastOption {
	return func(t *Toast) { t.near = target }
}

// Show puts msg up for the host's default duration and returns the
// toast, which Dismiss takes down early.
func (h *ToastHost) Show(msg string, opts ...ToastOption) *Toast {
	return h.ShowFor(msg, h.defaultDuration(), opts...)
}

// ShowFor puts msg up for d. A non-positive d makes the toast sticky.
// With a Template, msg is the toast's ToastTextKey value.
// UI goroutine only, like everything that reaches the tree.
func (h *ToastHost) ShowFor(msg string, d time.Duration, opts ...ToastOption) *Toast {
	return h.ShowWithFor(map[string]any{ToastTextKey: msg}, d, opts...)
}

// ShowWith puts a toast up for the host's default duration, built from
// values — see ShowWithFor.
func (h *ToastHost) ShowWith(values map[string]any, opts ...ToastOption) *Toast {
	return h.ShowWithFor(values, h.defaultDuration(), opts...)
}

// ShowWithFor puts a toast up for d (non-positive: sticky) with its own
// values. With a Template the toast is the template built against them;
// without one it is the plain bar, showing values[ToastTextKey] when that
// is a string.
//
// The toast's values are a copy of values plus ToastDismissKey and
// ToastUnfocusKey; the caller's map is not modified. Its actions are not
// wrapped here: the template wraps the ones the user invokes (see
// ToastFactory), so an action bound to a Click dismisses the toast after
// it runs and one bound to a Changed does not.
//
// A template that fails to build does not fail the call: the toast falls
// back to the plain bar and shows the error, which Toast.Err also
// returns. A toast that silently did not appear would be the worse
// failure — nothing else would ever say so.
//
// Showing one more toast than MaxVisible allows dismisses the oldest.
// A toast never takes focus on its own; FocusCommand, bound to a key by
// the app, is how a user reaches one from the keyboard.
func (h *ToastHost) ShowWithFor(values map[string]any, d time.Duration, opts ...ToastOption) *Toast {
	t := &Toast{Style: h.Style, host: h, remaining: d}
	for _, o := range opts {
		o(t)
	}
	vals := make(map[string]any, len(values)+2)
	for k, v := range values {
		vals[k] = v
	}
	vals[ToastDismissKey] = gooey.Command(func() { h.Dismiss(t) })
	vals[ToastUnfocusKey] = keepOpen{gooey.Command(func() { h.ReturnFocus() })}
	if s, ok := values[ToastTextKey].(string); ok {
		t.Text = s
	}
	if h.Template != nil {
		content, err := h.Template(vals, t.wrap)
		switch {
		case err != nil:
			t.err = err
			t.Text = "toast: " + err.Error()
		case content != nil:
			t.view = &toastView{content: content, kids: []gooey.Component{content},
				bg: prop.NewSource(render.Color{})}
		}
	}
	h.toasts = append(h.toasts, t)
	h.kids = nil
	for h.MaxVisible > 0 && len(h.toasts) > h.MaxVisible {
		h.Dismiss(h.toasts[0])
	}
	h.refresh()
	if h.structure != nil {
		h.structure()
	}
	h.run(t)
	return t
}

// Dismiss takes a toast down. It is idempotent — the auto-dismiss timer
// and a manual dismissal may race onto the UI loop, and the second one
// must find nothing to do.
//
// A toast that held focus gives it back on the way out, to whatever had
// it before focus entered the layer — or, when that is gone, to the
// first focus stop outside the layer.
func (h *ToastHost) Dismiss(t *Toast) {
	for i, x := range h.toasts {
		if x == t {
			// Asked BEFORE the splice: the input tree keeps the toast's
			// subtree until the next re-sync, and focus inside it is
			// exactly what has to move.
			focused := h.focusIn(t)
			h.toasts = append(h.toasts[:i], h.toasts[i+1:]...)
			h.kids = nil
			// The delete-splice shortens len and leaves the old last
			// element in the vacated slot, so a host that peaked at N
			// concurrent toasts kept up to N *Toast — each with a
			// gooey.Base, a render.Style and a Delays closure — alive
			// for the host's lifetime. Exactly what this PR's own
			// clear-to-cap invariant forbids, in the one spelling the
			// guard could not see. Raised in review of #456.
			clear(h.toasts[len(h.toasts):cap(h.toasts)])
			t.gen++ // a pending expiry for it is now stale
			h.refresh()
			if focused {
				h.giveFocusBack()
			}
			if h.structure != nil {
				h.structure()
			}
			return
		}
	}
}

// run starts a running stretch of t's timer: it expires remaining from
// now unless a pause or the dismissal bumps the generation first.
// Delays.After declines a non-positive d and an unstarted group on its
// own, which is the sticky toast and the no-dispatcher case.
func (h *ToastHost) run(t *Toast) {
	t.gen++
	t.since = h.clock()
	gen := t.gen
	h.delays.After(t.remaining, func() {
		if t.gen == gen {
			h.Dismiss(t)
		}
	})
}

// pause stops t's timer and keeps what was left of it.
func (h *ToastHost) pause(t *Toast) {
	t.paused = true
	t.gen++
	if t.remaining > 0 {
		// At least a nanosecond: a stretch that ran out while its expiry
		// was still on its way to the UI loop has just had that expiry
		// made stale, so it must still be timed when it resumes — and a
		// non-positive remaining would read as sticky.
		t.remaining = max(t.remaining-h.clock().Sub(t.since), time.Nanosecond)
	}
}

// syncPauses pauses every toast the pointer is on or focus is inside, and
// resumes every other paused one.
func (h *ToastHost) syncPauses() {
	for _, t := range h.toasts {
		// Never for a clipped toast: it has no cell for the pointer to
		// leave, so nothing would resume it.
		hold := !t.clipped && (h.pointerOn(t) || h.focusIn(t))
		switch {
		case hold && !t.paused:
			h.pause(t)
		case !hold && t.paused:
			t.paused = false
			h.run(t)
		}
	}
}

func (h *ToastHost) pointerOn(t *Toast) bool {
	if h.mgr == nil {
		return false
	}
	p, seen := h.mgr.Pointer()
	if !seen {
		return false
	}
	b := t.surfaceBounds()
	return p.X >= b.X && p.Y >= b.Y && p.X < b.X+b.W && p.Y < b.Y+b.H
}

func (h *ToastHost) focusIn(t *Toast) bool {
	if h.mgr == nil {
		return false
	}
	f := h.mgr.Focused()
	return f != nil && h.mgr.Within(t.surface(), f)
}

// InputStateChanged is the FocusManager's notification that focus moved
// or the pointer reached a new cell (gooey.InputStateWatcher). It does
// three things: pauses and resumes timers, remembers what to give focus
// back to, and refuses focus that LANDED in the layer rather than being
// moved there.
//
// The last is what keeps "a toast never takes focus on its own" true.
// Focus enters a toast legitimately three ways — FocusNewest, a
// press on the toast, or a move from the component that held focus (tab,
// an arrow, an app's SetFocus) — and the third is recognisable because
// the FocusManager's previous focus is the component this host last saw
// focused. What is left is the framework PLACING focus: the first focus
// stop of a new input tree, or of a re-sync whose focused component
// vanished. Focus order is tree order, so a host declared before the page
// has its toasts' buttons first, and either of those would hand a
// notification the keyboard. Such focus is moved to the first stop
// outside the layer.
func (h *ToastHost) InputStateChanged() {
	if h.mgr == nil {
		return
	}
	f := h.mgr.Focused()
	in := f != nil && h.mgr.Within(h, f)
	if in && !h.inside {
		prev := h.mgr.PreviouslyFocused()
		moved := h.jumping || h.pointerOnAny() || (h.last != nil && prev == h.last)
		if !moved && h.focusOutside() {
			return // the move re-entered this method, which settled the state
		}
		if prev != nil && !h.mgr.Within(h, prev) {
			h.returnTo = prev
		}
	}
	if !in {
		h.returnTo = nil
	}
	h.inside, h.last = in, f
	h.syncPauses()
	h.leaveClipped()
}

// leaveClipped takes focus out of a toast that Arrange clipped: back to the
// page, else to the newest toast the user can see, else to nothing, because
// a button nobody can see must not run on enter.
//
// Arrange calls it when a toast is pushed out. InputStateChanged calls it
// because a re-sync that finds nothing focused picks the first focus stop,
// and that can be in a clipped toast. A toast shown this frame joins the
// input tree with that re-sync, so it is also when focus reaches it.
func (h *ToastHost) leaveClipped() {
	for _, t := range h.toasts {
		if t.clipped && h.focusIn(t) {
			if !h.giveFocusBack() && !h.FocusNewest() {
				h.mgr.ClearFocus()
			}
			return
		}
	}
}

func (h *ToastHost) pointerOnAny() bool {
	for _, t := range h.toasts {
		if h.pointerOn(t) {
			return true
		}
	}
	return false
}

// giveFocusBack is esc's answer and a focused dismissal's: the component
// that held focus before it entered the layer, or the first stop outside
// the layer when that one is gone.
func (h *ToastHost) giveFocusBack() bool {
	if h.mgr == nil {
		return false
	}
	if h.returnTo != nil && h.mgr.SetFocus(h.returnTo) {
		return true
	}
	return h.focusOutside()
}

// focusOutside focuses the first focus stop that is not in the layer —
// the default a fresh input tree would pick, minus the toasts.
func (h *ToastHost) focusOutside() bool {
	for _, o := range h.mgr.Order() {
		if !h.mgr.Within(h, o) {
			return h.mgr.SetFocus(o)
		}
	}
	return false
}

// FocusNewest moves focus to the first focus stop of the newest toast
// that has one, and reports whether it did. It is the action behind
// FocusCommand. A toast shown since the last frame is not in the input
// tree yet, so it is found from the next frame on.
func (h *ToastHost) FocusNewest() bool {
	if h.mgr == nil {
		return false
	}
	order := h.mgr.Order()
	for i := len(h.toasts) - 1; i >= 0; i-- {
		if h.toasts[i].clipped {
			continue
		}
		s := h.toasts[i].surface()
		for _, o := range order {
			if h.mgr.Within(s, o) {
				h.jumping = true
				ok := h.mgr.SetFocus(o)
				h.jumping = false
				return ok
			}
		}
	}
	return false
}

// FocusCommand is FocusNewest as a conditional command, for an app to
// bind to whatever key it likes:
//
//	ctx.Values["FocusToasts"] = toasts.FocusCommand()
//	<KeyBinding Gesture="alt+n" Command="{{.FocusToasts}}"/>
//
// The host claims no key of its own: a toast is a component like any
// other, and keys are the page's to assign. The condition is "a toast
// with a focus stop is up", so while none is the binding does not match,
// the key is not consumed and it keeps whatever other meaning it has; a
// Button bound to the same command greys out on its own.
func (h *ToastHost) FocusCommand() gooey.Action {
	return gooey.NewCommand(func() { h.FocusNewest() }).When(h.focusable())
}

// DismissAll takes every toast down, giving focus back if one held it.
func (h *ToastHost) DismissAll() {
	for len(h.toasts) > 0 {
		h.Dismiss(h.toasts[len(h.toasts)-1])
	}
}

// DismissAllCommand is DismissAll as a command, enabled while any toast
// is up.
func (h *ToastHost) DismissAllCommand() gooey.Action {
	return gooey.NewCommand(h.DismissAll).When(h.up())
}

// ReturnFocus gives focus back to whatever had it before focus entered
// the toasts, or to the first focus stop outside them when that is gone,
// and leaves every toast up. It does nothing while focus is outside the
// toasts. Every toast's values carry it as ToastUnfocusKey.
func (h *ToastHost) ReturnFocus() bool {
	if h.mgr == nil {
		return false
	}
	if f := h.mgr.Focused(); f == nil || !h.mgr.Within(h, f) {
		return false
	}
	return h.giveFocusBack()
}

func (h *ToastHost) focusable() *prop.Property[bool] {
	if h.canFocus == nil {
		h.canFocus = prop.NewSource(h.anyFocusStop())
	}
	return h.canFocus
}

func (h *ToastHost) up() *prop.Property[bool] {
	if h.anyUp == nil {
		h.anyUp = prop.NewSource(len(h.toasts) > 0)
	}
	return h.anyUp
}

// refresh brings the two command conditions up to date. Only conditions
// somebody asked for exist, so this is free for a host nobody binds.
func (h *ToastHost) refresh() {
	if h.canFocus != nil {
		h.canFocus.Set(h.anyFocusStop())
	}
	if h.anyUp != nil {
		h.anyUp.Set(len(h.toasts) > 0)
	}
}

// anyFocusStop reports whether some toast's content holds a component
// that accepts focus. It walks the toasts' own subtrees rather than the
// input tree, which lags a show by one frame.
func (h *ToastHost) anyFocusStop() bool {
	for _, t := range h.toasts {
		if !t.clipped && hasFocusStop(t.surface()) {
			return true
		}
	}
	return false
}

func hasFocusStop(w gooey.Component) bool {
	if f, ok := w.(gooey.Focusable); ok && f.AcceptsFocus() {
		return true
	}
	if c, ok := w.(gooey.Container); ok {
		for _, k := range c.ChildComponents() {
			if hasFocusStop(k) {
				return true
			}
		}
	}
	return false
}

// Measure fills its slot — the host is a positioning surface over the
// whole page, like Canvas.
func (h *ToastHost) Measure(avail gooey.Size) gooey.Size {
	room := gooey.Size{
		W: max(0, avail.W-h.Inset.L-h.Inset.R),
		H: max(0, avail.H-h.Inset.T-h.Inset.B),
	}
	for _, t := range h.toasts {
		// Uncollapsed first, or a clipped toast measures 0x0 and Arrange
		// takes that as a toast that fits.
		t.collapse(false)
		t.want = gooey.MeasureChild(t.surface(), room)
	}
	return avail
}

// Arrange leaves the toasts to ArrangeLate: a Near target declared after
// the host has no bounds for this frame yet.
func (h *ToastHost) Arrange(b gooey.Rect) {
	h.Base.Arrange(b)
	gooey.DeferArrange(h)
}

// ArrangeLate places each pinned toast against its target (see Near) and
// stacks the rest in Corner, Inset from the host's edges, in Stack
// order. The stack is anchored to the corner's edge, so at a bottom
// corner it is laid out upward from there.
//
// When the corner stack is taller than the host, the newest toasts that
// fit are placed and the older ones are clipped: collapsed, so they paint
// nothing and tab skips them, and skipped by FocusNewest and
// FocusCommand's condition. A toast placed outside the host could not be
// clicked, since the hit walk prunes on the host's bounds, yet it would
// still hold the keyboard and pause its timer. A toast that holds focus
// when newer ones push it out gives it back, for the same reason. A
// clipped toast keeps its timer and comes back once there is room again.
// A pinned toast is never clipped: PlacePopup already keeps it inside the
// host.
func (h *ToastHost) ArrangeLate() {
	b := h.Bounds()
	area := gooey.Rect{
		X: b.X + h.Inset.L, Y: b.Y + h.Inset.T,
		W: max(0, b.W-h.Inset.L-h.Inset.R), H: max(0, b.H-h.Inset.T-h.Inset.B),
	}
	stack, changed := h.splitPinned()
	total, clipped := 0, false
	for i := len(stack) - 1; i >= 0; i-- {
		t := stack[i]
		was := t.clipped
		t.clipped = clipped || total+t.height() > area.H
		clipped = t.clipped
		if !t.clipped {
			total += t.height()
		}
		if t.clipped {
			t.collapse(true)
			gooey.ArrangeChild(t.surface(), gooey.Rect{X: area.X, Y: area.Y})
		}
		changed = changed || was != t.clipped
	}
	if changed {
		// Only on a change: prop.Set does not compare, and each Set
		// repaints whatever reads the condition.
		h.refresh()
	}
	y := area.Y
	if h.Corner.bottom() {
		y = area.Y + area.H - total
	}
	n := len(stack)
	for i := range n {
		t := stack[i]
		if h.Stack == ToastStackUp {
			t = stack[n-1-i]
		}
		if t.clipped {
			continue
		}
		w := min(t.wantWidth(), area.W)
		x := area.X + area.W - w
		if h.Corner.left() {
			x = area.X
		}
		r := gooey.Rect{X: x, Y: y, W: w, H: t.height()}
		gooey.ArrangeChild(t.surface(), r)
		h.pinPlaced = append(h.pinPlaced, r)
		y += t.height()
	}
	h.placePinned(b)
	h.leaveClipped()
	// A toast that moved under a parked pointer is under the pointer, so
	// the pauses are re-asked once the stack has its rectangles.
	h.syncPauses()
}

// splitPinned sorts the toasts, oldest first, into the ones whose Near
// target can be pinned to (h.pinned) and the rest, which it returns for
// the corner stack in their order. Each distinct target costs one tree
// walk however many toasts name it. With no Near toast up it returns
// h.toasts itself and empties the scratch, so the last targets are not
// kept alive. unclipped reports that a toast
// the corner stack had clipped is pinned now, which changes what
// FocusCommand's condition reads; a pinned toast is never clipped, since
// PlacePopup keeps it inside the host.
func (h *ToastHost) splitPinned() (stack []*Toast, unclipped bool) {
	h.pinPlaced = h.pinPlaced[:0]
	hasNear := false
	for _, t := range h.toasts {
		if t.near != nil {
			hasNear = true
			break
		}
	}
	if !hasNear {
		clear(h.pinBase)
		clear(h.pinAnchors)
		clear(h.pinRefused)
		clear(h.pinned[:cap(h.pinned)])
		clear(h.pinStack[:cap(h.pinStack)])
		h.pinned, h.pinStack = h.pinned[:0], h.pinStack[:0]
		return h.toasts, false
	}
	var root gooey.Component
	if h.mgr != nil {
		root = h.mgr.Root()
	}
	if h.pinBase == nil {
		h.pinBase = map[gooey.Component]gooey.Rect{}
		h.pinAnchors = map[gooey.Component]gooey.Rect{}
		h.pinRefused = map[gooey.Component]bool{}
	}
	clear(h.pinBase)
	clear(h.pinAnchors)
	clear(h.pinRefused)
	h.pinned, h.pinStack = h.pinned[:0], h.pinStack[:0]
	for _, t := range h.toasts {
		ok := false
		if t.near != nil {
			if _, seen := h.pinBase[t.near]; seen {
				ok = true
			} else if !h.pinRefused[t.near] {
				var ab gooey.Rect
				if ab, ok = h.pinnable(t.near, root); ok {
					h.pinBase[t.near] = ab
				} else {
					h.pinRefused[t.near] = true
				}
			}
		}
		if !ok {
			h.pinStack = append(h.pinStack, t)
			continue
		}
		h.pinned = append(h.pinned, t)
		if t.clipped {
			t.clipped, unclipped = false, true
		}
	}
	clear(h.pinned[len(h.pinned):cap(h.pinned)])
	clear(h.pinStack[len(h.pinStack):cap(h.pinStack)])
	return h.pinStack, unclipped
}

// placePinned arranges the toasts splitPinned found pinnable, oldest
// first, after the corner stack, so each one can avoid what is already
// placed (h.pinPlaced). A toast goes below its target; when that would
// overlap a placed toast and above would not, it goes above. When both
// would, it stays below and overlaps: the host does not search for a
// free cell, it only flips. Each target's anchor also grows by every
// toast placed against it, so toasts pinned to one target never overlap
// each other.
func (h *ToastHost) placePinned(b gooey.Rect) {
	for _, t := range h.pinned {
		ab, grown := h.pinAnchors[t.near]
		if !grown {
			ab = h.pinBase[t.near]
		}
		sz := gooey.Size{W: t.wantWidth(), H: t.height()}
		r := PlacePopup(ab, sz, b, PopupBelow)
		if overlapsAny(r, h.pinPlaced) {
			if up := PlacePopup(ab, sz, b, PopupAbove); !overlapsAny(up, h.pinPlaced) {
				r = up
			}
		}
		gooey.ArrangeChild(t.surface(), r)
		h.pinPlaced = append(h.pinPlaced, r)
		h.pinAnchors[t.near] = spanRows(ab, r)
	}
}

// overlapsAny reports whether r shares a cell with any of rs.
func overlapsAny(r gooey.Rect, rs []gooey.Rect) bool {
	for _, o := range rs {
		if r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H {
			return true
		}
	}
	return false
}

// spanRows is a's columns over the rows a and r cover together: the
// anchor for the next toast pinned to the same target. The columns stay
// the target's, so that toast is still left-aligned with it.
func spanRows(a, r gooey.Rect) gooey.Rect {
	top := min(a.Y, r.Y)
	bottom := max(a.Y+a.H, r.Y+r.H)
	return gooey.Rect{X: a.X, Y: top, W: a.W, H: bottom - top}
}

// pinnable is the target's arranged rect and whether a toast can be
// pinned to it now: the adornment layer's rule (see AdornmentLayer.Arrange).
// Without an input tree there is no root to ask, so bounds alone decide.
func (h *ToastHost) pinnable(target, root gooey.Component) (gooey.Rect, bool) {
	if target == nil {
		return gooey.Rect{}, false
	}
	ab, ok := anchorBounds(target)
	if !ok || (root != nil && !visiblyReachable(root, target)) {
		return gooey.Rect{}, false
	}
	return ab, true
}

// Render paints nothing: the host is a chrome-less container, and the
// toasts own their cells.
func (h *ToastHost) Render(*gooey.Frame) {}

// PassesCellsThrough marks the transparent host as a no-cell container.
// Toasts are separate child nodes and remain eligible for restoration.
func (h *ToastHost) PassesCellsThrough() {}

// HitTestTransparent: the host spans the whole page invisibly (the same
// hosting shape as AdornmentLayer), so the pointer must pass through it
// — a page with a toast layer would otherwise never receive a click.
//
// THE TOASTS PASS IT THROUGH TOO, EXCEPT WHERE THEY HOLD A CONTROL. Each
// is gooey.PointerSparse: a press on a toast's empty area — its text,
// its padding, the whole of a plain bar — reaches whatever the toast is
// covering, and only the components inside it that take the pointer (a
// Button, a focus stop) take it. Hover follows, because DispatchMouse
// derives both from one walk.
//
// What this replaced is worth stating once. Since #465 the hit walk has
// asked overlayOf, so a toast that paints over a button was hit where it
// painted — and since a Toast was an ordinary leaf, a toast NOBODY
// WANTED TO CLICK took every press and every hover on what it covered
// for its whole lifetime. #481 recorded that as a cost with three
// candidate fixes: leave it, make the toast transparent (wrong for a
// toast with a button in it), or dismiss-and-forward. PointerSparse is
// the second one applied per component rather than per toast, which is
// what removes its objection.
func (h *ToastHost) HitTestTransparent() bool { return true }

// Toast is one transient message, and the handle ShowWith returns for
// Dismiss. Without a template it is itself the plain bar — an ordinary
// leaf, so its paint node pre-clears and covers its rectangle, which is
// exactly what makes it an overlay under the z-ordered pass. With one,
// its content is the template's, built once at Show time. Either way a
// toast never updates; it is replaced.
type Toast struct {
	gooey.Base
	Text  string
	Style render.Style

	host *ToastHost
	view *toastView      // nil for the plain bar
	near gooey.Component // Near's target; nil stacks in the corner
	err  error
	want gooey.Size
	// clipped is set by Arrange when the stack is taller than the host
	// and this toast is one of the older ones that do not fit.
	clipped bool

	// The timer. remaining is what is left of the lifetime as of since,
	// the start of the current running stretch; non-positive is sticky.
	// gen stales a pending expiry: every pause, every new stretch and
	// the dismissal bump it.
	remaining time.Duration
	since     time.Time
	paused    bool
	gen       int
}

// Err is the error the host's Template returned for this toast, or nil.
// A toast whose template failed is the plain bar showing that error.
func (t *Toast) Err() error { return t.err }

// PointerSparse: a plain bar takes no press, so the pointer passes
// through it to whatever it covers. See ToastHost.HitTestTransparent.
func (t *Toast) PointerSparse() {}

// surface is the component the host actually places: the toast itself
// for the plain bar, the template's frame otherwise.
func (t *Toast) surface() gooey.Component {
	if t.view != nil {
		return t.view
	}
	return t
}

// collapse takes the surface out of layout, tab order and hit testing, or
// puts it back. The surface is the host's own component, so its Layout is
// never one the template or the app set.
func (t *Toast) collapse(on bool) {
	v := gooey.Visible
	if on {
		v = gooey.Collapsed
	}
	gooey.LayoutOf(t.surface()).Visibility = v
}

func (t *Toast) surfaceBounds() gooey.Rect {
	if t.view != nil {
		return t.view.Bounds()
	}
	return t.Bounds()
}

func (t *Toast) height() int {
	if t.view != nil {
		return t.want.H
	}
	return 1
}

func (t *Toast) wantWidth() int {
	if t.view != nil {
		return t.want.W
	}
	return t.width()
}

// wrap makes a dismiss t after it runs. Idempotent: an action already
// wrapped for t comes back as it is.
func (t *Toast) wrap(a gooey.Action) gooey.Action {
	if a == nil {
		return nil
	}
	if w, ok := a.(*toastAction); ok && w.t == t {
		return a
	}
	if _, ok := a.(keepOpen); ok {
		return a // _unfocus: running it must leave the toast up
	}
	return &toastAction{a: a, t: t}
}

func (t *Toast) width() int { return render.StringWidth(t.Text) + 2 }

func (t *Toast) Measure(avail gooey.Size) gooey.Size {
	return gooey.Size{W: min(t.width(), avail.W), H: min(1, avail.H)}
}

func (t *Toast) Render(f *gooey.Frame) {
	b := t.Bounds()
	if b.W <= 0 || b.H <= 0 {
		return
	}
	// Text is a plain string, not a property — a toast is replaced, never
	// updated — so no subscription rides on this read. It goes through the
	// same shared banner paint anyway, which is what keeps the three
	// overlays looking like one thing.
	paintBanner(f, b, t.Text, t.Style, render.Style{Reverse: true, Bold: true})
}

// toastAction runs an action and then dismisses its toast. Not when the
// action declines: Action.Run must be a no-op while CanExecute is false,
// and a toast that vanished on a refused click would have lost its
// action without running it.
type toastAction struct {
	a gooey.Action
	t *Toast
}

func (x *toastAction) CanExecute() bool { return x.a.CanExecute() }

func (x *toastAction) Run() {
	if !x.a.CanExecute() {
		return
	}
	x.a.Run()
	x.t.host.Dismiss(x.t)
}

// toastView is a templated toast's frame: the container the host places,
// holding the template's content.
//
// It FILLS its rectangle — a declared background, left unset, so the
// fill is the page's own background — because a template's gaps would
// otherwise show the page through the toast. Opaque to paint and sparse
// to the pointer: the toast covers what is beneath it and still lets a
// press on its empty area through.
type toastView struct {
	gooey.Base
	content gooey.Component
	// kids is built once: ChildComponents runs on every uncaptured motion
	// event (#513), and a toast's child set never changes.
	kids []gooey.Component
	bg   *prop.Property[render.Color]
}

func (v *toastView) ChildComponents() []gooey.Component               { return v.kids }
func (v *toastView) PointerSparse()                                   {}
func (v *toastView) BackgroundProperty() *prop.Property[render.Color] { return v.bg }

func (v *toastView) Measure(avail gooey.Size) gooey.Size {
	return gooey.MeasureChild(v.content, avail)
}

func (v *toastView) Arrange(b gooey.Rect) {
	v.Base.Arrange(b)
	gooey.ArrangeChild(v.content, b)
}

func (v *toastView) Render(*gooey.Frame) {}

// keepOpen marks a toast command that must not dismiss its toast when it
// runs, which every other command in a toast does. Only ToastUnfocusKey
// carries it.
type keepOpen struct{ gooey.Action }
