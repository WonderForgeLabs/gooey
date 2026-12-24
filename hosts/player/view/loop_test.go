package view

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

// These tests need no terminal: they drive styleOf, mirror, Apply and
// Loop against hosts that stand in for an App.

// fakeHost is a Host whose Post and Composer the test chooses.
type fakeHost struct {
	post     func(fn func())
	composer func() *gooey.Composer

	quit sync.Once
	done chan struct{}
}

func newFakeHost(post func(fn func()), composer func() *gooey.Composer) *fakeHost {
	return &fakeHost{post: post, composer: composer, done: make(chan struct{})}
}

func (h *fakeHost) Post(fn func())            { h.post(fn) }
func (h *fakeHost) Composer() *gooey.Composer { return h.composer() }
func (h *fakeHost) Swap(gooey.Component)      {}
func (h *fakeHost) Size() (int, int)          { return cols, rows }
func (h *fakeHost) SetCaps(term.Caps)         {}
func (h *fakeHost) Done() <-chan struct{}     { return h.done }
func (h *fakeHost) Quit()                     { h.quit.Do(func() { close(h.done) }) }

func (h *fakeHost) quitted() bool {
	select {
	case <-h.done:
		return true
	default:
		return false
	}
}

// cols and rows are the size the player runs at under a view.
const (
	cols = 120
	rows = 40
)

// lockedBuffer is an errOut a test reads while Loop writes it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Every component with a Style property reports it.
func TestStyleOfEveryStyledComponent(t *testing.T) {
	st := render.Style{Fg: render.RGB(1, 2, 3), Reverse: true}
	s := func() *prop.Property[render.Style] { return prop.NewSource(st) }
	for _, c := range []gooey.Component{
		&components.Text{Style: s()},
		&components.Button{Style: s()},
		&components.Checkbox{Style: s()},
		&components.Border{Style: s()},
		&components.TextBox{Style: s()},
		&components.Gauge{Style: s()},
		&components.ProgressBar{Style: s()},
		&components.Tabs{Style: s()},
		&components.MenuBar{Style: s()},
		&components.Sparkline{Style: s()},
		&components.Spinner{Style: s()},
		&components.Toggle{Style: s()},
		&components.Segmented{Style: s()},
	} {
		got := styleOf(c)
		if got == nil || *got != (Style{Fg: "#010203", Reverse: true}) {
			t.Errorf("styleOf(%T) = %+v", c, got)
		}
	}
}

// cycle is a container that is its own child.
type cycle struct{ *components.Text }

func (c cycle) ChildComponents() []gooey.Component { return []gooey.Component{c} }

// A tree deeper than gooey.MaxLayoutDepth, a cycle in practice, is cut
// there rather than walked for ever.
func TestMirrorStopsAtMaxLayoutDepth(t *testing.T) {
	text := &components.Text{Content: prop.NewSource("x")}
	n := mirror(cycle{text}, "r", nil, gooey.NewFocusManager(text), 0)
	depth := 0
	for ; len(n.Children) > 0; depth++ {
		n = n.Children[0]
	}
	if depth != gooey.MaxLayoutDepth {
		t.Fatalf("the mirror is %d deep, want %d", depth, gooey.MaxLayoutDepth)
	}
}

// An event whose bridge round timed out is reported as one that may
// still apply: the posted closure runs whenever the UI gets to it.
func TestATimedOutEventMayStillApply(t *testing.T) {
	h := newFakeHost(func(func()) {}, func() *gooey.Composer { return nil })
	err := Apply(h, control.NewService(h, nil), control.NewBridge(h.Post, 10*time.Millisecond), []byte(`{"keys":{"text":"a"}}`))
	if d, ok := errors.AsType[*DroppedError](err); !ok || !strings.Contains(d.Reason, "it may still apply") {
		t.Fatalf("Apply = %v", err)
	}
}

