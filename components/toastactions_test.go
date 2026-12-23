package components

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

// The tests for actionable toasts (#624): templates, the toast's own
// commands, placement, the pointer, the paused timer and the keyboard.
// docs/specs/2026-12-21-actionable-toasts.md is the decision record.

// actionToast is the Go-side template every test here uses: the toast's
// Text, an Undo button bound to the toast's "Undo" value and a close
// button bound to its built-in dismiss command, with esc bound to its
// built-in _unfocus command the way a template opts into esc. seen
// records the values each toast was built against.
type actionToast struct {
	seen []map[string]any
	undo []*Button
}

func (a *actionToast) build(values map[string]any, wrap func(gooey.Action) gooey.Action) (gooey.Component, error) {
	a.seen = append(a.seen, values)
	text, _ := values[ToastTextKey].(string)
	undo, _ := values["Undo"].(gooey.Action)
	// Undo is invoked by a click, so the template wraps it; that is the
	// factory's half of the contract (see ToastFactory).
	u := &Button{Content: Str("Undo"), Click: wrap(undo)}
	a.undo = append(a.undo, u)
	box := &HStack{Gap: 1, Children: []gooey.Component{
		&Text{Content: Str(text)},
		u,
		&Button{Content: Str("x"), Click: values[ToastDismissKey].(gooey.Action)},
	}}
	box.Attach(&gooey.KeyBinding{Gesture: input.Named(input.KeyEsc), Command: values[ToastUnfocusKey].(gooey.Action)})
	return box, nil
}

// altN is the key the tests bind FocusCommand to. The host claims none.
var altN = input.KeyEvent{Key: input.KeyRune, Rune: 'n', Mods: input.ModAlt}

// actionPage is a page whose first row is page content, with one page
// button (the focus stop focus starts on), a host with the template, and
// the page's own binding of alt+n to the host's FocusCommand.
func actionPage(w, h int, hostFirst bool) (*ToastHost, *actionToast, *Button, *Text, *Canvas) {
	tmpl := &actionToast{}
	host := &ToastHost{Template: tmpl.build}
	edit := &Button{Content: Str("Edit")}
	gooey.LayoutOf(edit).Top = h - 1
	content := &Text{Content: Str(strings.Repeat("#", w))}
	kids := []gooey.Component{content, edit, host}
	if hostFirst {
		kids = []gooey.Component{host, content, edit}
	}
	page := &Canvas{Children: kids}
	page.Attach(&gooey.KeyBinding{Gesture: altN, Command: host.FocusCommand()})
	return host, tmpl, edit, content, page
}

// A template builds each toast against ITS OWN values: the ones ShowWith
// passed, the built-in dismiss command, and — for Show — the message as
// Text. The caller's map is not touched.
func TestATemplatedToastIsBuiltFromItsOwnValues(t *testing.T) {
	host, tmpl, _, _, page := actionPage(40, 5, false)
	c := gooey.NewComposer(page, 40, 5)
	c.Frame()

	mine := map[string]any{ToastTextKey: "deployed", "Undo": gooey.Command(func() {})}
	host.ShowWith(mine)
	host.Show("plain message")
	c.Frame()

	if got := row(c.Cells(), 0); !strings.Contains(got, "deployed [ Undo ] [ x ]") {
		t.Fatalf("row 0 = %q, want the template built from the ShowWith values", got)
	}
	if got := row(c.Cells(), 1); !strings.Contains(got, "plain message [ Undo ] [ x ]") {
		t.Fatalf("row 1 = %q, want Show's message as the template's Text", got)
	}
	if _, ok := tmpl.seen[0][ToastDismissKey].(gooey.Action); !ok {
		t.Fatalf("the toast's values carry no %s command", ToastDismissKey)
	}
	if _, leaked := mine[ToastDismissKey]; leaked {
		t.Fatal("ShowWith wrote into the caller's map")
	}
}

// _dismiss takes its own toast down, and only that one. A value the
// caller supplied under the reserved key is replaced, not honoured.
func TestTheDismissValueTakesItsToastDown(t *testing.T) {
	host, tmpl, _, _, _ := actionPage(40, 5, false)
	ran := false
	first := host.ShowWith(map[string]any{ToastDismissKey: gooey.Command(func() { ran = true })})
	host.ShowWith(nil)

	tmpl.seen[0][ToastDismissKey].(gooey.Action).Run()
	if ran {
		t.Fatal("a caller-supplied _dismiss ran; the key is reserved for the built-in")
	}
	if len(host.toasts) != 1 || host.toasts[0] == first {
		t.Fatalf("after _dismiss on the first toast the host holds %v, want only the second", host.toasts)
	}
}

