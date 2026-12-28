// Package view is the player's view mode: it mirrors a running App as
// gooey.view.v0 tree messages and feeds a view's input events into the
// App's one input stream (docs/specs/2026-12-21-gooey-web-engine.md,
// Surface 2). The player wires it to the gooey:host/view import
// (wit/exports/export_wasi_cli_run/run.go); it has no WebAssembly in it,
// so it tests natively.
package view

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/hosts/player/internal/escape"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// Host is what the view loop needs of a running app. *gooey.App
// implements it.
type Host interface {
	control.Host
	// Size is the app's layout size in cells. UI goroutine only.
	Size() (cols, rows int)
	// Done is closed once the app has quit.
	Done() <-chan struct{}
	// Quit ends the app, as its quit key does.
	Quit()
	// SetCaps says what the page can show from now on, and has the app
	// paint again for it. UI goroutine only.
	SetCaps(term.Caps)
}

// Message is a gooey.view.v0 tree message.
type Message struct {
	V     int    `json:"v"`
	Rev   int    `json:"rev"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	Title string `json:"title"`
	// Render is markup.RenderDesktop when the page draws the tree's
	// controls as a desktop's, over the cells; else it is empty.
	Render string `json:"render,omitempty"`
	Root   *Node  `json:"root"`
	// Screen is what the page draws.
	Screen *Screen `json:"screen"`
}

// Node is one element of the tree. Every field but Role and Bounds is
// omitted when empty; Caret is present on every TextBox, 0 included.
type Node struct {
	// ID is the position path: "r", then "r/0", "r/0/2", each part the
	// index among the parent's children.
	ID        string         `json:"id"`
	Name      string         `json:"name,omitempty"`
	Role      string         `json:"role"`
	Label     string         `json:"label,omitempty"`
	Value     any            `json:"value,omitempty"`
	States    *States        `json:"states,omitempty"`
	Hints     map[string]any `json:"hints,omitempty"`
	Focused   bool           `json:"focused,omitempty"`
	Hovered   bool           `json:"hovered,omitempty"`
	Bounds    Rect           `json:"bounds"`
	Caret     *int           `json:"caret,omitempty"`
	Selection *[2]int        `json:"selection,omitempty"`
	Style     *Style         `json:"style,omitempty"`
	// Covered, set only on a control or a frame and only for
	// markup.RenderDesktop, is true where something drawn later lies over
	// the element or part of it is outside what holds it: the page leaves
	// that element as its cells.
	Covered  bool    `json:"covered,omitempty"`
	Children []*Node `json:"children,omitempty"`
}

// States is gooey.States in the message's spelling.
type States struct {
	Disabled bool   `json:"disabled,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Selected bool   `json:"selected,omitempty"`
	Busy     bool   `json:"busy,omitempty"`
	Invalid  string `json:"invalid,omitempty"`
}

