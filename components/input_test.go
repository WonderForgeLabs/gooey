package components

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

func btn(label string, click gooey.Action) *Button {
	return &Button{Content: Str(label), Click: click}
}

func TestFocusOrderIsTreeOrder(t *testing.T) {
	a, b, c := btn("a", nil), btn("b", nil), btn("c", nil)
	root := &VStack{Children: []gooey.Component{
		a,
		&HStack{Children: []gooey.Component{&Text{Content: Str("label")}, b}},
		c,
	}}
	m := gooey.NewFocusManager(root)

	if got := len(m.Order()); got != 3 {
		t.Fatalf("focus order has %d stops, want 3 (Text is not focusable)", got)
	}
	if m.Focused() != gooey.Component(a) {
		t.Fatalf("initial focus = %v, want the first stop", m.Focused())
	}
	want := []gooey.Component{b, c, a} // wraps
	for i, w := range want {
		m.FocusNext()
		if m.Focused() != w {
			t.Fatalf("FocusNext #%d = %v, want %v", i+1, m.Focused(), w)
		}
	}
	m.FocusPrev()
	if m.Focused() != gooey.Component(c) {
		t.Fatalf("FocusPrev = %v, want c", m.Focused())
	}
}

func TestClearFocusLeavesNothingFocusedAndTabStartsOver(t *testing.T) {
	a, b, c := btn("a", nil), btn("b", nil), btn("c", nil)
	m := gooey.NewFocusManager(&VStack{Children: []gooey.Component{a, b, c}})
	m.SetFocus(b)
	m.ClearFocus()
	if got := m.Focused(); got != nil {
		t.Fatalf("focus is on %v after ClearFocus", got)
	}
	m.FocusNext()
	if got := m.Focused(); got != gooey.Component(a) {
		t.Fatalf("FocusNext from nothing = %v, want the first stop", got)
	}
	m.ClearFocus()
	m.FocusPrev()
	if got := m.Focused(); got != gooey.Component(c) {
		t.Fatalf("FocusPrev from nothing = %v, want the last stop", got)
	}
}

func TestFocusSkipsCollapsedSubtrees(t *testing.T) {
	a, b, c := btn("a", nil), btn("b", nil), btn("c", nil)
	hidden := &VStack{Children: []gooey.Component{b}}
	hidden.LayoutProps().Visibility = gooey.Collapsed
	root := &VStack{Children: []gooey.Component{a, hidden, c}}
	m := gooey.NewFocusManager(root)

	m.FocusNext()
	if m.Focused() != gooey.Component(c) {
		t.Fatalf("focus = %v, want c (b is inside a collapsed subtree)", m.Focused())
	}
}

// TestFocusLeavesAFieldThatCollapses: what the user types goes to a field that
// is on the screen, whether the focused one collapsed later or never showed.
func TestFocusLeavesAFieldThatCollapses(t *testing.T) {
	fields := make([]*TextBox, 3)
	shown := make([]*prop.Property[gooey.Visibility], 3)
	kids := make([]gooey.Component, 3)
	for i := range fields {
		fields[i], shown[i] = &TextBox{Text: Str("")}, prop.NewSource(gooey.Visible)
		gooey.LayoutOf(fields[i]).BindVisibility(shown[i])
		kids[i] = fields[i]
	}
	page := &VStack{Children: kids}
	toasts := &ToastHost{Duration: -1, Template: func(map[string]any, func(gooey.Action) gooey.Action) (gooey.Component, error) {
		return btn("undo", nil), nil
	}}
	typeInto := func(c *gooey.Composer, what string, want int) {
		t.Helper()
		c.Frame()
		c.HandleKey(input.Rune('x'))
		for i, f := range fields {
			if got := f.Text.Get(); (got != "") != (i == want) {
				t.Errorf("%s: field %d holds %q, want the typed rune in field %d only", what, i, got, want)
			}
			f.Text.Set("")
		}
	}

	shown[0].Set(gooey.Collapsed)
	c := gooey.NewComposer(&Grid{Children: []gooey.Component{page, toasts}}, 20, 4)
	typeInto(c, "the first field starts collapsed", 1)

	toasts.Show("saved")
	c.Frame()
	shown[1].Set(gooey.Collapsed)
	typeInto(c, "the focused field collapses", 2)

	shown[0].Set(gooey.Visible)
	shown[2].Set(gooey.Collapsed)
	typeInto(c, "the last field collapses under a toast with a button", 0)

	shown[0].Set(gooey.Collapsed)
	c.Frame()
	if got := c.Focus().Focused(); got != gooey.Component(fields[0]) {
		t.Errorf("with only a toast's button on the screen, focus = %T, want it to stay", got)
	}
}