// A close in a batch ends the App at once: the events before it are not
// applied, so a stuck UI goroutine cannot hold the close back.
func TestCloseInABatchSkipsTheEventsBeforeIt(t *testing.T) {
	posted := 0
	var mu sync.Mutex
	h := newFakeHost(func(func()) { mu.Lock(); posted++; mu.Unlock() }, func() *gooey.Composer { return nil })
	batch := []string{`{"keys":{"text":"a"}}`, `{"click":{"x":1,"y":1}}`, `{"close":{}}`}
	taken := false
	take := func() []string {
		if taken {
			return nil
		}
		taken = true
		return batch
	}
	ended := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(ended)
		Loop(context.Background(), h, nil, "t", "", func(string) {}, take)
	}()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("Loop did not end on the close")
	}
	if !h.quitted() {
		t.Fatal("the close did not Quit the App")
	}
	mu.Lock()
	defer mu.Unlock()
	if posted != 0 {
		t.Fatalf("%d bridge rounds posted before the close", posted)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the close took %v", d)
	}
}

// A tree read that keeps failing the same way is reported once.
func TestATreeReadErrorIsWrittenOnce(t *testing.T) {
	out := &lockedBuffer{}
	errOut = out
	t.Cleanup(func() { errOut = os.Stderr })
	h := newFakeHost(func(fn func()) { fn() }, func() *gooey.Composer { panic("no composer here") })
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Loop(ctx, h, nil, "t", "", func(string) {}, func() []string { return nil })
	}()
	time.Sleep(20 * pace)
	cancel()
	<-ended
	if n := strings.Count(out.String(), "reading the tree"); n != 1 {
		t.Fatalf("the error was written %d times:\n%s", n, out.String())
	}
}

// A tree read error's text is escaped on stderr: it can carry a
// document's text, and stderr reaches a terminal outside the renderer.
func TestATreeReadErrorIsWrittenEscaped(t *testing.T) {
	out := &lockedBuffer{}
	errOut = out
	t.Cleanup(func() { errOut = os.Stderr })
	h := newFakeHost(func(fn func()) { fn() }, func() *gooey.Composer { panic("x\x1b]0;pwn\x07\r\u009b\xff") })
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Loop(ctx, h, nil, "t", "", func(string) {}, func() []string { return nil })
	}()
	time.Sleep(20 * pace)
	cancel()
	<-ended
	got := out.String()
	if !strings.Contains(got, `x\x1b]0;pwn\x07\x0d\u009b\xff`) || strings.ContainsAny(got, "\x1b\x07\r\u009b") {
		t.Fatalf("the error is not escaped: %q", got)
	}
}

// hinted is a component of an app's own whose hints JSON cannot all hold.
type hinted struct {
	components.TextBox
	hints map[string]any
	value any
}

func (h *hinted) Semantics() gooey.Semantics {
	sem := h.TextBox.Semantics()
	sem.Hints = h.hints
	if h.value != nil {
		sem.Value = h.value
	}
	return sem
}