// Running a toast's action dismisses the toast AFTER the action runs —
// a gooey.Action and a plain func() alike — and a refused action
// neither runs nor dismisses.
func TestRunningAToastActionDismissesItsToast(t *testing.T) {
	host, tmpl, _, _, _ := actionPage(40, 5, false)
	var order []string
	host.ShowWith(map[string]any{"Undo": gooey.Command(func() {
		order = append(order, "undo")
		if len(host.toasts) != 1 {
			order = append(order, "already dismissed")
		}
	})})
	tmpl.undo[0].Click.Run()
	if strings.Join(order, ",") != "undo" || len(host.toasts) != 0 {
		t.Fatalf("ran %v and left %d toasts; want the action to run first and then the toast to go", order, len(host.toasts))
	}

	// The values themselves are passed through unwrapped: an action the
	// template does not invoke — a change notification, a tick — runs
	// and leaves the toast up (review of #627).
	changed := 0
	kept := host.ShowWith(map[string]any{"Undo": gooey.Command(func() {}), "Changed": gooey.Command(func() { changed++ })})
	tmpl.seen[1]["Changed"].(gooey.Action).Run()
	if changed != 1 || len(host.toasts) != 1 || host.toasts[0] != kept {
		t.Fatalf("an unwrapped value ran %d times and left %d toasts; it must run and leave the toast up", changed, len(host.toasts))
	}
	host.Dismiss(kept)

	off := prop.NewSource(false)
	refused := host.ShowWith(map[string]any{"Undo": gooey.NewCommand(func() { t.Fatal("a disabled command ran") }).When(off)})
	tmpl.undo[2].Click.Run()
	if len(host.toasts) != 1 || host.toasts[0] != refused {
		t.Fatal("a refused action dismissed its toast")
	}

	// wrap is idempotent, so a template that wraps an action it found in
	// its values does not dismiss twice through two layers.
	w := refused.wrap(gooey.Command(func() {}))
	if refused.wrap(w) != w {
		t.Fatal("wrapping an action already wrapped for this toast wrapped it again")
	}
}

// A template that fails does not lose the toast: it falls back to the
// bar and shows the error, and Err returns it.
func TestAFailingTemplateShowsItsErrorAsABar(t *testing.T) {
	boom := errors.New("boom")
	host, page, _ := toastPage(40, 3)
	host.Template = func(map[string]any, func(gooey.Action) gooey.Action) (gooey.Component, error) {
		return nil, boom
	}
	c := gooey.NewComposer(page, 40, 3)
	c.Frame()
	toast := host.Show("hello")
	c.Frame()
	if !errors.Is(toast.Err(), boom) {
		t.Fatalf("Err() = %v, want the template's error", toast.Err())
	}
	if got := row(c.Cells(), 0); !strings.HasSuffix(got, " toast: boom") {
		t.Fatalf("row 0 = %q, want the error shown as a bar", got)
	}
}