// Focus is a paint dependency, not a global invalidation: moving it must
// repaint the component losing focus and the one gaining it, nothing else.
func TestFocusMoveDamageIsTwoComponents(t *testing.T) {
	root := &VStack{Children: []gooey.Component{btn("a", nil), btn("b", nil), btn("c", nil)}}
	c := gooey.NewComposer(root, 20, 5)
	if _, painted := c.Frame(); painted != 4 {
		t.Fatalf("first frame painted %d components, want 4", painted)
	}
	c.Focus().FocusNext()
	if _, painted := c.Frame(); painted != 2 {
		t.Fatalf("focus move painted %d components, want 2", painted)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("clean frame painted %d components, want 0", painted)
	}
}

func TestButtonActivatesOnEnterAndSpace(t *testing.T) {
	clicks := 0
	b := btn("save", gooey.Command(func() { clicks++ }))
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{b}}, 20, 3)

	if !c.HandleKey(input.Named(input.KeyEnter)) {
		t.Fatal("enter was not handled by the focused button")
	}
	if !c.HandleKey(input.Rune(' ')) {
		t.Fatal("space was not handled by the focused button")
	}
	if clicks != 2 {
		t.Fatalf("click ran %d times, want 2", clicks)
	}
}

func TestTabMovesFocusByDefault(t *testing.T) {
	a, b := btn("a", nil), btn("b", nil)
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{a, b}}, 20, 3)

	if !c.HandleKey(input.Named(input.KeyTab)) {
		t.Fatal("tab was not handled")
	}
	if c.Focus().Focused() != gooey.Component(b) {
		t.Fatal("tab did not advance focus")
	}
	c.HandleKey(input.KeyEvent{Key: input.KeyTab, Mods: input.ModShift})
	if c.Focus().Focused() != gooey.Component(a) {
		t.Fatal("shift+tab did not move focus back")
	}
}

// keyPane is a stand-in for an app component with view-local key handling.
type keyPane struct {
	gooey.Base
	gooey.FocusState
	moved int
}

func (p *keyPane) Measure(avail gooey.Size) gooey.Size { return avail }
func (p *keyPane) Render(f *gooey.Frame)               { p.IsFocused() }

func (p *keyPane) HandleKey(ev input.KeyEvent) bool {
	if ev == input.Rune('j') {
		p.moved++
		return true
	}
	return false
}

func TestKeyRoutingFocusedThenBindings(t *testing.T) {
	pane := &keyPane{}
	fired := 0
	root := &VStack{Children: []gooey.Component{pane}}
	root.Attach(&gooey.KeyBinding{Gesture: input.Rune('j'), Command: gooey.Command(func() { fired++ })})
	root.Attach(&gooey.KeyBinding{Gesture: input.Rune('q'), Command: gooey.Command(func() { fired++ })})
	c := gooey.NewComposer(root, 20, 5)

	// The focused component consumes j, so the page binding never sees it.
	if !c.HandleKey(input.Rune('j')) {
		t.Fatal("j was not handled")
	}
	if pane.moved != 1 || fired != 0 {
		t.Fatalf("pane.moved=%d fired=%d — j should stop at the focused component", pane.moved, fired)
	}
	// q is not handled locally, so it bubbles to the page binding.
	if !c.HandleKey(input.Rune('q')) {
		t.Fatal("q was not handled")
	}
	if fired != 1 {
		t.Fatalf("page binding fired %d times, want 1", fired)
	}
	if c.HandleKey(input.Rune('z')) {
		t.Fatal("unbound key reported as handled")
	}
}

// A binding attached inside a subtree only fires while that subtree
// holds focus — the scoping that lets a control own its own gestures.
func TestBindingScopeFollowsAncestorChain(t *testing.T) {
	inner, outer := &keyPane{}, &keyPane{}
	scoped := &VStack{Children: []gooey.Component{inner}}
	fired := 0
	scoped.Attach(&gooey.KeyBinding{Gesture: input.Named(input.KeyEnter), Command: gooey.Command(func() { fired++ })})
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{scoped, outer}}, 20, 6)

	c.HandleKey(input.Named(input.KeyEnter))
	if fired != 1 {
		t.Fatalf("scoped binding fired %d times with focus inside, want 1", fired)
	}
	c.Focus().SetFocus(outer)
	if c.HandleKey(input.Named(input.KeyEnter)) {
		t.Fatal("scoped binding fired with focus outside its subtree")
	}
	if fired != 1 {
		t.Fatalf("fired = %d, want 1", fired)
	}
}

