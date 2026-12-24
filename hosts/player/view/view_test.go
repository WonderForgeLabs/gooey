//go:build linux

package view

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/control"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/term"
)

// The tests run a real gooey.App on a pty of 120 x 40 cells, the size
// the player runs at under a view, and the view loop beside it, as
// run.go does. They are linux-only for the pty (the three ioctls below).
// They run serially: load.Document's grants are process-wide.

var update = flag.Bool("update", false, "rewrite hosts/web/fixtures/*.tree.json from the player's output")

// pty is a terminal the App runs on. Its output is read and dropped.
type pty struct {
	master *os.File
	name   string
}

func newPTY(t *testing.T) *pty {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	var unlock int32
	if err := ioctl(m, syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); err != nil {
		m.Close()
		t.Skipf("TIOCSPTLCK: %v", err)
	}
	var n int32
	if err := ioctl(m, syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); err != nil {
		m.Close()
		t.Skipf("TIOCGPTN: %v", err)
	}
	ws := struct{ rows, cols, xpix, ypix uint16 }{rows: rows, cols: cols}
	if err := ioctl(m, syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws))); err != nil {
		m.Close()
		t.Fatalf("TIOCSWINSZ: %v", err)
	}
	p := &pty{master: m, name: "/dev/pts/" + strconv.Itoa(int(n))}
	// Linux gives the master EIO once the last slave closes; this one
	// stays open for the whole test.
	keeper, err := os.OpenFile(p.name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		t.Skipf("open pts: %v", err)
	}
	go func() {
		b := make([]byte, 4096)
		for {
			if _, err := m.Read(b); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { keeper.Close(); m.Close() })
	return p
}

// open is the App's WithTerminal hook: a fresh slave handle each time.
func (p *pty) open() (*term.Screen, error) {
	f, err := os.OpenFile(p.name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	return term.FromFile(f), nil
}

func ioctl(f *os.File, req, arg uintptr) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := c.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg)
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// running is one App and its view loop.
type running struct {
	app  *gooey.App
	mctx *markup.Context

	mu    sync.Mutex
	input []string
	trees chan string
}

// start runs the document name in dir, with a view loop that publishes
// into r.trees and takes what r.send queues.
func start(t *testing.T, dir, name string) *running {
	t.Helper()
	return startWith(t, dir, name, nil)
}

// startWith is start with values added to the document's own, such as a
// command a KeyBinding names.
func startWith(t *testing.T, dir, name string, values map[string]any) *running {
	t.Helper()
	p := newPTY(t)
	content, mctx, err := load.Document(os.DirFS(dir), name, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range values {
		mctx.Values[k] = v
	}
	app := gooey.NewApp(content, append(Options(), gooey.WithTerminal(p.open))...)
	mctx.Dispatcher = app.Dispatcher()
	r := &running{app: app, mctx: mctx, trees: make(chan string, 1024)}

	ran := make(chan error, 1)
	go func() {
		err := app.Run(context.Background())
		var sig *gooey.SignalError
		if err != nil && !errors.As(err, &sig) {
			t.Errorf("app.Run: %v", err) // a document that does not build ends here
		}
		ran <- err
	}()
	ctx, cancel := context.WithCancel(context.Background())
	looped := make(chan struct{})
	go func() {
		defer close(looped)
		Loop(ctx, app, mctx, name, "", func(tree string) { r.trees <- tree }, r.take)
	}()
	t.Cleanup(func() {
		cancel()
		app.Quit()
		for _, ch := range []<-chan struct{}{looped, app.Done()} {
			select {
			case <-ch:
			case <-time.After(10 * time.Second):
				t.Error("the app or the view loop did not end")
			}
		}
		select {
		case <-ran:
		case <-time.After(10 * time.Second):
			t.Error("app.Run did not return")
		}
	})
	return r
}

func (r *running) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	in := r.input
	r.input = nil
	return in
}

func (r *running) send(events ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.input = append(r.input, events...)
}

// next is the next tree message the loop publishes, as published.
func (r *running) next(t *testing.T) string {
	t.Helper()
	select {
	case tree := <-r.trees:
		return tree
	case <-time.After(10 * time.Second):
		t.Fatal("no tree message published")
		return ""
	}
}

// until reads published messages until one satisfies ok, and returns it.
func (r *running) until(t *testing.T, what string, ok func(Message) bool) Message {
	t.Helper()
	end := time.After(10 * time.Second)
	for {
		select {
		case tree := <-r.trees:
			m := parse(t, tree)
			if ok(m) {
				return m
			}
		case <-end:
			t.Fatalf("no tree message where %s", what)
		}
	}
}