// Placement: corner, inset, stack order and the cap. Bounds rather than
// cells, so a wrong column is named exactly.
func TestToastPlacement(t *testing.T) {
	const W, H = 20, 6
	for _, tc := range []struct {
		name  string
		setup func(*ToastHost)
		// want[i] is toast i's rect (oldest first)
		want []gooey.Rect
	}{
		{"default is top-right, newest below", func(*ToastHost) {},
			[]gooey.Rect{{X: 17, Y: 0, W: 3, H: 1}, {X: 16, Y: 1, W: 4, H: 1}}},
		{"top-left", func(h *ToastHost) { h.Corner = ToastTopLeft },
			[]gooey.Rect{{X: 0, Y: 0, W: 3, H: 1}, {X: 0, Y: 1, W: 4, H: 1}}},
		{"bottom-right stacks on the bottom edge", func(h *ToastHost) { h.Corner = ToastBottomRight },
			[]gooey.Rect{{X: 17, Y: 4, W: 3, H: 1}, {X: 16, Y: 5, W: 4, H: 1}}},
		{"bottom-left, newest on top", func(h *ToastHost) { h.Corner, h.Stack = ToastBottomLeft, ToastStackUp },
			[]gooey.Rect{{X: 0, Y: 5, W: 3, H: 1}, {X: 0, Y: 4, W: 4, H: 1}}},
		{"top-right, newest on top", func(h *ToastHost) { h.Stack = ToastStackUp },
			[]gooey.Rect{{X: 17, Y: 1, W: 3, H: 1}, {X: 16, Y: 0, W: 4, H: 1}}},
		{"inset from the corner's two edges", func(h *ToastHost) { h.Inset = gooey.Thickness{L: 5, T: 1, R: 2, B: 3} },
			[]gooey.Rect{{X: 15, Y: 1, W: 3, H: 1}, {X: 14, Y: 2, W: 4, H: 1}}},
		{"inset at a bottom-left corner", func(h *ToastHost) {
			h.Corner, h.Inset = ToastBottomLeft, gooey.Thickness{L: 2, T: 0, R: 0, B: 1}
		}, []gooey.Rect{{X: 2, Y: 3, W: 3, H: 1}, {X: 2, Y: 4, W: 4, H: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, page, _ := toastPage(W, H)
			tc.setup(host)
			c := gooey.NewComposer(page, W, H)
			c.Frame()
			a, b := host.ShowFor("a", -1), host.ShowFor("bb", -1)
			c.Frame()
			for i, toast := range []*Toast{a, b} {
				if got := toast.Bounds(); got != tc.want[i] {
					t.Errorf("toast %d at %+v, want %+v", i, got, tc.want[i])
				}
			}
		})
	}
}

// MaxVisible dismisses the OLDEST when one more is shown; zero is no cap.
func TestMaxVisibleDismissesTheOldest(t *testing.T) {
	host, _, _ := toastPage(20, 6)
	host.MaxVisible = 2
	a := host.ShowFor("a", -1)
	b := host.ShowFor("b", -1)
	cc := host.ShowFor("c", -1)
	if len(host.toasts) != 2 || host.toasts[0] != b || host.toasts[1] != cc {
		t.Fatalf("after three shows under a cap of 2 the host holds %v, want [b c]", host.toasts)
	}
	host.Dismiss(a) // already gone: idempotent
	host.MaxVisible = 0
	host.ShowFor("d", -1)
	host.ShowFor("e", -1)
	if len(host.toasts) != 4 {
		t.Fatalf("with no cap the host holds %d toasts, want 4", len(host.toasts))
	}
}

// A templated toast's EMPTY AREA passes the pointer to the page; its
// button takes the press, runs the toast's action, and the toast goes.
func TestATemplatedToastPassesItsEmptyAreaAndKeepsItsButtons(t *testing.T) {
	host, tmpl, _, content, page := actionPage(40, 5, false)
	c := gooey.NewComposer(page, 40, 5)
	c.Frame()
	undone := 0
	toast := host.ShowWith(map[string]any{ToastTextKey: "deployed", "Undo": gooey.Command(func() { undone++ })})
	c.Frame()

	r := toast.surfaceBounds()
	if hit := c.Focus().HitTest(r.X, r.Y); hit != gooey.Component(content) {
		t.Fatalf("a press on the toast's text hit %T, want the page content beneath it", hit)
	}
	u := tmpl.undo[0].Bounds()
	if hit := c.Focus().HitTest(u.X, u.Y); hit != gooey.Component(tmpl.undo[0]) {
		t.Fatalf("a press on the toast's Undo button hit %T, want the button", hit)
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: u.X, Y: u.Y})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: u.X, Y: u.Y})
	if undone != 1 {
		t.Fatalf("clicking Undo ran the action %d times, want 1", undone)
	}
	if len(host.toasts) != 0 {
		t.Fatal("running the toast's action did not dismiss the toast")
	}
}