// A hint JSON cannot hold is left out and written once. The tree still
// reaches the view, with the component's other hints, and the component's
// own map is left as it is.
func TestAHintJSONCannotHoldIsLeftOut(t *testing.T) {
	out := &lockedBuffer{}
	errOut = out
	t.Cleanup(func() { errOut = os.Stderr })
	hints := map[string]any{"ok": "yes", "bad": func() {}, "worse": make(chan int)}
	c := gooey.NewComposer(&hinted{hints: hints}, cols, rows)
	h := newFakeHost(func(fn func()) { fn() }, func() *gooey.Composer { return c })
	ctx, cancel := context.WithCancel(context.Background())
	var trees []string
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Loop(ctx, h, nil, "t", "", func(tree string) { trees = append(trees, tree) }, func() []string { return nil })
	}()
	time.Sleep(20 * pace)
	cancel()
	<-ended
	if len(trees) != 1 {
		t.Fatalf("%d trees published, want 1; stderr:\n%s", len(trees), out.String())
	}
	if !strings.Contains(trees[0], `"hints":{"ok":"yes"}`) {
		t.Errorf("the tree does not hold the good hint alone:\n%s", trees[0])
	}
	if n := strings.Count(out.String(), "gooey: view:"); n != 1 {
		t.Errorf("written %d times, want 1:\n%s", n, out.String())
	}
	for _, want := range []string{`"bad"`, `"worse"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stderr does not name the hint %s:\n%s", want, out.String())
		}
	}
	if len(hints) != 3 {
		t.Errorf("the component's own hints were changed: %v", hints)
	}
}

// A number JSON has no text for is left out of the tree, not in its way.
func TestANumberJSONCannotHoldIsLeftOut(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		n := mirror(&hinted{value: v}, "r", nil, gooey.NewFocusManager(&hinted{}), 0)
		if n.Value != nil {
			t.Errorf("%v is in the tree as %v", v, n.Value)
		}
		if _, err := json.Marshal(n); err != nil {
			t.Errorf("%v: %v", v, err)
		}
	}
	if n := mirror(&hinted{value: 0.5}, "r", nil, gooey.NewFocusManager(&hinted{}), 0); n.Value != 0.5 {
		t.Errorf("0.5 is in the tree as %v", n.Value)
	}
}

// Loop waiting on a UI goroutine that will not answer ends when its
// context does, not when the bridge's timeout runs out.
func TestLoopEndsWithItsContextInsideARound(t *testing.T) {
	posted := make(chan struct{}, 1)
	h := newFakeHost(func(func()) {
		select {
		case posted <- struct{}{}:
		default:
		}
	}, func() *gooey.Composer { return nil })
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Loop(ctx, h, nil, "t", "", func(string) {}, func() []string { return nil })
	}()
	<-posted
	cancel()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("Loop is still waiting on its round 2s after its context ended")
	}
}

// secret is a TextBox that reports the password kind and paints bullets,
// as the first component to do so will.
type secret struct{ *components.TextBox }

func (s secret) Render(f *gooey.Frame) {
	b := s.Bounds()
	f.Cells.SetString(b.X, b.Y, strings.Repeat("•", utf8.RuneCountInString(s.Text.Get())), render.Style{})
}

func (s secret) Semantics() gooey.Semantics {
	sem := s.TextBox.Semantics()
	sem.Hints = map[string]any{"kind": "password"}
	return sem
}

// A password field's value is masked rune for rune; its caret and
// selection are kept.
func TestPasswordValueIsMasked(t *testing.T) {
	tb := &components.TextBox{Text: prop.NewSource("hé llo")}
	tb.SetCaret(4)
	shiftLeft, err := input.ParseGesture("shift+left")
	if err != nil {
		t.Fatal(err)
	}
	tb.HandleKey(shiftLeft)
	n := mirror(secret{tb}, "r", nil, gooey.NewFocusManager(tb), 0)
	if n.Value != "••••••" {
		t.Fatalf("value %q, want six bullets", n.Value)
	}
	if n.Caret == nil || *n.Caret != 3 || n.Selection == nil || *n.Selection != [2]int{3, 4} {
		t.Fatalf("caret %v selection %v, want 3 and [3 4]", n.Caret, n.Selection)
	}
	// Nor is the text anywhere else in the message, the screen included.
	c := gooey.NewComposer(secret{tb}, cols, rows)
	c.Frame()
	h := newFakeHost(func(fn func()) { fn() }, func() *gooey.Composer { return c })
	m, err := tree(control.NewBridge(h.Post, 0), h, nil, "t", "", &drawer{})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if painted := fmt.Sprint(m.Screen.Rows); strings.Count(painted, "•") != 6 {
		t.Errorf("the screen does not hold six bullets: %s", painted)
	}
	if strings.Contains(string(msg), "llo") {
		t.Errorf("the message holds the clear text:\n%s", msg)
	}
	// A text field is not masked.
	if n := mirror(tb, "r", nil, gooey.NewFocusManager(tb), 0); n.Value != "hé llo" {
		t.Fatalf("a text field's value %q", n.Value)
	}
}