func parse(t *testing.T, tree string) Message {
	t.Helper()
	var m Message
	if err := json.Unmarshal([]byte(tree), &m); err != nil {
		t.Fatalf("the tree message does not parse: %v\n%s", err, tree)
	}
	return m
}

// find is the first node, depth first, that ok accepts.
func find(n *Node, ok func(*Node) bool) *Node {
	if n == nil {
		return nil
	}
	if ok(n) {
		return n
	}
	for _, c := range n.Children {
		if f := find(c, ok); f != nil {
			return f
		}
	}
	return nil
}

func byRole(role string) func(*Node) bool {
	return func(n *Node) bool { return n.Role == role }
}

func label(l string) func(*Node) bool {
	return func(n *Node) bool { return n.Label == l }
}

// heading is the hello sample's first Text.
func heading(m Message) string {
	if n := find(m.Root, byRole("text")); n != nil {
		return n.Label
	}
	return ""
}

// The first tree message for the hello sample is the fixture the page's
// tests read, byte for byte (indented). -update rewrites the fixture.
func TestTreeOfHello(t *testing.T) {
	r := start(t, "../samples", "hello.gooey")
	var got bytes.Buffer
	if err := json.Indent(&got, []byte(r.next(t)), "", "  "); err != nil {
		t.Fatal(err)
	}
	got.WriteByte('\n')
	fixture := filepath.Join("..", "..", "web", "fixtures", "hello.tree.json")
	if *update {
		if err := os.WriteFile(fixture, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("the tree message differs from %s (go test -run TestTreeOfHello -update rewrites it):\n%s", fixture, got.String())
	}
}

// A focused TextBox carries focused and its caret, 0 included; a Text
// with a Style carries the resolved style; a Name is the node's name.
func TestTreeCarriesFocusCaretAndStyle(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "styled.gooey"), []byte(`<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x">
  <Gooey.Resources>
    <Style Key="loud" Fg="#ffaa3c" Bg="#12121e" Bold="true" Underline="true"/>
  </Gooey.Resources>
  <x:Property Name="Who" Type="string" Default="ab"/>
  <VStack>
    <Text Name="Title" Style="loud">title</Text>
    <TextBox Name="NameBox" Prompt="name: " Text="{{.Who}}"/>
  </VStack>
</Gooey>`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := start(t, dir, "styled.gooey")
	m := parse(t, r.next(t))
	if m.V != 0 || m.Cols != cols || m.Rows != rows || m.Title != "styled.gooey" {
		t.Fatalf("header: v=%d cols=%d rows=%d title=%q", m.V, m.Cols, m.Rows, m.Title)
	}
	field := find(m.Root, byRole("field"))
	if field == nil || !field.Focused || field.Caret == nil || field.Name != "NameBox" {
		t.Fatalf("the TextBox node: %+v", field)
	}
	title := find(m.Root, label("title"))
	want := Style{Fg: "#ffaa3c", Bg: "#12121e", Bold: true, Underline: true}
	if title == nil || title.Style == nil || *title.Style != want || title.Name != "Title" {
		t.Fatalf("the styled Text node: %+v", title)
	}
	if title.Focused || title.Caret != nil {
		t.Fatalf("the Text has focus or a caret: %+v", title)
	}

	// The caret follows the keys, and is present at 0, not omitted.
	caretAt := func(at int) func(Message) bool {
		return func(m Message) bool {
			f := find(m.Root, byRole("field"))
			return f != nil && f.Caret != nil && *f.Caret == at
		}
	}
	r.send(`{"keys":{"gestures":["end"]}}`)
	r.until(t, "the caret is at 2", caretAt(2))
	r.send(`{"keys":{"gestures":["home"]}}`)
	tree := r.next(t)
	if !caretAt(0)(parse(t, tree)) || !strings.Contains(tree, `"caret":0`) {
		t.Fatalf("after home, the field's caret is not a present 0:\n%s", tree)
	}
}

// Text typed into the page reaches the focused TextBox, whose binding
// changes the heading.
func TestKeysReachTheApp(t *testing.T) {
	r := start(t, "../samples", "hello.gooey")
	if h := heading(parse(t, r.next(t))); h != "hello, WORLD" {
		t.Fatalf("heading %q before any key", h)
	}
	r.send(`{"keys":{"text":"X"}}`)
	r.until(t, "the heading is hello, XWORLD", func(m Message) bool { return heading(m) == "hello, XWORLD" })
}

// A click at the middle of the button's bounds presses it: its fs:Read
// result reaches the tree.
func TestClickHitsTheButton(t *testing.T) {
	r := start(t, "../samples", "hello.gooey")
	m := parse(t, r.next(t))
	b := find(m.Root, label("read notes.txt"))
	if b == nil {
		t.Fatalf("no button in %+v", m.Root)
	}
	x, y := b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2
	r.send(`{"click":{"x":` + strconv.Itoa(x) + `,"y":` + strconv.Itoa(y) + `}}`)
	r.until(t, "the notes were read", func(m Message) bool {
		return find(m.Root, func(n *Node) bool { return strings.HasPrefix(n.Label, "These notes come from notes.txt") }) != nil
	})
}

// An event Apply cannot parse is an error and changes nothing; the loop
// drops it and goes on to the next event.
func TestBadEventIsDropped(t *testing.T) {
	r := start(t, "../samples", "hello.gooey")
	r.next(t)
	svc := control.NewService(r.app, r.mctx)
	bridge := control.NewBridge(r.app.Post, 0)
	for _, ev := range []string{
		``,
		`not json`,
		`{}`,
		`{"jump":{}}`,
		`{"keys":{"text":"a"},"close":{}}`,
		`{"keys":{}}`,
		`{"keys":{"gestures":["no-such-key"]}}`,
		`{"click":{"x":1}}`,
		`{"paste":{}}`,
		`{"paste":{"text":5}}`,
		`{"paste":{"text":"a","lines":2}}`,
		`{"keys":{"text":"a"}} {"close":{}}`,
	} {
		if err := Apply(r.app, svc, bridge, []byte(ev)); err == nil || err == ErrClose {
			t.Errorf("Apply(%q) = %v, want an error", ev, err)
		}
	}
	r.send(`not json`, `{"keys":{"text":"X"}}`)
	r.until(t, "the event after the bad one applied", func(m Message) bool { return heading(m) == "hello, XWORLD" })
	if err := Apply(r.app, svc, bridge, []byte(`{"close":{}}`)); err != ErrClose {
		t.Fatalf("Apply(close) = %v, want ErrClose", err)
	}
}

// What Loop writes about a dropped event names its kind and length and
// never its text: keys carry what the user typed, a password included.
func TestDroppedEventTextIsNotWritten(t *testing.T) {
	out := &lockedBuffer{}
	errOut = out
	t.Cleanup(func() { errOut = os.Stderr })
	r := start(t, "../samples", "hello.gooey")
	r.next(t)
	const secret = "hunter2"
	dropped := []string{
		`{"keys":{"text":"` + secret + `"`,                                 // not JSON
		`{"` + secret + `":1}`,                                             // no known kind
		`{"keys":{"text":"` + secret + `","` + secret + `":1}}`,            // a field keys lacks
		`{"keys":{"text":"` + secret + `","gestures":["` + secret + `"]}}`, // a gesture the app refuses
		`{"paste":{"text":"` + secret + `","` + secret + `":1}}`,           // a field paste lacks
	}
	r.send(dropped...)
	r.send(`{"keys":{"text":"X"}}`)
	r.until(t, "the event after the dropped ones applied", func(m Message) bool { return heading(m) == "hello, XWORLD" })
	got := out.String()
	if strings.Contains(got, secret) {
		t.Fatalf("the dropped events' text reached stderr:\n%s", got)
	}
	if n := strings.Count(got, "dropped an input event"); n != len(dropped) {
		t.Fatalf("%d events reported dropped, want %d:\n%s", n, len(dropped), got)
	}
	for _, want := range []string{"unparsed", "unknown", "keys", "kind paste", strconv.Itoa(len(dropped[0])) + " bytes"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr does not name %q:\n%s", want, got)
		}
	}
}