// The pointer on a toast PAUSES its timer, and leaving resumes it with
// the time it had left — not a fresh duration. A fake clock measures the
// stretch; the real timer is what has to post (or not) in time.
func TestThePointerPausesTheTimerAndLeavingResumesTheRemainder(t *testing.T) {
	host, page, _ := toastPage(30, 4)
	d := gooey.NewDispatcher()
	c := gooey.NewComposer(page, 30, 4)
	c.Start(d)
	t.Cleanup(c.Close)
	c.Frame()
	now := time.Unix(1000, 0)
	host.now = func() time.Time { return now }

	toast := host.ShowFor("hold", 5*time.Second)
	c.Frame()
	now = now.Add(5*time.Second - 20*time.Millisecond)
	r := toast.Bounds()
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: r.X, Y: r.Y})
	if !toast.paused {
		t.Fatal("the pointer on the toast did not pause its timer")
	}
	if toast.remaining != 20*time.Millisecond {
		t.Fatalf("paused with %v left, want the 20ms the clock had not used", toast.remaining)
	}

	// Leaving resumes with the 20ms, which posts well inside waitFor's
	// deadline; a fresh 5s would not.
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: 0, Y: 3})
	if toast.paused {
		t.Fatal("moving off the toast did not resume its timer")
	}
	waitFor(t, "the resumed expiry", func() bool {
		d.Drain()
		return len(host.toasts) == 0
	})
}

// A paused toast outlives the deadline its timer was armed with: the
// expiry that stretch posts is stale by the time it arrives, and the
// toast stays up for as long as the pointer does.
func TestAPausedToastOutlivesItsOriginalDeadline(t *testing.T) {
	host, page, _ := toastPage(30, 4)
	d := gooey.NewDispatcher()
	c := gooey.NewComposer(page, 30, 4)
	c.Start(d)
	t.Cleanup(c.Close)
	c.Frame()

	toast := host.ShowFor("hold", 20*time.Millisecond)
	c.Frame()
	r := toast.Bounds()
	c.HandleMouse(input.MouseEvent{Kind: input.MouseMove, X: r.X, Y: r.Y})
	waitFor(t, "the first stretch's expiry to arrive", func() bool { return d.Pending() > 0 })
	d.Drain()
	if len(host.toasts) != 1 {
		t.Fatal("the expiry armed before the pause dismissed a paused toast")
	}
}

// The keyboard, jump in first: a toast never takes focus on its own; a
// page key bound to FocusCommand moves focus into the newest toast; focus
// inside pauses the timer; esc, bound by the template to _unfocus, gives
// focus back and resumes it; and running the toast's action from the
// keyboard dismisses it and gives focus back too.
func TestFocusCommandJumpsInAndUnfocusGivesFocusBack(t *testing.T) {
	host, tmpl, edit, _, page := actionPage(40, 5, false)
	c := gooey.NewComposer(page, 40, 5)
	c.Frame()
	m := c.Focus()
	if m.Focused() != gooey.Component(edit) {
		t.Fatalf("focus starts on %T, want the page's Edit button", m.Focused())
	}
	if c.HandleKey(altN) {
		t.Fatal("alt+n was consumed with no toast up; FocusCommand's condition must let it through")
	}

	undone := 0
	toast := host.ShowWith(map[string]any{"Undo": gooey.Command(func() { undone++ })})
	c.Frame()
	if m.Focused() != gooey.Component(edit) {
		t.Fatalf("showing a toast moved focus to %T; a toast never takes focus on its own", m.Focused())
	}
	if toast.paused {
		t.Fatal("the toast is paused before anything pointed at it or focused it")
	}

	if !c.HandleKey(altN) {
		t.Fatal("alt+n with a toast up was not consumed")
	}
	if m.Focused() != gooey.Component(tmpl.undo[0]) {
		t.Fatalf("FocusCommand focused %T, want the toast's first focus stop", m.Focused())
	}
	if !toast.paused {
		t.Fatal("focus inside the toast did not pause its timer")
	}

	c.HandleKey(input.Named(input.KeyEsc))
	if m.Focused() != gooey.Component(edit) {
		t.Fatalf("esc gave focus to %T, want the Edit button it came from", m.Focused())
	}
	if toast.paused {
		t.Fatal("focus leaving the toast did not resume its timer")
	}
	if len(host.toasts) != 1 {
		t.Fatal("esc dismissed the toast; it only gives focus back")
	}

	// tab is a user's move too: it reaches the toast's buttons in tree
	// order and is not redirected out.
	c.HandleKey(input.Named(input.KeyTab))
	if m.Focused() != gooey.Component(tmpl.undo[0]) {
		t.Fatalf("tab from Edit focused %T, want the toast's Undo (next in tree order)", m.Focused())
	}
	c.HandleKey(input.Named(input.KeyEsc))

	c.HandleKey(altN)
	c.HandleKey(input.Named(input.KeyEnter))
	if undone != 1 || len(host.toasts) != 0 {
		t.Fatalf("enter on Undo ran it %d times and left %d toasts", undone, len(host.toasts))
	}
	if m.Focused() != gooey.Component(edit) {
		t.Fatalf("dismissing the focused toast left focus on %T, want Edit", m.Focused())
	}
}