// keyEater is a stand-in for a behaviour attachment that consumes a class
// of keys and keeps state between them — the shape a type-ahead search
// needs, and the one a KeyBinding cannot express. Non-visual, so the
// framework attaches it instead of laying it out.
type keyEater struct {
	gooey.Base
	on   bool
	seen []rune
}

func (e *keyEater) Measure(gooey.Size) gooey.Size { return gooey.Size{} }
func (e *keyEater) Render(*gooey.Frame)           {}
func (e *keyEater) NonVisual() bool               { return true }

func (e *keyEater) HandleKey(ev input.KeyEvent) bool {
	if !e.on || ev.Key != input.KeyRune {
		return false
	}
	e.seen = append(e.seen, ev.Rune)
	return true
}

// An attachment that handles keys must be offered them BEFORE its host.
//
// This is the ordering the whole seam exists for: ItemsView claims j and k
// for navigation, so an attachment consulted after its host could never
// search for a word beginning with j. Swap the two calls in
// FocusManager.Dispatch and this test fails — which is the point of it.
func TestAttachmentKeysPrecedeHost(t *testing.T) {
	pane := &keyPane{}
	eater := &keyEater{on: true}
	pane.Attach(eater)
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{pane}}, 20, 5)

	if !c.HandleKey(input.Rune('j')) {
		t.Fatal("j was not handled")
	}
	if string(eater.seen) != "j" {
		t.Fatalf("attachment saw %q, want \"j\" — it must be offered the key before its host", string(eater.seen))
	}
	if pane.moved != 0 {
		t.Fatalf("host consumed j (moved=%d); the attachment had already taken it", pane.moved)
	}
}

// A key the attachment declines still reaches the host — declining is how
// an attachment hands navigation back.
func TestDeclinedAttachmentKeysReachHost(t *testing.T) {
	pane := &keyPane{}
	eater := &keyEater{} // off: declines everything
	pane.Attach(eater)
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{pane}}, 20, 5)

	if !c.HandleKey(input.Rune('j')) {
		t.Fatal("j was not handled")
	}
	if len(eater.seen) != 0 {
		t.Fatalf("attachment consumed %q while declining", string(eater.seen))
	}
	if pane.moved != 1 {
		t.Fatalf("pane.moved = %d, want 1 — a declined key must reach the host", pane.moved)
	}
}

// A gesture the page declared out loud outranks a behaviour that would
// otherwise absorb it: bindings are matched before attachment handlers at
// the same level.
func TestKeyBindingsOutrankAttachmentHandlers(t *testing.T) {
	pane := &keyPane{}
	eater := &keyEater{on: true}
	pane.Attach(eater)
	fired := 0
	pane.Attach(&gooey.KeyBinding{Gesture: input.Rune('/'), Command: gooey.Command(func() { fired++ })})
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{pane}}, 20, 5)

	if !c.HandleKey(input.Rune('/')) {
		t.Fatal("/ was not handled")
	}
	if fired != 1 {
		t.Fatalf("binding fired %d times, want 1", fired)
	}
	if len(eater.seen) != 0 {
		t.Fatalf("attachment swallowed a declared gesture: %q", string(eater.seen))
	}
}

// Attachment key handling is scoped like a KeyBinding: it only runs while
// the focused component's ancestor chain passes through its host.
func TestAttachmentKeysScopeToTheFocusChain(t *testing.T) {
	inner, outer := &keyPane{}, &keyPane{}
	scoped := &VStack{Children: []gooey.Component{inner}}
	eater := &keyEater{on: true}
	scoped.Attach(eater)
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{scoped, outer}}, 20, 6)

	c.HandleKey(input.Rune('a'))
	if string(eater.seen) != "a" {
		t.Fatalf("attachment saw %q with focus inside its subtree, want \"a\"", string(eater.seen))
	}
	c.Focus().SetFocus(outer)
	c.HandleKey(input.Rune('b'))
	if string(eater.seen) != "a" {
		t.Fatalf("attachment saw %q with focus outside its subtree", string(eater.seen))
	}
}

func TestFocusStateDamagesOnlyItsReader(t *testing.T) {
	// A component that never reads IsFocused must not repaint on focus moves.
	quiet := &Text{Content: prop.NewSource("static")}
	a, b := btn("a", nil), btn("b", nil)
	c := gooey.NewComposer(&VStack{Children: []gooey.Component{quiet, a, b}}, 20, 5)
	c.Frame()
	c.Focus().FocusNext()
	if _, painted := c.Frame(); painted != 2 {
		t.Fatalf("painted %d components, want 2 (the Text must not repaint)", painted)
	}
}