// rev starts at 1 and grows by one per published message, and nothing is
// published while the tree stays the same. A close event ends the App.
func TestRevGrowsOnlyOnChange(t *testing.T) {
	r := start(t, "../samples", "hello.gooey")
	if m := parse(t, r.next(t)); m.Rev != 1 {
		t.Fatalf("the first message has rev %d", m.Rev)
	}
	select {
	case tree := <-r.trees:
		t.Fatalf("published with no change:\n%s", tree)
	case <-time.After(500 * time.Millisecond):
	}
	r.send(`{"keys":{"text":"X"}}`)
	m := r.until(t, "the heading changed", func(m Message) bool { return heading(m) == "hello, XWORLD" })
	if m.Rev != 2 {
		t.Fatalf("one change, rev %d", m.Rev)
	}
	r.send(`{"close":{}}`)
	select {
	case <-r.app.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("close did not end the App")
	}
}

// spans is a choice node's hints.spans as [x, w] pairs.
func spans(t *testing.T, n *Node) [][2]int {
	t.Helper()
	raw, err := json.Marshal(n.Hints["spans"])
	if err != nil {
		t.Fatal(err)
	}
	var s [][2]int
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("hints.spans %s: %v", raw, err)
	}
	return s
}

// A choice's spans are where the App draws each option, in cells: an
// option with a wide character is as wide as its cells, and a click at
// the middle of each span selects that option.
func TestChoiceSpansAreCells(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "choice.gooey"), []byte(`<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Pick" Type="int"/>
  <VStack>
    <Text>pick one</Text>
    <Segmented Options="a | 日本 | ccc" Selected="{{.Pick}}"/>
  </VStack>
</Gooey>`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := start(t, dir, "choice.gooey")
	m := parse(t, r.next(t))
	choice := find(m.Root, byRole("choice"))
	if choice == nil {
		t.Fatalf("no choice in %+v", m.Root)
	}
	got := spans(t, choice)
	// " a " │ " 日本 " │ " ccc ": each option padded by a space each side,
	// a separator column between, 日 and 本 two cells each.
	x := choice.Bounds.X
	want := [][2]int{{x, 3}, {x + 4, 6}, {x + 11, 5}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("spans %v, want %v", got, want)
	}
	for _, i := range []int{1, 2, 0} {
		cx := got[i][0] + got[i][1]/2
		cy := choice.Bounds.Y + choice.Bounds.H/2
		r.send(`{"click":{"x":` + strconv.Itoa(cx) + `,"y":` + strconv.Itoa(cy) + `}}`)
		r.until(t, "option "+strconv.Itoa(i)+" is selected", func(m Message) bool {
			c := find(m.Root, byRole("choice"))
			if c == nil {
				return false
			}
			v, ok := c.Value.(float64)
			return ok && int(v) == i
		})
	}
}

