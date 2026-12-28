package gooey

import (
	"slices"
	"time"

	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

// The input chapter: commands, focus, and routed key events.
//
// Commands are plain funcs bound from the viewmodel, so an event stays
// declarative in markup and needs no code-behind. Focus is framework-
// owned: the FocusManager walks the same tree the Composer does, holds
// the focused component, and moves with tab/shift+tab. A component learns it
// is focused by reading IsFocused() while painting, which makes focus a
// paint dependency like any other property — moving focus repaints the
// two components involved, not the screen.

// Action is what an event attribute resolves to: something that can run,
// and that can say whether running it is legal right now. Component
// fields that used to be typed Command — Button's Click, KeyBinding's
// Command, ItemsView's Activate — are Actions, so either form fits.
//
// Two things implement it. A plain Command is always executable, which
// is the overwhelmingly common case and the reason the func type carries
// the methods itself rather than needing a wrapper. A *Cmd adds a
// CanExecute condition that is an ordinary bool property.
//
// That property IS XAML's CanExecuteChanged, and the improvement over
// XAML is that there is no event to raise: the call site decides what a
// CanExecute call means. Called from Render it records a dependency, so
// the component repaints when the condition flips; called from a key or
// mouse handler it records nothing and is just a question. Nobody
// invalidates anything by hand.
type Action interface {
	// Run performs the action. Implementations must be no-ops when
	// CanExecute is false, so a caller that forgets to ask cannot run a
	// disabled command.
	Run()
	// CanExecute reports whether running is legal right now.
	CanExecute() bool
}

// CanExecute is the nil-tolerant form of the interface method: it is
// false for an absent action and for one whose condition says no. Use it
// wherever an Action arrives from markup or an app, since a field left
// unset is a nil interface and calling a method on that panics.
func CanExecute(a Action) bool { return a != nil && a.CanExecute() }

// Command is a bound action with no condition. Markup event attributes
// (Button's Click, KeyBinding's Command) resolve to one of these, either
// from a func in the binding context — Click="{{.Save}}", the delegate
// living in the viewmodel — or from the code-behind handler registry by
// bare name.
type Command func()

// Run calls the func. A nil Command runs nothing, which is what lets an
// unset attribute cross as a typed zero rather than a panic.
func (c Command) Run() {
	if c != nil {
		c()
	}
}

// CanExecute is true for any non-nil Command: a plain delegate has no
// condition to consult, so it is always enabled. Reading it records no
// dependency, which is correct — nothing about it can change.
func (c Command) CanExecute() bool { return c != nil }

// Cmd is a command with a condition: run this, but only while that bool
// property is true.
//
//	save := gooey.NewCommand(vm.Save).When(vm.Dirty)
//
// A Button bound to it paints itself disabled while Dirty is false and
// refuses enter, space and clicks; a KeyBinding whose Command is this
// declines the gesture and lets it keep bubbling. Nothing subscribes to
// anything: the button read the condition while painting, so the flip
// dirties that one paint node.
//
// The condition may be any bool property, and a computed is the point —
// When(prop.NewComputed(func() bool { return len(sel.Get()) > 0 })) is a
// CanExecute derived from the rest of the viewmodel, recomputed lazily
// and only when something it read actually changed.
type Cmd struct {
	run func()
	can *prop.Property[bool]
}

// NewCommand builds a conditional command around run. Without a When it
// behaves exactly like a Command.
func NewCommand(run func()) *Cmd { return &Cmd{run: run} }

// When sets the command's CanExecute condition and returns the command,
// so it chains onto NewCommand. A nil property means unconditional.
func (c *Cmd) When(can *prop.Property[bool]) *Cmd {
	if c != nil {
		c.can = can
	}
	return c
}

// CanExecute reads the condition. Called during a paint this is the
// subscription that repaints the reader when the condition flips.
func (c *Cmd) CanExecute() bool {
	if c == nil || c.run == nil {
		return false
	}
	if c.can == nil {
		return true
	}
	return c.can.Get()
}

// Run performs the action, or does nothing while the condition is false.
// The guard is here rather than only in callers so that "disabled" is
// structural: an Action reached by some path that forgot to ask still
// cannot fire.
func (c *Cmd) Run() {
	if !c.CanExecute() {
		return
	}
	c.run()
}

// KeyHandler is the optional interface for components that consume keys.
// Returning true stops propagation.
type KeyHandler interface{ HandleKey(input.KeyEvent) bool }

// PreviewKeyHandler is the tunneling half of key routing: an ancestor
// that implements it is offered the event on the way DOWN, root first,
// before the focused component ever sees it. Returning true stops the
// descent and the event goes no further — no target handling, no
// bubbling, no bindings.
//
// This is the parent-veto mechanism. A modal scrim swallows everything
// aimed at the layer underneath, a masked input rewrites what its
// children may receive, and neither has to be consulted by the
// components it is overriding.
type PreviewKeyHandler interface{ PreviewKey(input.KeyEvent) bool }

// Focusable marks a component as a focus stop. Embedding FocusState is the
// easy way to implement it.
type Focusable interface{ AcceptsFocus() bool }

// FocusTarget is how the framework tells a component it gained or lost
// focus. Implementations must make the flag observable to Render.
type FocusTarget interface{ SetFocused(bool) }

// FocusState is the mixin that makes a component focusable. It keeps the
// framework-set flag in a source property, so a Render that reads
// IsFocused() picks up focus changes as damage — exactly the component
// losing focus and the one gaining it repaint.
type FocusState struct{ focused *prop.Property[bool] }

func (f *FocusState) AcceptsFocus() bool { return true }
func (f *FocusState) SetFocused(v bool)  { f.state().Set(v) }
func (f *FocusState) IsFocused() bool    { return f.state().Get() }

func (f *FocusState) state() *prop.Property[bool] {
	if f.focused == nil {
		f.focused = prop.NewSource(false)
	}
	return f.focused
}

// FocusHost is implemented by a component that moves focus among its own
// children — a toolbar whose arrows walk along it, a menu, a grid that
// wraps at a row end. The FocusManager hands itself to every FocusHost
// it walks past, on the first walk and on every Resync, so a host is
// always holding the manager for the tree it is actually in.
//
// It is a narrow, opt-in seam rather than a general "reach the
// framework" hook: nothing is handed to a component that did not ask,
// and the only thing a host can usefully do with it — SetFocus — checks
// that its argument is a live focus stop, so a stale pointer from a
// replaced tree fails safely instead of focusing something off screen.
//
// A focus host is NOT a focus trap. Tab still walks straight through it
// in tree order; the host only sees the keys its children declined, and
// declining an arrow itself hands the key back to the ordinary spatial
// navigation, which is how up and down leave a horizontal bar.
type FocusHost interface{ SetFocusManager(*FocusManager) }

// MnemonicHandler is the opt-in seam for PAGE-scoped accelerators — a
// menu bar's alt+letter. Key routing normally never leaves the focused
// component's ancestor chain, and a menu bar is a sibling of the content
// it overlays, so without this seam alt+f could only open a menu while
// the bar itself held focus.
//
// The dispatcher collects implementers on the same walk that finds focus
// stops and offers them the keys NOTHING else consumed: every
// PreviewKey, KeyBinding and HandleKey in the focused chain outranks a
// mnemonic — a KeyBinding on an alt gesture keeps winning, per dispatch
// order — and a mnemonic outranks the framework's own tab/arrow
// fallbacks. Implementers are offered every unconsumed key and must
// return false for the ones they do not own.
type MnemonicHandler interface{ HandleMnemonic(input.KeyEvent) bool }

// NonVisual marks elements that live in the tree for behavior only.
// The framework attaches them to their parent component instead of laying
// them out or painting them (see Base.Attach).
type NonVisual interface{ NonVisual() bool }

// Hosted is implemented by non-visual attachments that need to know the
// component they hang off — the input-tree walk tells them, on the first
// walk and on every Resync. A Tooltip uses it to anchor its popup to the
// component it decorates and to read that component's declared
// KeyBindings for its gesture hint.
type Hosted interface{ SetHost(Component) }

// HoverWatcher is the attachment seam behind hover-triggered transient
// UI (Tooltip is the first customer). An attachment implementing it is
// told when the pointer enters or leaves its HOST's subtree — the
// component it is attached to, everything under it included — and when
// any key or button press arrives, the conventional dismissals for a
// transient surface.
//
// Like hover itself, the pointer notification is exclusive: when
// watching hosts nest, only the innermost host containing the pointer
// counts as entered, so a tooltip on a button inside a tooltipped panel
// shows the button's tip, not both.
type HoverWatcher interface {
	// PointerOver reports the pointer entering (true) or leaving (false)
	// the host component's subtree. Called on the UI goroutine, from
	// event dispatch — property access is legal.
	PointerOver(over bool)
	// Interrupted fires on every key dispatch and every pointer press.
	// It is a notification, not a handler: the event still routes
	// normally, which is exactly what a tooltip wants — the keystroke
	// both dismisses the tip and does its job.
	Interrupted()
}

// InputStateWatcher is told, on the UI goroutine, every time focus moves
// or the pointer reaches a new cell — the two pieces of input state that
// a component OUTSIDE the focused chain and under no hit can still need
// to follow. It reads them itself (Focused, PreviouslyFocused, Pointer):
// the notification carries nothing, so it cannot disagree with them.
//
// ToastHost is the customer: a toast's timer pauses while the pointer is
// on it or focus is inside it, and neither question can be answered from
// the seams that already exist. A toast is PointerSparse, so the pointer
// over its empty area hits whatever is beneath it and HoverWatcher never
// sees it enter; and focus moves through a dozen paths — tab, a click, a
// SetFocus from an app — none of which passes through the toast.
//
// Registered by the input-tree walk on COMPONENTS, not attachments, and
// regardless of what a frozen ancestor withholds: like FocusHost wiring
// it is a notification to the component, not a route to it, so there is
// nothing for freezing to close. It is called from inside SetFocus, so
// a watcher that moves focus itself is re-entered and must be
// idempotent.
type InputStateWatcher interface{ InputStateChanged() }

// hoverWatch pairs a watcher with the host it was attached to, plus the
// edge-detection state that turns per-event containment into
// enter/leave notifications.
type hoverWatch struct {
	host Component
	w    HoverWatcher
	over bool
}

// KeyBinding is a declared gesture: <KeyBinding Gesture="ctrl+s"
// Command="{{.Save}}"/>. It hangs off its parent component as an
// attachment, and the dispatcher only reaches it while the focused
// component's ancestor chain passes through that parent — so a binding
// declared inside a control fires only while that control has focus,
// and one declared on the page root is global.
// A binding whose Command is conditional (see Cmd.When) matches only
// while the condition holds: a disabled gesture is not consumed, so the
// key carries on bubbling and an outer binding or the app's own fallback
// can still have it.
type KeyBinding struct {
	Base
	Gesture input.KeyEvent
	Command Action
}

func (k *KeyBinding) Measure(Size) Size { return Size{} }
func (k *KeyBinding) Render(*Frame)     {}
func (k *KeyBinding) NonVisual() bool   { return true }

// FocusManager is the input tree: focus order, parent links, and the
// KeyBindings attached along the way. It is built by the same walk the
// Composer does and owned by it (Composer.Focus).
type FocusManager struct {
	root     Component
	order    []Component
	parent   map[Component]Component
	bindings map[Component][]*KeyBinding
	watchers []*hoverWatch
	// hoverWithin is each HoverWithinTarget the pointer is in; hoverWas is updateWithin's.
	hoverWithin, hoverWas []HoverWithinTarget
	mnemonics             []Component // MnemonicHandlers in tree order
	stateWs               []InputStateWatcher
	cur                   int
	prev                  Component // what held focus before the last real move

	hover Component // current hover target, nil when the pointer is nowhere

	// Where the pointer last was, in cells, and whether it has ever been
	// reported. Plain fields plus a REVISION property, the split the
	// framework already uses for bounds: the value is read from layout
	// (a plain read, recording nothing) while the revision is what makes
	// a motion schedulable by anything that actually cares. ptrRev is
	// created lazily — a keyboard-only app never allocates it — and is
	// bumped only when the CELL changes, because prop.Set does not
	// compare values and an emulator is free to re-report the same cell.
	ptrX, ptrY int
	ptrSeen    bool
	ptrRev     *prop.Property[int]

	// Pointer capture. captor owns every pointer event while it is set;
	// held is true when it was taken by CaptureMouse rather than by a
	// press, which is what decides whether a release gives it back.
	captor Component
	held   bool

	// Click counting, keyed to the component a click was synthesized on.
	lastClick   Component
	lastClickAt time.Time
	clicks      int

	// DoubleClickInterval is how close two clicks on the same component
	// must be to count as a double click. Now is the clock, a field so
	// tests can drive click counting without sleeping.
	DoubleClickInterval time.Duration
	Now                 func() time.Time
}

// DefaultDoubleClickInterval is the conventional 400ms.
const DefaultDoubleClickInterval = 400 * time.Millisecond

// NewFocusManager walks root and focuses the first focus stop, so a page
// always has somewhere for keys to land.
func NewFocusManager(root Component) *FocusManager {
	m := &FocusManager{
		root:                root,
		parent:              map[Component]Component{},
		bindings:            map[Component][]*KeyBinding{},
		cur:                 -1,
		DoubleClickInterval: DefaultDoubleClickInterval,
		Now:                 time.Now,
	}
	m.walk(root, nil, AllowAll)
	for _, w := range m.order {
		if t, ok := w.(FocusTarget); ok {
			t.SetFocused(false) // components outlive tree rebuilds
		}
	}
	if len(m.order) > 0 {
		m.SetFocus(m.order[0])
	}
	return m
}

// Resync rebuilds the input tree after a structural change (see
// dynamic.go), keeping focus where it was. It is the FocusManager's half
// of what the Composer does to paint nodes: a list that realized three
// rows must be able to route a click to them, and the rows' ancestor
// chain is what mouse and key bubbling walk.
//
// Focus, hover and the capture target survive if they are still in the
// tree. A focused component that vanished hands focus to the first stop
// — a composition always has somewhere for keys to land, the same
// invariant NewFocusManager establishes — and a captor that vanished
// mid-drag drops the capture rather than routing to a component nobody
// can see.
func (m *FocusManager) Resync() {
	focused, hover, captor := m.Focused(), m.hover, m.captor
	// Watcher enter/leave state survives the rebuild: a re-sync in the
	// middle of a hover (showing a tooltip IS a re-sync) must not read
	// as the pointer leaving and re-entering, or every structural change
	// would restart every delay timer on the page.
	wasOver := make(map[HoverWatcher]bool, len(m.watchers))
	for _, hw := range m.watchers {
		wasOver[hw.w] = hw.over
	}
	// clearToCap, not [:0], for the reason composer.go gives at the
	// function: these three are refilled by m.walk on every structural
	// re-sync, which is the same event that drives orderPaint, and a
	// tree that shrank leaves the departed components reachable past len
	// until the slot is written again. A list that shrinks from ten
	// thousand rows to ten never writes them again. Raised in review of
	// #456, where the fix stopped at composer.go.
	// m.order IS PUBLISHED, so it takes the after-the-refill form while
	// its two neighbours do not. Order() returns this slice and its doc
	// invites an app to hold one across a re-sync to restore focus;
	// clearToCap zeroes [0, len) as well, so a stashed slice read nil
	// where it had read a stale-but-live component, and an app that
	// type-asserts or calls LayoutOf on an entry gets a nil deref rather
	// than a harmless wrong restore. m.watchers and m.mnemonics go
	// nowhere outside this type. Corrected in review of #456.
	m.order = m.order[:0]
	m.parent = map[Component]Component{}
	m.bindings = map[Component][]*KeyBinding{}
	m.watchers = clearToCap(m.watchers)
	m.mnemonics = clearToCap(m.mnemonics)
	m.stateWs = clearToCap(m.stateWs)
	m.walk(m.root, nil, AllowAll)
	clear(m.order[len(m.order):cap(m.order)])
	for _, hw := range m.watchers {
		hw.over = wasOver[hw.w]
	}

	m.cur = -1
	for i, w := range m.order {
		if w == focused {
			m.cur = i
			break
		}
	}
	if m.cur < 0 {
		if t, ok := focused.(FocusTarget); ok {
			t.SetFocused(false)
		}
		if len(m.order) > 0 {
			m.focusIndex(0)
		}
	}
	if _, live := m.parent[hover]; !live {
		if h, ok := hover.(HoverTarget); ok {
			h.SetHovered(false)
		}
		m.hover = nil
	}
	m.hoverWithin = slices.DeleteFunc(m.hoverWithin, func(h HoverWithinTarget) bool {
		_, live := m.parent[h.(Component)]
		if !live {
			h.SetHoverWithin(false)
		}
		return !live
	})
	if _, live := m.parent[captor]; !live {
		m.captor, m.held = nil, false
	}
	if _, live := m.parent[m.prev]; !live {
		m.prev = nil
	}
	if _, live := m.parent[m.lastClick]; !live {
		m.lastClick, m.clicks = nil, 0
	}
	m.evictFrozen()
}

// evictFrozen is the pointer half of a host that froze SINCE the last
// re-sync, and it is the one thing the liveness checks above cannot cover.
//
// Focus is already handled: the walk left the subtree out of m.order, so
// the loop above finds no index for a focused descendant and hands focus to
// the first stop. Hover and capture are the opposite — both are tested for
// liveness against m.parent, and m.parent records frozen descendants
// DELIBERATELY (see walk), so both checks pass for a component that is now
// inside a picture. Without this, a pointer that was already over a design
// surface when it froze goes on lighting the button underneath, and a drag
// that started before the flip keeps steering the thing it grabbed —
// DispatchMouse's retarget cannot help, because target() returns the captor
// first and the captor was set from an un-retargeted hit.
//
// Hover is RETARGETED rather than cleared: the pointer really is over the
// frozen host, so the state the next motion event would arrive at is the
// state to jump to now. setHover does the watcher edges on the way, which
// is what takes a tooltip down as the surface freezes under it.
//
// Capture is DROPPED rather than handed to the host, and that asymmetry is
// deliberate: the host never received the press, so giving it the release
// would synthesize a click nobody made. It is the same call the liveness
// check makes for a captor that vanished mid-drag.
//
// Each eviction now names the CATEGORY it is evicting from, and the four
// are deliberately not the same one. A subtree that keeps AllowHover
// while withholding AllowPointer must keep its hover where the pointer
// is and still lose the drag — with one category for all four, the
// stricter one would have evicted the state the looser one still owns.
func (m *FocusManager) evictFrozen() {
	if h := m.frozenHostFor(m.hover, AllowHover); h != m.hover {
		m.setHover(h)
	}
	// A HoverWithinTarget can have the pointer where no HoverTarget has. The
	// first is the innermost.
	if len(m.hoverWithin) > 0 {
		in := m.hoverWithin[0].(Component)
		if h := m.frozenHostFor(in, AllowHover); h != in {
			m.setHover(h)
		}
	}
	if m.captor != nil && m.frozenHostFor(m.captor, AllowPointer) != m.captor {
		m.captor, m.held = nil, false
	}
	// m.prev and m.lastClick are memories of a component, not live
	// routing, and they are CLEARED rather than retargeted: the frozen
	// host is not where focus was, and it is not what was clicked.
	//
	// Clearing m.prev is what makes the failure loud instead of silent.
	// PreviouslyFocused tests liveness against m.parent, which records
	// frozen descendants deliberately, so without this it keeps naming a
	// component inside a picture; SetFocus then refuses it and returns
	// false, and an overlay written as `if !SetFocus(PreviouslyFocused())`
	// with no fallback leaves focus wherever it happened to be. Returning
	// nil says "there is nothing to restore to", which is true and which
	// a caller can branch on.
	//
	// m.lastClick goes with its counter: a double-click is two presses on
	// the same component, and the second one can no longer land there.
	if m.prev != nil && m.frozenHostFor(m.prev, AllowFocus) != m.prev {
		m.prev = nil
	}
	if m.lastClick != nil && m.frozenHostFor(m.lastClick, AllowPointer) != m.lastClick {
		m.lastClick, m.clicks = nil, 0
	}
}

// walk builds the input tree. allow is what the enclosing frozen subtrees
// still permit — AllowAll outside any of them — and what it turns off is
// exactly the registrations that make a component TARGETABLE: focus
// stops, scoped KeyBindings, mnemonics, hover watchers. Structure is
// still recorded: m.parent feeds capture and hover liveness,
// depth/ancestor, and the retarget below, and FocusHost wiring is a seam
// a component needs whether or not anything can reach it.
//
// Each registration below now names the CATEGORY it belongs to, which is
// the whole difference between this and the bool it replaced: a subtree
// can withhold focus and still fire its mnemonics, or take clicks and no
// keys. With every host answering AllowNone — the bool `Frozen() == true`
// — every test below is false exactly where `!frozen` was.
//
// The frozen component itself is not frozen; its subtree is. So w's own
// registrations use the INCOMING set, and children get it intersected
// with w's own.
func (m *FocusManager) walk(w, parent Component, allow Allow) {
	// Same guard, same reason, same freeness as Composer.build: this is a
	// SECOND unbounded walk over ChildComponents, it runs in the same
	// frame as that one (Composer.Frame calls Resync right after
	// walkNodes), and a cycle killed it by stack overflow inside
	// m.parent's own mapassign. The map it would corrupt is the map that
	// detects it, so the check costs nothing that was not already paid.
	//
	// Before the write, not after: Resync walks the root with ITSELF as
	// parent, so the entry m.parent[root] = root exists from the first
	// line onward and a check placed after it would fault on every tree.
	if _, seen := m.parent[w]; seen {
		noteIdentityFault("Focus", w)
		return
	}
	m.parent[w] = parent
	if f, ok := w.(Focusable); ok && f.AcceptsFocus() && allow.Has(AllowFocus) {
		m.order = append(m.order, w)
	}
	if h, ok := w.(FocusHost); ok {
		h.SetFocusManager(m)
	}
	if sw, ok := w.(InputStateWatcher); ok {
		m.stateWs = append(m.stateWs, sw)
	}
	// A mnemonic is the one route into a frozen subtree that freezing
	// FOCUS does not already close, and the contrast with the KeyBinding
	// skip below is worth stating: a scoped binding only fires while the
	// focused chain passes through its host, but Dispatch offers every
	// mnemonic to every MnemonicHandler in m.mnemonics no matter what
	// holds focus, because accelerators are page-scoped by design. So
	// this skip is the guarantee, not defence in depth — without it,
	// alt+g runs the Click of a Button the user is only looking at.
	// TestAMnemonicInsideAFrozenSubtreeDoesNotFire is the pin, and it is
	// the only test that fails when this line loses its category test.
	//
	// It is also why AllowMnemonics is a category of its own that does NOT
	// imply AllowFocus: page-scoped dispatch is exactly what makes a
	// mnemonic reachable inside a subtree with no focus stops at all.
	if _, ok := w.(MnemonicHandler); ok && allow.Has(AllowMnemonics) {
		m.mnemonics = append(m.mnemonics, w)
	}
	if a, ok := w.(Attacher); ok {
		for _, at := range a.Attachments() {
			m.parent[at] = w
			if kb, ok := at.(*KeyBinding); ok && allow.Has(AllowBindings) {
				// A scoped KeyBinding is a SECOND route to a component,
				// independent of HandleKey — Dispatch interleaves each
				// level's bindings with that level's handler.
				//
				// Skipping it here is DEFENCE IN DEPTH rather than the
				// guarantee, and the distinction is worth keeping honest:
				// a binding only fires while the focused chain passes
				// through its host, and nothing inside a frozen subtree
				// can be focused, so this registration was already
				// unreachable. TestFocusCannotBeSetIntoAFrozenSubtree is
				// the test that actually holds the door.
				m.bindings[w] = append(m.bindings[w], kb)
			}
			// Attachments get the same seams components do: an
			// attachment that needs the input tree (a Tooltip reaching
			// the adornment layer) asks the way a FocusHost does, and
			// one that needs its host is told — attachments have no
			// parent pointer, and the walk is the one place that knows.
			if h, ok := at.(Hosted); ok {
				h.SetHost(w)
			}
			if fh, ok := at.(FocusHost); ok {
				fh.SetFocusManager(m)
			}
			// DEFENCE IN DEPTH, like the KeyBinding skip and unlike the
			// mnemonic one, and the note matters because it is what stops
			// the next reader deleting this line against a green suite.
			// updateWatchers only ever sees the hit DispatchMouse already
			// retargeted to the frozen host (frozenHostFor, below), so
			// within(hw.host, hit) is false for every host inside the
			// subtree whether or not this registration happened.
			// Measured: deleting this category test leaves the whole
			// repository green, and so does deleting the retarget; only
			// removing both fails
			// TestAHoverWatcherInsideAFrozenSubtreeNeverEnters, which is
			// why that test pins the guarantee rather than either door.
			if hw, ok := at.(HoverWatcher); ok && allow.Has(AllowHover) {
				m.watchers = append(m.watchers, &hoverWatch{host: w, w: hw})
			}
		}
	}
	if c, ok := w.(Container); ok {
		kidsAllow := allow.Intersect(frozenAllow(w))
		for _, ch := range c.ChildComponents() {
			m.walk(ch, w, kidsAllow)
		}
	}
}

// frozenHostFor is the component that owns events of category cat aimed
// at w: the OUTERMOST ancestor that withholds cat, or w itself when none
// does.
//
// Outermost rather than nearest, because a frozen host nested inside
// another frozen subtree cannot act either — handing it the event would
// be routing to something that is itself supposed to be a picture. With a
// set that argument gets sharper rather than weaker: a host that permits
// Pointer inside a container that does not must not receive the click,
// and testing each ancestor for the SAME category is what says so.
//
// Passing the category is what makes one retarget serve doors that are
// now independent — the pointer, hover, and each class of key — where the
// bool could only ever answer for all of them at once.
func (m *FocusManager) frozenHostFor(w Component, cat Allow) Component {
	target := w
	for n := w; n != nil; n = m.parent[n] {
		if n != w && !frozenAllow(n).Has(cat) {
			target = n
		}
	}
	return target
}

// depth is how many ancestors w has; ancestor walks that many links back
// up. Together they enumerate the root→w chain without building one, and
// the tunnel phases want exactly that: allocating a path on every motion
// event would be the one allocation in the routing hot loop, and a
// shared scratch slice would be clobbered by a handler that dispatches
// again from inside a Preview. Trees are a dozen levels deep, so the
// quadratic walk is cheaper than either.
func (m *FocusManager) depth(w Component) int {
	d := 0
	for n := m.parent[w]; n != nil; n = m.parent[n] {
		d++
	}
	return d
}

// ancestor returns the component up links above w — ancestor(w, 0) is w
// itself and ancestor(w, depth(w)) is the root.
func (m *FocusManager) ancestor(w Component, up int) Component {
	for ; up > 0 && w != nil; up-- {
		w = m.parent[w]
	}
	return w
}

// within reports whether w is root or lives under it. Capture uses it to
// ask whether the pointer is still inside the component that captured it.
func (m *FocusManager) within(root, w Component) bool {
	if root == nil {
		return false
	}
	for n := w; n != nil; n = m.parent[n] {
		if n == root {
			return true
		}
	}
	return false
}

// Within reports whether w is root or lives under it in this input tree.
// It is the question a component outside the focused chain asks to learn
// whether focus is inside something it owns — ToastHost asks it of each
// toast to pause the toast's timer — and it answers from the parent links
// the walk already recorded, so asking it walks no ChildComponents.
func (m *FocusManager) Within(root, w Component) bool { return m.within(root, w) }

// Root is the component this input tree was built over. Exposed for the
// pieces of the framework that hang off the tree without being able to
// see it — an AdornmentLayer checking that an anchor is still reachable,
// a Tooltip finding the layer to show itself in.
func (m *FocusManager) Root() Component { return m.root }

// Focused returns the component holding focus, or nil.
func (m *FocusManager) Focused() Component {
	if m.cur < 0 || m.cur >= len(m.order) {
		return nil
	}
	return m.order[m.cur]
}

// Order is the focus traversal order — tree order, filtered to focus
// stops. Exposed for tests and for apps that want to restore focus.
//
// THE SLICE IS INVALIDATED BY THE NEXT Resync, and holding one across a
// structural change is the use this doc invites, so the limit belongs
// here. Resync refills this array in place and then clears what the
// rebuild did not reach, because a tree that shrinks from ten thousand
// focus stops to ten would otherwise keep the departed components alive
// for the manager's lifetime. A stashed slice keeps its OLD length, so
// everything past the new one reads nil — copy what you need, or take a
// fresh Order() after the change. The live slots are never nil — the
// clear is placed after the walk that refills them, so not even a walk
// that re-entered mid-Resync could read a hole.
// TestTheFocusOrderReleasesItsTailAndKeepsItsLiveSlots pins the release;
// the placement is argued in Resync and is not observable from outside
// it, which that test's own comment records. Raised in review of #456.
func (m *FocusManager) Order() []Component { return m.order }

// PreviouslyFocused is the component that held focus before the last
// real focus move, or nil when there has been none (or it left the
// tree). It exists for overlays: a menu opened by a click has already
// had focus handed to it by focus-follows-click, so "what should get
// focus back on dismiss" is exactly this — the component the gesture
// took it from.
func (m *FocusManager) PreviouslyFocused() Component {
	if m.prev == nil {
		return nil
	}
	if _, live := m.parent[m.prev]; !live {
		return nil
	}
	return m.prev
}

// SetFocus moves focus to w if it is a focus stop.
func (m *FocusManager) SetFocus(w Component) bool {
	for i, o := range m.order {
		if o == w {
			m.focusIndex(i)
			return true
		}
	}
	return false
}

// ClearFocus leaves nothing focused, so a key starts at the root and tab
// starts at the first focus stop. It is for a component that has to give
// focus up when there is nowhere better for it to go; SetFocus is the
// usual answer. A Resync that finds nothing focused picks the first stop
// again.
func (m *FocusManager) ClearFocus() { m.focusIndex(-1) }

func (m *FocusManager) focusIndex(i int) {
	if i == m.cur {
		return
	}
	if old := m.Focused(); old != nil {
		m.prev = old
		if t, ok := old.(FocusTarget); ok {
			t.SetFocused(false)
		}
	}
	m.cur = i
	if now, ok := m.Focused().(FocusTarget); ok {
		now.SetFocused(true)
	}
	m.inputStateChanged()
}

// inputStateChanged tells every InputStateWatcher that focus or the
// pointer moved. Indexed rather than ranged so a watcher that moves focus
// itself — and so re-enters here — reads the live slice.
func (m *FocusManager) inputStateChanged() {
	for i := 0; i < len(m.stateWs); i++ {
		m.stateWs[i].InputStateChanged()
	}
}

// FocusNext and FocusPrev move focus in tree order, wrapping, skipping
// anything currently inside a Collapsed subtree.
func (m *FocusManager) FocusNext() { m.move(1) }
func (m *FocusManager) FocusPrev() { m.move(-1) }

func (m *FocusManager) move(d int) {
	n := len(m.order)
	if n == 0 {
		return
	}
	from := m.cur
	if from < 0 && d < 0 {
		from = 0 // nothing is focused: backwards starts at the last stop
	}
	for i := 1; i <= n; i++ {
		next := ((from+d*i)%n + n) % n
		if m.reachable(m.order[next]) {
			m.focusIndex(next)
			return
		}
	}
}

// leaveCollapsed moves the focus when what holds it is Collapsed or inside
// something that is: tab skips such a component, and what the user types must
// not go into a field that is not on the screen. Frame calls it once
// Visibility is settled, so it does not matter who collapsed it.
//
// It goes to the nearest ancestor that is a focus stop, which for a page of a
// <Tabs> is the strip, and otherwise to the stop that tab would reach next.
// Stops in an overlay are passed over, because a toast does not take the focus
// by itself. With no stop to go to, the focus stays.
func (m *FocusManager) leaveCollapsed() {
	w := m.Focused()
	if w == nil || m.reachable(w) {
		return
	}
	for n := m.parent[w]; n != nil; n = m.parent[n] {
		if m.reachable(n) && m.SetFocus(n) {
			return
		}
	}
	for i := 1; i < len(m.order); i++ {
		next := (m.cur + i) % len(m.order)
		if m.reachable(m.order[next]) && !m.inOverlay(m.order[next]) {
			m.focusIndex(next)
			return
		}
	}
}

func (m *FocusManager) inOverlay(w Component) bool {
	for n := w; n != nil; n = m.parent[n] {
		if _, ok := n.(Overlay); ok {
			return true
		}
	}
	return false
}

func (m *FocusManager) reachable(w Component) bool {
	for n := w; n != nil; n = m.parent[n] {
		if l := LayoutOf(n); l != nil && l.Visibility == Collapsed {
			return false
		}
	}
	return true
}

// Dispatch routes a key event in three phases.
//
// It TUNNELS first: every PreviewKeyHandler from the root down to the
// START component is offered the event, and the first that takes it ends
// the dispatch. Then it BUBBLES from that same START up to the root, and
// each level gets THREE steps in order — the KeyBindings attached there,
// then that level's attachment handlers (attachedKey: type-ahead and
// friends), then its own HandleKey. The first true stops propagation.
//
// THE START IS NOT ALWAYS THE FOCUSED COMPONENT, which this paragraph
// used to say and which the frozen-host gate below stopped making true.
// frozenHostFor hoists it to the outermost ancestor that withholds the
// pressed key's CLASS, so inside a <Frozen> that refuses letters both
// phases begin at the <Frozen> and everything below it is skipped —
// that is precisely the mechanism, not an edge case, and a reader who
// believes "from the focused component" cannot predict where a binding
// fires.
//
// The middle step is easy to lose too: it was missing from this list
// while attachedKey sat in the loop, and its POSITION is load-bearing.
// Moving it past HandleKey still compiles and still passes most of the
// suite — only TestAttachmentKeysPrecedeHost notices.
//
// Then the MNEMONICS get their turn: every MnemonicHandler in the tree,
// in tree order, is offered what the focused chain declined —
// accelerators are page-scoped, so they run outside the chain, but
// after it, which is what keeps a KeyBinding on the same gesture
// winning.
//
// Finally, if nothing consumed the event, tab and shift+tab move focus
// and an unclaimed arrow navigates — which means either can be
// overridden by binding or handling it.
//
// Bindings stay interleaved with handlers per level rather than running
// as one pass after the bubble: a binding declared inside a control has
// always beaten its own container's HandleKey and lost to a deeper
// component's, and that ordering is what scopes a control's gestures.
func (m *FocusManager) Dispatch(ev input.KeyEvent) bool {
	m.interrupt() // any key dismisses transient UI; the key still routes
	start := m.Focused()
	if start == nil {
		start = m.root
	}
	// The key-class gate, and it is DispatchMouse's retarget applied to
	// the other wire: a frozen subtree that permits some key classes and
	// not others owns the keystrokes it did not permit, exactly as it owns
	// the clicks it did not permit. Retargeting start to the host is what
	// says so — the tunnel below stops descending at the host, the bubble
	// starts there, and everything above it still sees the key, which is
	// what keeps a page-level quit binding working while the picture is
	// only refusing letters.
	//
	// This is a no-op for every host that answers the bool: with focus
	// withheld, nothing inside is ever m.Focused() in the first place.
	// It starts mattering the moment a host allows AllowFocus and then
	// withholds a class — <Frozen Allow="Nav"> being the shape a design
	// surface uses to let arrows walk a selection without letting the
	// selected TextBox be typed into.
	start = m.frozenHostFor(start, AllowFor(ev))
	for d := m.depth(start); d >= 0; d-- {
		if h, ok := m.ancestor(start, d).(PreviewKeyHandler); ok && h.PreviewKey(ev) {
			return true
		}
	}
	for n := start; n != nil; n = m.parent[n] {
		for _, b := range m.bindings[n] {
			if b.Gesture == ev && CanExecute(b.Command) {
				b.Command.Run()
				return true
			}
		}
		if attachedKey(n, ev) {
			return true
		}
		if h, ok := n.(KeyHandler); ok && h.HandleKey(ev) {
			return true
		}
	}
	for _, w := range m.mnemonics {
		if h, ok := w.(MnemonicHandler); ok && m.reachable(w) && h.HandleMnemonic(ev) {
			return true
		}
	}
	switch ev {
	case input.Named(input.KeyTab):
		m.FocusNext()
		return true
	case input.KeyEvent{Key: input.KeyTab, Mods: input.ModShift}:
		m.FocusPrev()
		return true
	}
	if d, ok := arrowDir(ev); ok {
		return m.FocusDir(d)
	}
	return false
}

// attachedKey offers ev to w's attachments that handle keys, and reports
// that one consumed it. It is the seam a BEHAVIOUR attachment needs: a
// KeyBinding maps one gesture to one command, but a type-ahead search
// consumes a whole class of keys and keeps state between them, which no
// number of bindings expresses.
//
// Two things about where it sits in Dispatch are load-bearing.
//
// It runs AFTER the level's KeyBindings, so a gesture the page declared
// out loud still outranks a behaviour that would otherwise absorb it —
// <KeyBinding Gesture="/"> on a list keeps meaning what it says.
//
// It runs BEFORE the host's own HandleKey, and that ordering is the
// whole point: ItemsView already claims j and k for navigation
// (components/itemsview.go), so an attachment offered keys after its
// host could never see a letter the host wanted. Reversing these two
// lines does not fail to compile and does not fail most tests — it
// silently makes a type-ahead unable to search for anything starting
// with j. TestAttachmentKeysPrecedeHost pins it.
//
// The attachment list is read from the host rather than collected in
// walk: a cached copy would be a second statement of what Attachments()
// already says, and the second copy is the one that goes stale across a
// Resync.
func attachedKey(w Component, ev input.KeyEvent) bool {
	a, ok := w.(Attacher)
	if !ok {
		return false
	}
	for _, at := range a.Attachments() {
		if h, ok := at.(KeyHandler); ok && h.HandleKey(ev) {
			return true
		}
	}
	return false
}

// Direction is an arrow's meaning for focus navigation.
type Direction uint8

const (
	DirUp Direction = iota
	DirDown
	DirLeft
	DirRight
)

func arrowDir(ev input.KeyEvent) (Direction, bool) {
	switch ev {
	case input.Named(input.KeyUp):
		return DirUp, true
	case input.Named(input.KeyDown):
		return DirDown, true
	case input.Named(input.KeyLeft):
		return DirLeft, true
	case input.Named(input.KeyRight):
		return DirRight, true
	}
	return 0, false
}

// FocusDir moves focus spatially — the nearest focus stop whose center
// lies in the given direction from the focused component, preferring ones
// roughly in line with it (XAML's XYFocus). It falls back to tree order
// when nothing lies that way, so a direction is never a dead end.
//
// Arrows reach this only when nothing in the tree consumed them, which
// is what lets a list pane keep its own arrow handling.
func (m *FocusManager) FocusDir(d Direction) bool {
	if len(m.order) == 0 {
		return false
	}
	cur, ok := focusBounds(m.Focused())
	if !ok {
		m.moveInDir(d)
		return true
	}
	cx, cy := cur.X+cur.W/2, cur.Y+cur.H/2
	best, bestScore := -1, 0
	for i, w := range m.order {
		if w == m.Focused() || !m.reachable(w) {
			continue
		}
		b, ok := focusBounds(w)
		if !ok {
			continue
		}
		x, y := b.X+b.W/2, b.Y+b.H/2
		var along, across int
		switch d {
		case DirRight:
			along, across = x-cx, abs(y-cy)
		case DirLeft:
			along, across = cx-x, abs(y-cy)
		case DirDown:
			along, across = y-cy, abs(x-cx)
		case DirUp:
			along, across = cy-y, abs(x-cx)
		}
		if along <= 0 {
			continue // not in this direction
		}
		score := along + 2*across // drifting off-axis costs double
		if best < 0 || score < bestScore {
			best, bestScore = i, score
		}
	}
	if best >= 0 {
		m.focusIndex(best)
		return true
	}
	m.moveInDir(d)
	return true
}

func (m *FocusManager) moveInDir(d Direction) {
	if d == DirRight || d == DirDown {
		m.FocusNext()
		return
	}
	m.FocusPrev()
}

func focusBounds(w Component) (Rect, bool) {
	b, ok := w.(Bounded)
	if !ok {
		return Rect{}, false
	}
	r := b.Bounds()
	return r, r.W > 0 && r.H > 0
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