// The host claims no key of its own: with no binding on the page, alt+n
// does nothing even with a toast up. And FocusCommand's condition is "a
// toast with a focus stop is up": a plain bar has none, so it stays
// false, and it follows shows and dismissals.
func TestTheHostClaimsNoKeyAndItsCommandsFollowTheToasts(t *testing.T) {
	tmpl := &actionToast{}
	host := &ToastHost{Template: tmpl.build}
	edit := &Button{Content: Str("Edit")}
	page := &Canvas{Children: []gooey.Component{edit, host}}
	c := gooey.NewComposer(page, 40, 5)
	c.Frame()
	host.ShowWith(nil)
	c.Frame()
	if c.HandleKey(altN) {
		t.Fatal("alt+n was consumed with no binding on the page; the host must claim no key")
	}

	plain := &ToastHost{}
	focus, all := plain.FocusCommand(), plain.DismissAllCommand()
	if focus.CanExecute() || all.CanExecute() {
		t.Fatal("a host with no toasts offers its commands")
	}
	plain.Show("hello")
	if focus.CanExecute() {
		t.Fatal("FocusCommand is enabled for a plain bar, which has no focus stop")
	}
	if !all.CanExecute() {
		t.Fatal("DismissAllCommand is disabled with a toast up")
	}
	plain.Template = tmpl.build
	plain.ShowWith(nil)
	if !focus.CanExecute() {
		t.Fatal("FocusCommand is disabled with a toast that has buttons")
	}
	all.Run()
	if len(plain.toasts) != 0 || focus.CanExecute() || all.CanExecute() {
		t.Fatalf("DismissAll left %d toasts or left a command enabled", len(plain.toasts))
	}
}

// Focus given back to a component that has LEFT the tree goes to the
// first stop outside the layer instead — the normal default, minus the
// toasts.
func TestGivingFocusBackFallsBackWhenItsOwnerIsGone(t *testing.T) {
	host, _, edit, _, page := actionPage(40, 5, false)
	other := &Button{Content: Str("Other")}
	gooey.LayoutOf(other).Top = 2
	page.Children = []gooey.Component{other, edit, host}
	c := gooey.NewComposer(page, 40, 5)
	c.Frame()
	c.Focus().SetFocus(edit)
	host.ShowWith(nil)
	c.Frame()
	c.HandleKey(altN)

	page.Children = []gooey.Component{other, host} // Edit leaves the tree
	c.InvalidateStructure()
	c.Frame()
	c.HandleKey(input.Named(input.KeyEsc))
	if c.Focus().Focused() != gooey.Component(other) {
		t.Fatalf("esc with its return target gone focused %T, want the first stop outside the layer", c.Focus().Focused())
	}
}

// Focus the framework PLACES — the first stop of a new input tree, or
// the fallback when the focused component vanishes — must not land in a
// toast, even when the host is declared first and its toasts' buttons
// lead the focus order.
func TestAToastNeverTakesFocusOnItsOwn(t *testing.T) {
	host, _, edit, _, page := actionPage(40, 5, true)
	host.ShowWith(nil) // up before the composition exists
	c := gooey.NewComposer(page, 40, 5)
	c.Frame()
	if f := c.Focus().Focused(); f != gooey.Component(edit) {
		t.Fatalf("a new input tree focused %T, want the page's Edit button", f)
	}

	// The re-sync fallback: the focused component leaves the tree.
	other := &Button{Content: Str("Other")}
	page.Children = []gooey.Component{host, page.Children[1], other}
	c.InvalidateStructure()
	c.Frame()
	if f := c.Focus().Focused(); f != gooey.Component(other) {
		t.Fatalf("the re-sync fallback focused %T, want the first stop outside the layer", f)
	}
}