// Rect is an element's cell rectangle in the app's layout.
type Rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Style is a resolved render.Style. A colour is "#rrggbb", or "#rrggbbaa"
// for one that lets what is under it show; an unset one is omitted (the
// page's default).
type Style struct {
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
	Bold      bool   `json:"bold,omitempty"`
	Dim       bool   `json:"dim,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Reverse   bool   `json:"reverse,omitempty"`
}

// errNoTree is Tree's answer before the app has built its tree.
var errNoTree = errors.New("view: the app has no tree yet")

// Tree reads app's tree on the UI goroutine, through bridge, and returns
// it as a tree message titled title, with Rev 0: Loop numbers the
// messages it publishes. mctx is the context the app was built against;
// its Named elements give the nodes their names.
func Tree(bridge *control.Bridge, app Host, mctx *markup.Context, title string) (Message, error) {
	return tree(bridge, app, mctx, title, "", &drawer{})
}

func tree(bridge *control.Bridge, app Host, mctx *markup.Context, title, render string, d *drawer) (Message, error) {
	m := Message{Title: title}
	if render == markup.RenderDesktop {
		m.Render = render
	}
	err := bridge.Do(func() error {
		c := app.Composer()
		if c == nil || c.Root() == nil {
			return errNoTree
		}
		names := map[gooey.Component]string{}
		if mctx != nil {
			for k, v := range mctx.Named {
				names[v] = k
			}
		}
		m.Cols, m.Rows = app.Size()
		m.Root = mirror(c.Root(), "r", names, c.Focus(), 0)
		if m.Render != "" {
			d.covered(c, m.Root)
		}
		m.Screen = d.screen(c)
		return nil
	})
	if err != nil {
		return Message{}, err // a round given up on may still be writing m
	}
	return m, nil
}

// mirror is the node for c and its subtree, depth levels below the root.
// It stops at gooey.MaxLayoutDepth, the depth layout itself stops at: a
// tree that deep is a cycle in practice, and the node there has no
// children. UI goroutine only.
func mirror(c gooey.Component, id string, names map[gooey.Component]string, fm *gooey.FocusManager, depth int) *Node {
	s := gooey.SemanticsOf(c)
	n := &Node{ID: id, Name: names[c], Role: string(s.Role), Label: s.Name, Value: scalar(s.Value), Hints: s.Hints}
	if s.States != (gooey.States{}) {
		n.States = &States{Disabled: s.States.Disabled, Checked: s.States.Checked, Selected: s.States.Selected,
			Busy: s.States.Busy, Invalid: s.States.Invalid}
	}
	n.Focused = fm.Focused() == c
	n.Hovered = fm.Hovered() == c
	if b, ok := c.(gooey.Bounded); ok {
		r := b.Bounds()
		n.Bounds = Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}
	}
	if ed, ok := c.(editor); ok {
		at := ed.Caret()
		n.Caret = &at
		if lo, hi, ok := ed.Selection(); ok {
			n.Selection = &[2]int{lo, hi}
		}
	}
	if v, ok := n.Value.(string); ok && s.Role == gooey.RoleField && s.Hints["kind"] == "password" {
		// The clear text is never in the tree; the screen holds what the
		// component painted, which has to be bullets too. One per rune
		// keeps caret and selection, which count runes, in place.
		n.Value = strings.Repeat("•", utf8.RuneCountInString(v))
	}
	if sg, ok := c.(*components.Segmented); ok && s.Role == gooey.RoleChoice && !sg.Vertical && sg.Child == nil {
		if opts, ok := s.Hints["options"].([]string); ok {
			n.Hints = maps.Clone(s.Hints)
			n.Hints["spans"] = components.SegmentSpans(sg.Bounds(), opts)
		}
	}
	n.Style = styleOf(c)
	if ct, ok := c.(gooey.Container); ok && depth < gooey.MaxLayoutDepth {
		for i, ch := range ct.ChildComponents() {
			// A Hidden or Collapsed child is not drawn in the terminal, so
			// the page does not draw it either. Its index stays spent: ids
			// name positions, and a sibling's must not move when it hides.
			if ch != nil && shown(ch) {
				n.Children = append(n.Children, mirror(ch, id+"/"+strconv.Itoa(i), names, fm, depth+1))
			}
		}
	}
	return n
}

// shown reports whether c is drawn. A component with no Layout always is.
func shown(c gooey.Component) bool {
	l := gooey.LayoutOf(c)
	return l == nil || l.Visibility == gooey.Visible
}

// editor is a component with a text caret and selection, both in runes:
// components.TextBox and whatever embeds it.
type editor interface {
	Caret() int
	Selection() (lo, hi int, ok bool)
}

// scalar keeps the Value types the message carries (string, number,
// bool) and drops the rest, NaN and the infinities among them: JSON has
// no text for those, and one would keep every tree from the view.
func scalar(v any) any {
	switch v := v.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return v
	case string, bool, int, int64:
		return v
	}
	return nil
}

// styleOf is the resolved style of the components that carry one, nil
// for the rest and for an empty style.
func styleOf(c gooey.Component) *Style {
	var p *prop.Property[render.Style]
	switch x := c.(type) {
	case *components.Text:
		p = x.Style
	case *components.Button:
		p = x.Style
	case *components.Checkbox:
		p = x.Style
	case *components.Border:
		p = x.Style
	case *components.TextBox:
		p = x.Style
	case *components.Gauge:
		p = x.Style
	case *components.ProgressBar:
		p = x.Style
	case *components.Tabs:
		p = x.Style
	case *components.MenuBar:
		p = x.Style
	case *components.Sparkline:
		p = x.Style
	case *components.Spinner:
		p = x.Style
	case *components.Toggle:
		p = x.Style
	case *components.Segmented:
		p = x.Style
	}
	if p == nil {
		return nil
	}
	st := p.Get()
	if st == (render.Style{}) {
		return nil
	}
	return cssOf(st)
}

func cssOf(st render.Style) *Style {
	return &Style{Fg: hexOf(st.Fg), Bg: hexOf(st.Bg), Bold: st.Bold, Dim: st.Dim, Underline: st.Underline, Reverse: st.Reverse}
}

func hexOf(c render.Color) string {
	if !c.Set {
		return ""
	}
	if c.Translucent() {
		return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.Alpha())
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// ErrClose is Apply's answer to an event that ends the App: a close, or
// the App's quit key when nothing in the App took it.
var ErrClose = errors.New("view: close")

// event is one gooey.view.v0 input event; exactly one field is set.
type event struct {
	Keys *struct {
		Text     string   `json:"text"`
		Gestures []string `json:"gestures"`
	} `json:"keys"`
	Click *struct {
		X *int `json:"x"`
		Y *int `json:"y"`
	} `json:"click"`
	Mouse *struct {
		Kind   string `json:"kind"`
		X      *int   `json:"x"`
		Y      *int   `json:"y"`
		Button string `json:"button"`
		Ctrl   bool   `json:"ctrl"`
		Alt    bool   `json:"alt"`
		Shift  bool   `json:"shift"`
	} `json:"mouse"`
	Resize *struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	} `json:"resize"`
	Paste *struct {
		Text *string `json:"text"`
	} `json:"paste"`
	Render *string   `json:"render"`
	Close  *struct{} `json:"close"`
}

// DroppedError is Apply's error for an event it did not apply. It never
// holds the event's text: keys carry what the user typed, a password
// field's included, and the player's stderr is shown to the user and may
// be kept.
type DroppedError struct {
	// Kind is the event's kind ("keys", "click", "mouse", "resize", "paste", "render", "close"), "unknown" for
	// an object with no known kind, "unparsed" for one that is not a
	// JSON object.
	Kind string
	// Len is the event's length in bytes.
	Len int
	// Reason is a fixed phrase, never a quote of the event.
	Reason string
}

func (e *DroppedError) Error() string {
	return fmt.Sprintf("view: dropped an input event (kind %s, %d bytes): %s", e.Kind, e.Len, e.Reason)
}

// Apply parses one input event and sends it into app, on the UI
// goroutine through bridge: keys as svc.SendKeys, a click as a left press
// and release at its cell through svc.SendPointer, a mouse event as the one
// a terminal reports, a resize as the App's new size in cells, and a paste
// as one
// input.EventPaste to app's composition, what a terminal's bracketed
// paste delivers, so it reaches the focused component's paste handling
// and no key binding. A close event returns ErrClose and changes nothing,
// and ctrl+c returns it when nothing in the App took the key, as it quits
// the App in a terminal. A render event is Loop's own, which gives Apply
// only one that names no way to draw a page;
// an event it cannot parse or send returns a *DroppedError.
func Apply(app control.Host, svc *control.Service, bridge *control.Bridge, raw []byte) error {
	ev, kind, err := decode(raw)
	if err != nil {
		return err
	}
	drop := func(reason string) error { return &DroppedError{Kind: kind, Len: len(raw), Reason: reason} }
	switch {
	case ev.Close != nil:
		return ErrClose
	case ev.Render != nil:
		return drop("it names neither cells nor desktop")
	case ev.Keys != nil:
		quit := false
		err := bridge.Do(func() error {
			took, err := svc.SendKeys(ev.Keys.Text, ev.Keys.Gestures)
			// The gestures' answers follow the text's, one a rune.
			for i, g := range ev.Keys.Gestures {
				at := len(took) - len(ev.Keys.Gestures) + i
				quit = quit || g == quitKey && at >= 0 && !took[at]
			}
			return err
		})
		if err == nil && quit {
			return ErrClose
		}
		return refused(kind, len(raw), err)
	case ev.Mouse != nil:
		m, ok := mouseOf(ev)
		if !ok {
			return drop("a mouse event needs a known kind, x and y")
		}
		return refused(kind, len(raw), bridge.Do(func() error {
			c := app.Composer()
			if c == nil {
				return errNoTree
			}
			c.HandleMouse(m)
			return nil
		}))
	case ev.Resize != nil:
		cols, rows := ev.Resize.Cols, ev.Resize.Rows
		if cols < 1 || rows < 1 || cols > maxCols || rows > maxRows {
			return drop("a size out of range")
		}
		return refused(kind, len(raw), bridge.Do(func() error { return svc.Resize(cols, rows) }))
	case ev.Paste != nil:
		if ev.Paste.Text == nil {
			return drop("a paste needs text")
		}
		text := *ev.Paste.Text
		return refused(kind, len(raw), bridge.Do(func() error {
			c := app.Composer()
			if c == nil {
				return errNoTree
			}
			c.Handle(input.PasteOf(input.PasteEvent{Text: text}))
			return nil
		}))
	}
	if ev.Click == nil {
		return drop("its fields do not match the event's")
	}
	if ev.Click.X == nil || ev.Click.Y == nil {
		return drop("a click needs x and y")
	}
	x, y := *ev.Click.X, *ev.Click.Y
	return refused(kind, len(raw), bridge.Do(func() error {
		for _, k := range []control.PointerKind{control.PointerPress, control.PointerRelease} {
			if _, err := svc.SendPointer(control.Pointer{Kind: k, X: x, Y: y, Button: input.ButtonLeft}); err != nil {
				return err
			}
		}
		return nil
	}))
}

// quitKey is the App's quit key (gooey.WithQuitKeys' default), in gesture
// syntax. control's SendKeys goes around the App's own check for it.
const quitKey = "ctrl+c"

// The largest size a page may ask for, in cells.
const maxCols, maxRows = 1000, 500

// mouseOf is ev's mouse event as a terminal's decoder reports it.
func mouseOf(ev event) (input.MouseEvent, bool) {
	in := ev.Mouse
	kinds := map[string]input.MouseKind{"press": input.MousePress, "release": input.MouseRelease,
		"move": input.MouseMove, "wheelup": input.WheelUp, "wheeldown": input.WheelDown}
	buttons := map[string]input.MouseButton{"": input.ButtonNone, "left": input.ButtonLeft,
		"middle": input.ButtonMiddle, "right": input.ButtonRight}
	k, ok := kinds[in.Kind]
	b, known := buttons[in.Button]
	if !ok || !known || in.X == nil || in.Y == nil {
		return input.MouseEvent{}, false
	}
	m := input.MouseEvent{Kind: k, Button: b, X: *in.X, Y: *in.Y}
	for _, mod := range []struct {
		on  bool
		mod input.Mods
	}{{in.Ctrl, input.ModCtrl}, {in.Alt, input.ModAlt}, {in.Shift, input.ModShift}} {
		if mod.on {
			m.Mods |= mod.mod
		}
	}
	return m, true
}

// decode parses one input event and names its kind, or returns a
// *DroppedError.
func decode(raw []byte) (event, string, error) {
	drop := func(kind, reason string) (event, string, error) {
		return event{}, kind, &DroppedError{Kind: kind, Len: len(raw), Reason: reason}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return drop("unparsed", "not one JSON object")
	}
	if len(fields) != 1 {
		return drop("unknown", "names none or several of keys, click, mouse, resize, paste, render and close")
	}
	kind := "unknown"
	for k := range fields {
		switch k {
		case "keys", "click", "mouse", "resize", "paste", "render", "close":
			kind = k
		}
	}
	if kind == "unknown" {
		return drop(kind, "names none of keys, click, mouse, resize, paste, render and close")
	}
	var ev event
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		return drop(kind, "its fields do not match the event's")
	}
	return ev, kind, nil
}

// refused is a *DroppedError for an error sending an event, or nil. The
// error itself is not kept: control's errors can quote a gesture, and a
// panic's value can hold anything.
func refused(kind string, n int, err error) error {
	if err == nil {
		return nil
	}
	reason := "the app refused it"
	if _, ok := errors.AsType[*control.TimeoutError](err); ok {
		// The posted closure still runs once the UI goroutine reaches it.
		reason = "the app did not answer in time; it may still apply"
	} else if _, ok := errors.AsType[*control.PanicError](err); ok {
		reason = "the app panicked applying it"
	}
	return &DroppedError{Kind: kind, Len: n, Reason: reason}
}

// pace is how often the loop takes input and reads the tree.
const pace = 30 * time.Millisecond

// errOut is where Loop reports a dropped event or a failed read: the
// player's stderr. A test swaps it to read what Loop wrote.
var errOut io.Writer = os.Stderr

// Loop is the view loop. Every pace it applies the events take returns,
// in order, then reads app's tree and publishes it when its JSON
// changed, each message's rev one more than the last's, from 1. An event
// Apply refuses is dropped and written to stderr. A close event ends the
// App with Quit, as its quit key does, and the events taken with it are
// not applied: each waits on the UI goroutine, which would hold the close
// back. A tree read that fails is written to stderr once for each new
// error, and so is a hint JSON cannot hold, which the tree goes without;
// controls in either are escaped (escape.Controls), as the text can be a
// document's. render is how the page is drawn at first, its
// markup.PageSettings.Render; a render event says how from then on, and
// changes nothing in the App but what its pictures are drawn for. Loop
// returns when ctx is done or the app has quit; end ctx only once the
// app's run loop is over (control.Bridge.Until).
func Loop(ctx context.Context, app Host, mctx *markup.Context, title, render string, publish func(tree string), take func() []string) {
	svc := control.NewService(app, mctx)
	bridge := control.NewBridge(app.Post, 0).Until(ctx.Done())
	tick := time.NewTicker(pace)
	defer tick.Stop()
	var last []byte
	rev := 0
	lastErr := ""
	d := &drawer{desktop: render == markup.RenderDesktop}
	for {
		batch := take()
		for _, raw := range batch {
			if ev, _, err := decode([]byte(raw)); err == nil && ev.Close != nil {
				app.Quit()
				return
			}
		}
		for _, raw := range batch {
			if to, ok := renderIn(raw); ok {
				if err := bridge.Do(func() error { app.SetCaps(capsOf(to)); return nil }); err != nil && ctx.Err() == nil {
					fmt.Fprintln(errOut, "gooey:", refused("render", len(raw), err))
				}
				// The pictures kept are the size of the other look's cells.
				render, d = to, &drawer{desktop: to == markup.RenderDesktop}
				continue
			}
			switch err := Apply(app, svc, bridge, []byte(raw)); {
			case errors.Is(err, ErrClose):
				app.Quit()
				return
			case ctx.Err() != nil:
				return
			case err != nil:
				fmt.Fprintln(errOut, "gooey:", err) // a *DroppedError: no text of the event
			}
		}
		m, err := tree(bridge, app, mctx, title, render, d)
		if ctx.Err() != nil {
			return
		}
		problem := ""
		switch {
		case err == nil:
			key, err := json.Marshal(m)
			if err != nil {
				problem = "leaving out " + strings.Join(dropHints(m.Root), "; ")
				key, err = json.Marshal(m)
			}
			if err != nil {
				problem = err.Error()
			} else if !bytes.Equal(key, last) {
				last = key
				rev++
				m.Rev = rev
				tree, _ := json.Marshal(m) // marshalled once above
				publish(string(tree))
			}
		case !errors.Is(err, errNoTree):
			problem = "reading the tree: " + err.Error()
		default:
			problem = lastErr // no tree yet says nothing about the last error
		}
		if problem != "" && problem != lastErr {
			fmt.Fprintln(errOut, "gooey: view:", escape.Controls(problem))
		}
		lastErr = problem
		select {
		case <-ctx.Done():
			return
		case <-app.Done():
			return
		case <-tick.C:
		}
	}
}

// renderIn is how raw asks for the page to be drawn, if it is a render
// event that names a way.
func renderIn(raw string) (string, bool) {
	ev, _, err := decode([]byte(raw))
	if err != nil || ev.Render == nil || *ev.Render != markup.RenderCells && *ev.Render != markup.RenderDesktop {
		return "", false
	}
	return *ev.Render, true
}

// dropHints takes the hints JSON cannot hold (a func, a channel, a map
// with keys JSON has no text for) out of n and its subtree, and returns
// what it took, one line a hint. A component of an app's own can report
// any value, and one such hint would otherwise keep every later tree from
// the view. The component's own map is left as it is.
func dropHints(n *Node) []string {
	var dropped []string
	for _, k := range slices.Sorted(maps.Keys(n.Hints)) {
		if _, err := json.Marshal(n.Hints[k]); err != nil {
			hints := maps.Clone(n.Hints)
			delete(hints, k)
			n.Hints = hints
			dropped = append(dropped, fmt.Sprintf("hint %q of %s (%s): %v", k, n.ID, n.Role, err))
		}
	}
	for _, c := range n.Children {
		dropped = append(dropped, dropHints(c)...)
	}
	return dropped
}

// Link is a view's side of gooey:host/view: where the view loop
// publishes trees and where it takes input events.
type Link struct {
	Publish func(tree string)
	Take    func() []string
	// Render, when set, is used in place of the document's own
	// markup.PageSettings.Render.
	Render string
}

// Run is the player's run of a document: it loads name from fsys
// (load.Document) and runs it as an App until the App ends. With a link
// the view loop (Loop) runs beside the App, titled with name's base name.
// opts go to gooey.NewApp. An edit of the document that does not load
// leaves the page as it was, over the reason (page).
//
// Run returns nil after a close event or the App's own quit, the ends
// the player exits 0 after. A signal that ended the App is its
// *gooey.SignalError, which the player exits 128 plus the signal's
// number after. Any other end is its error, a document that fails to
// load among them, from one of two places: a
// document load.Document refuses comes back before the App exists, and
// content that fails to build comes back from app.Run, which builds it
// lazily, after starting the App's companions and before taking the
// App's terminal (App.Run).
func Run(fsys fs.FS, name string, host packs.Host, link *Link, opts ...gooey.Option) error {
	content, mctx, err := load.Document(fsys, name, nil, host)
	if err != nil {
		return err
	}
	render := ""
	if link != nil {
		s, err := markup.ReadPageSettings(fsys, name)
		if err != nil {
			return err
		}
		if render = s.Render; link.Render != "" {
			render = link.Render
		}
		opts = append(opts, options(render)...)
	}
	shown := &page{Content: content}
	app := gooey.NewApp(shown, opts...)
	shown.app = app
	// The App drains its own Dispatcher, so handler results go through
	// that one. The content is built inside app.Run, after this.
	mctx.Dispatcher = app.Dispatcher()
	if link != nil {
		ctx, stop := context.WithCancel(context.Background())
		looped := make(chan struct{})
		// Joined, so nothing calls the link after Run has returned.
		defer func() { stop(); <-looped }()
		go func() {
			defer close(looped)
			Loop(ctx, app, mctx, path.Base(name), render, link.Publish, link.Take)
		}()
	}
	return app.Run(context.Background())
}