// Run is the player's view mode. A document that fails to load is Run's
// error, which the player prints on stderr and exits 1 with
// (run.go Run), and nothing is published.
func TestLoadFailureExitsOne(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.gooey"), []byte(`<Gooey><Nope/></Gooey>`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newPTY(t)
	for _, name := range []string{"bad.gooey", "missing.gooey"} {
		published := 0
		link := &Link{Publish: func(string) { published++ }, Take: func() []string { return nil }}
		done := make(chan error, 1)
		go func() { done <- Run(os.DirFS(dir), name, nil, link, gooey.WithTerminal(p.open)) }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("Run(%s) = nil, want the load error", name)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("Run(%s) did not return", name)
		}
		if published != 0 {
			t.Errorf("Run(%s) published %d trees", name, published)
		}
	}
}

// Run returns nil, the player's exit 0, after a close.
func TestRunEndsWithNilAfterClose(t *testing.T) {
	p := newPTY(t)
	var mu sync.Mutex
	published := 0
	link := &Link{
		Publish: func(string) { mu.Lock(); published++; mu.Unlock() },
		Take: func() []string {
			mu.Lock()
			defer mu.Unlock()
			if published > 0 {
				return []string{`{"close":{}}`}
			}
			return nil
		},
	}
	done := make(chan error, 1)
	go func() { done <- Run(os.DirFS("../samples"), "hello.gooey", nil, link, gooey.WithTerminal(p.open)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v after a close", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not end after a close")
	}
}

