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
	"os"
	"strconv"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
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
}

// Message is a gooey.view.v0 tree message.
type Message struct {
	V     int    `json:"v"`
	Rev   int    `json:"rev"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	Title string `json:"title"`
	Root  *Node  `json:"root"`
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
	Children  []*Node        `json:"children,omitempty"`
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

// Style is a resolved render.Style. A colour is "#rrggbb"; an unset one
// is omitted (the page's default).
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
	m := Message{Title: title}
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
		return nil
	})
	return m, err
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
	if tb, ok := c.(*components.TextBox); ok {
		at := tb.Caret()
		n.Caret = &at
		if lo, hi, ok := tb.Selection(); ok {
			n.Selection = &[2]int{lo, hi}
		}
	}
	n.Style = styleOf(c)
	if ct, ok := c.(gooey.Container); ok && depth < gooey.MaxLayoutDepth {
		for i, ch := range ct.ChildComponents() {
			if ch != nil {
				n.Children = append(n.Children, mirror(ch, id+"/"+strconv.Itoa(i), names, fm, depth+1))
			}
		}
	}
	return n
}

// scalar keeps the Value types the message carries (string, number,
// bool) and drops the rest.
func scalar(v any) any {
	switch v.(type) {
	case string, bool, int, int64, float64:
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
	return &Style{Fg: hexOf(st.Fg), Bg: hexOf(st.Bg), Bold: st.Bold, Dim: st.Dim, Underline: st.Underline, Reverse: st.Reverse}
}

func hexOf(c render.Color) string {
	if !c.Set {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// ErrClose is Apply's answer to a close event: the caller ends the App.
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
	Close *struct{} `json:"close"`
}

// DroppedError is Apply's error for an event it did not apply. It never
// holds the event's text: keys carry what the user typed, a password
// field's included, and the player's stderr is shown to the user and may
// be kept.
type DroppedError struct {
	// Kind is the event's kind ("keys", "click", "close"), "unknown" for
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

// Apply parses one input event and sends it into the app through svc,
// on the UI goroutine through bridge: keys as SendKeys, a click as a left
// press and release at its cell. A close event returns ErrClose and
// changes nothing; an event it cannot parse or send returns a
// *DroppedError.
func Apply(svc *control.Service, bridge *control.Bridge, raw []byte) error {
	ev, kind, err := decode(raw)
	if err != nil {
		return err
	}
	drop := func(reason string) error { return &DroppedError{Kind: kind, Len: len(raw), Reason: reason} }
	switch {
	case ev.Close != nil:
		return ErrClose
	case ev.Keys != nil:
		return refused(kind, len(raw), bridge.Do(func() error {
			_, err := svc.SendKeys(ev.Keys.Text, ev.Keys.Gestures)
			return err
		}))
	case ev.Click == nil:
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
		return drop("unknown", "names none or several of keys, click and close")
	}
	kind := "unknown"
	for k := range fields {
		if k == "keys" || k == "click" || k == "close" {
			kind = k
		}
	}
	if kind == "unknown" {
		return drop(kind, "names none of keys, click and close")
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
// error. Loop returns when ctx is done or the app has quit.
func Loop(ctx context.Context, app Host, mctx *markup.Context, title string, publish func(tree string), take func() []string) {
	svc := control.NewService(app, mctx)
	bridge := control.NewBridge(app.Post, 0)
	tick := time.NewTicker(pace)
	defer tick.Stop()
	var last []byte
	rev := 0
	lastErr := ""
	for {
		batch := take()
		for _, raw := range batch {
			if ev, _, err := decode([]byte(raw)); err == nil && ev.Close != nil {
				app.Quit()
				return
			}
		}
		for _, raw := range batch {
			switch err := Apply(svc, bridge, []byte(raw)); {
			case errors.Is(err, ErrClose):
				app.Quit()
				return
			case err != nil:
				fmt.Fprintln(errOut, "gooey:", err) // a *DroppedError: no text of the event
			}
		}
		m, err := Tree(bridge, app, mctx, title)
		switch {
		case err == nil:
			lastErr = ""
			if key, err := json.Marshal(m); err != nil {
				fmt.Fprintln(errOut, "gooey: view:", err)
			} else if !bytes.Equal(key, last) {
				last = key
				rev++
				m.Rev = rev
				tree, _ := json.Marshal(m) // marshalled once above
				publish(string(tree))
			}
		case !errors.Is(err, errNoTree) && err.Error() != lastErr:
			lastErr = err.Error()
			fmt.Fprintln(errOut, "gooey: view: reading the tree:", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-app.Done():
			return
		case <-tick.C:
		}
	}
}