// A clipped toast is out of the tab order, not only out of FocusNewest:
// tab from the page goes to the toast that is on screen and back to the
// page, and never to a button nothing paints (review of #627). Once there
// is room again the toast is laid out and reachable as before.
func TestTabSkipsAClippedToast(t *testing.T) {
	host, tmpl, edit, _, page := actionPage(40, 1, false)
	c := gooey.NewComposer(page, 40, 1)
	c.Frame()
	host.ShowFor("old", -1)
	newest := host.ShowFor("new", -1)
	c.Frame()
	m := c.Focus()
	if m.Focused() != gooey.Component(edit) {
		t.Fatalf("precondition: focus is on %T, want the page's button", m.Focused())
	}
	for range len(m.Order()) {
		c.HandleKey(input.Named(input.KeyTab))
		if m.Focused() == gooey.Component(tmpl.undo[0]) {
			t.Fatal("tab focused a button in a clipped toast")
		}
	}

	m.SetFocus(edit)
	host.Dismiss(newest)
	c.Frame()
	if got := row(c.Cells(), 0); !strings.Contains(got, "old [ Undo ]") {
		t.Fatalf("row 0 = %q, want the clipped toast back once there is room", got)
	}
	c.HandleKey(input.Named(input.KeyTab))
	if m.Focused() != gooey.Component(tmpl.undo[0]) {
		t.Fatal("tab does not reach a toast that is no longer clipped")
	}
}

// A toast pushed out while it holds focus gives focus back and its timer
// runs again. Kept, focus would send every key to a button nobody can see
// and hold the toast forever (review of #627).
func TestAToastClippedWhileFocusedGivesFocusBackAndResumes(t *testing.T) {
	host, tmpl, edit, _, page := actionPage(40, 1, false)
	c := gooey.NewComposer(page, 40, 1)
	c.Frame()
	old := host.ShowFor("old", time.Minute)
	c.Frame()
	c.HandleKey(altN)
	if m := c.Focus(); m.Focused() != gooey.Component(tmpl.undo[0]) || !old.paused {
		t.Fatal("precondition: the toast does not hold focus with its timer paused")
	}
	host.ShowFor("new", -1)
	c.Frame()
	if got := c.Focus().Focused(); got != gooey.Component(edit) {
		t.Fatalf("focus is on %T after its toast was clipped, want the page's button back", got)
	}
	if old.paused {
		t.Fatal("a clipped toast still holds its timer")
	}
}

// With no focus stop outside the layer, focus in a clipped toast moves to
// the newest toast on screen rather than staying where nobody can see it.
func TestFocusInAClippedToastMovesToAVisibleOneWhenThePageHasNoStop(t *testing.T) {
	tmpl := &actionToast{}
	host := &ToastHost{Template: tmpl.build}
	page := &Canvas{Children: []gooey.Component{&Text{Content: Str("page")}, host}}
	c := gooey.NewComposer(page, 40, 1)
	c.Frame()
	host.ShowFor("old", time.Minute)
	c.Frame()
	host.FocusNewest()
	host.ShowFor("new", -1)
	// Two frames: the new toast joins the input tree after the first one's
	// layout, so focus can move to it from the second on (see FocusNewest).
	c.Frame()
	c.Frame()
	if got := c.Focus().Focused(); got != gooey.Component(tmpl.undo[1]) {
		t.Fatalf("focus is on %T, want the visible toast's first button", got)
	}
}

// With no focus stop outside the layer and none in a toast on screen, a
// clipped toast's button is not left holding the keyboard, not even after
// the re-sync that looks for a new first stop (review of #627).
func TestFocusLeavesAClippedToastWhenNothingElseTakesIt(t *testing.T) {
	tmpl := &actionToast{}
	host := &ToastHost{Template: tmpl.build}
	page := &Canvas{Children: []gooey.Component{&Text{Content: Str("page")}, host}}
	c := gooey.NewComposer(page, 40, 1)
	c.Frame()
	host.ShowFor("old", -1)
	c.Frame()
	if !host.FocusNewest() {
		t.Fatal("precondition: the toast takes no focus")
	}
	host.Template = nil
	plain := host.ShowFor("new", -1)
	for i := range 3 {
		c.Frame()
		if got := c.Focus().Focused(); got != nil {
			t.Fatalf("frame %d: focus is on %T, want nothing: its toast is clipped", i, got)
		}
	}
	host.Dismiss(plain)
	c.Frame()
	c.Frame()
	if got := c.Focus().Focused(); got != gooey.Component(tmpl.undo[0]) {
		t.Fatalf("focus is on %T once there is room again, want the toast's first button", got)
	}
}