// Run returns the App's *gooey.SignalError when a signal ends it, so the
// player exits 128 plus the signal's number, not 0. The signal is a real
// SIGTERM to the test process. It is sent only after a tree is
// published, which proves Run's App is running with its handlers, and a
// Notify of the test's own keeps a late delivery from killing the test.
func TestRunReturnsTheSignalErrorAfterASignal(t *testing.T) {
	guard := make(chan os.Signal, 8)
	signal.Notify(guard, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(guard) })
	p := newPTY(t)
	published := make(chan struct{}, 1)
	link := &Link{
		Publish: func(string) {
			select {
			case published <- struct{}{}:
			default:
			}
		},
		Take: func() []string { return nil },
	}
	done := make(chan error, 1)
	go func() { done <- Run(os.DirFS("../samples"), "hello.gooey", nil, link, gooey.WithTerminal(p.open)) }()
	select {
	case <-published:
	case err := <-done:
		t.Fatalf("Run = %v before a tree was published", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Run published no tree")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		se, ok := errors.AsType[*gooey.SignalError](err)
		if !ok {
			t.Fatalf("Run = %v after SIGTERM, want a *gooey.SignalError", err)
		}
		if se.ExitCode() != 128+int(syscall.SIGTERM) {
			t.Errorf("exit code %d, want %d (128+SIGTERM)", se.ExitCode(), 128+int(syscall.SIGTERM))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not end after SIGTERM")
	}
}

// Nothing calls the link after Run has returned: Run waits for the view
// loop. The signal ends the App while the loop is inside Take.
func TestRunJoinsTheLoop(t *testing.T) {
	guard := make(chan os.Signal, 8)
	signal.Notify(guard, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(guard) })
	p := newPTY(t)
	var published, inside atomic.Bool
	taking := make(chan struct{})
	var once sync.Once
	link := &Link{
		Publish: func(string) { published.Store(true) },
		Take: func() []string {
			if published.Load() {
				inside.Store(true)
				once.Do(func() { close(taking) })
				time.Sleep(500 * time.Millisecond)
				inside.Store(false)
			}
			return nil
		},
	}
	done := make(chan bool, 1)
	go func() {
		Run(os.DirFS("../samples"), "hello.gooey", nil, link, gooey.WithTerminal(p.open))
		done <- inside.Load()
	}()
	select {
	case <-taking:
	case <-time.After(10 * time.Second):
		t.Fatal("the loop took nothing after a tree")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case still := <-done:
		if still {
			t.Fatal("Run returned while the loop was inside Take")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not end after SIGTERM")
	}
}

// A paste reaches the focused field's paste handling as one paste: its
// newline and tab are not an Enter and a Tab, so the Enter binding does
// not fire and focus stays. An Enter key does fire the binding.
func TestPasteIsAPasteNotKeys(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "paste.gooey"), []byte(`<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="Who" Type="string"/>
  <VStack>
    <TextBox Prompt="name: " Text="{{.Who}}"/>
    <Button Content="next"/>
    <KeyBinding Gesture="enter" Command="{{.Enter}}"/>
  </VStack>
</Gooey>`), 0o644); err != nil {
		t.Fatal(err)
	}
	var entered atomic.Int32
	r := startWith(t, dir, "paste.gooey", map[string]any{"Enter": gooey.Command(func() { entered.Add(1) })})
	if f := find(parse(t, r.next(t)).Root, byRole("field")); f == nil || !f.Focused {
		t.Fatalf("the field does not start focused: %+v", f)
	}
	r.send(`{"paste":{"text":"a\tb\nc"}}`)
	m := r.until(t, "the paste reached the field", func(m Message) bool {
		f := find(m.Root, byRole("field"))
		return f != nil && f.Value == "a b c"
	})
	if f := find(m.Root, byRole("field")); !f.Focused {
		t.Fatal("the pasted tab moved focus")
	}
	if n := entered.Load(); n != 0 {
		t.Fatalf("the pasted newline fired the Enter binding %d times", n)
	}
	r.send(`{"keys":{"gestures":["enter"]}}`)
	end := time.Now().Add(10 * time.Second)
	for entered.Load() == 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	if entered.Load() != 1 {
		t.Fatal("an Enter key did not fire the binding, so the check above proves nothing")
	}
}

// A Hidden or Collapsed child is not drawn in the terminal, so it is not
// in the tree either; showing it puts it back, and its siblings keep
// their ids throughout.
func TestHiddenChildrenAreNotInTheTree(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hide.gooey"), []byte(`<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x">
  <x:Property Name="More" Type="bool"/>
  <VStack>
    <Checkbox Label="more" Checked="{{.More}}"/>
    <Text Visibility="{{.More}}">the rest</Text>
    <Text Visibility="Hidden">a gap</Text>
    <Text>the end</Text>
  </VStack>
</Gooey>`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := start(t, dir, "hide.gooey")
	texts := func(m Message) map[string]string {
		got := map[string]string{}
		var walk func(n *Node)
		walk = func(n *Node) {
			if s, ok := n.Value.(string); ok && s != "" {
				got[s] = n.ID
			} else if n.Label != "" {
				got[n.Label] = n.ID
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(m.Root)
		return got
	}
	before := texts(parse(t, r.next(t)))
	for _, s := range []string{"the rest", "a gap"} {
		if id, ok := before[s]; ok {
			t.Errorf("%q is in the tree at %s while hidden", s, id)
		}
	}
	if before["the end"] == "" {
		t.Fatalf("no \"the end\" in %v", before)
	}
	r.send(`{"keys":{"gestures":["space"]}}`)
	m := r.until(t, "the collapsed text appeared", func(m Message) bool { return texts(m)["the rest"] != "" })
	if after := texts(m); after["the end"] != before["the end"] {
		t.Errorf("\"the end\" moved from %s to %s", before["the end"], after["the end"])
	}
}
