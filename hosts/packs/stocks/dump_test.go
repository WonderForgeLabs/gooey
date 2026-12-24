//go:build linux

package main_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	"github.com/WonderForgeLabs/gooey/hosts/packs/stocks/stockscore"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/view"
	"github.com/WonderForgeLabs/gooey/hosts/player/web"
	"github.com/WonderForgeLabs/gooey/term"
)

var _ = errors.New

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
	ws := struct{ rows, cols, xpix, ypix uint16 }{rows: uint16(rows), cols: uint16(cols)}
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

type step struct {
	name   string
	events []string
	clicks []string
}

// TestDump writes the messages of each page, for a browser to draw.
func TestDump(t *testing.T) {
	out := os.Getenv("DUMP")
	if out == "" {
		t.Skip("DUMP names no directory")
	}
	load.Net = network(t)
	t.Cleanup(func() { load.Net = web.Host{} })
	packrt.Register(stockscore.Impl)
	s := "../../player/samples/"
	for _, p := range []struct {
		file  string
		c, r  int
		steps []step
	}{
		{s + "stocks.gooey", 111, 30, []step{{"open", nil, nil}, {"prices", nil, []string{"Practice"}}, {"bought", nil, []string{"Buy"}},
			{"disabled", []string{`{"keys":{"gestures":["shift+tab"]}}`}, nil}}},
		{s + "stocks.gooey", 213, 43, []step{{"max", nil, []string{"Practice"}}}},
		{s + "more/quest.gooey", 111, 30, []step{{"open", nil, nil}, {"gate", nil, []string{"push the gate"}}}},
		{s + "more/pizza.gooey", 111, 30, []step{{"open", nil, nil}, {"large", nil, []string{"Large", "pineapple"}}}},
		{s + "more/files.gooey", 111, 30, []step{{"open", nil, nil}, {"menu", []string{`{"keys":{"gestures":["alt+o"]}}`}, nil}}},
		{s + "more/colors.gooey", 111, 30, []step{{"open", nil, nil}}},
		{s + "more/signup.gooey", 111, 30, []step{{"open", nil, nil}, {"typed", []string{`{"keys":{"text":"Ada"}}`}, nil},
			{"chosen", []string{`{"keys":{"gestures":["shift+home"]}}`}, nil}}},
		{s + "hello.gooey", 111, 30, []step{{"open", nil, nil}}},
	} {
		src, err := os.ReadFile(p.file)
		if err != nil {
			t.Fatal(err)
		}
		src = regexp.MustCompile(`Digest="@\w+@"`).ReplaceAll(src, []byte(`Digest="sha256:`+strings.Repeat("1", 64)+`"`))
		dir := t.TempDir()
		if err := os.CopyFS(filepath.Join(dir, "d"), os.DirFS(filepath.Dir(p.file))); err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(dir, "d")
		name := filepath.Base(p.file)
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var last string
		at := time.Now()
		in := []string{`{"resize":{"cols":` + strconv.Itoa(p.c) + `,"rows":` + strconv.Itoa(p.r) + `}}`}
		size(t, p.c, p.r)
		link := &view.Link{Render: "desktop",
			Publish: func(m string) { mu.Lock(); last, at = m, time.Now(); mu.Unlock() },
			Take:    func() []string { mu.Lock(); defer mu.Unlock(); got := in; in = nil; return got }}
		send := func(e ...string) { mu.Lock(); in = append(in, e...); at = time.Now(); mu.Unlock() }
		settle := func() string {
			for {
				time.Sleep(50 * time.Millisecond)
				mu.Lock()
				m, idle := last, time.Since(at)
				mu.Unlock()
				if m != "" && idle > 500*time.Millisecond || idle > 5*time.Second {
					return m
				}
			}
		}
		done := make(chan error, 1)
		go func() { done <- view.Run(os.DirFS(dir), name, native{}, link, gooey.WithTerminal(newPTY(t).open)) }()
		settle()
		for _, st := range p.steps {
			for _, c := range st.clicks {
				var m view.Message
				if err := json.Unmarshal([]byte(settle()), &m); err != nil {
					t.Fatal(err)
				}
				x, y := spot(m.Root, c)
				if x < 0 {
					t.Fatalf("%s: no %q", name, c)
				}
				at := `"x":` + strconv.Itoa(x) + `,"y":` + strconv.Itoa(y) + `}}`
				send(`{"mouse":{"kind":"move",`+at, `{"click":{`+at)
			}
			send(st.events...)
			if err := os.WriteFile(filepath.Join(out, strings.TrimSuffix(name, ".gooey")+"-"+st.name+".json"), []byte(settle()), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		send(`{"close":{}}`)
		if err := <-done; err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func spot(n *view.Node, label string) (int, int) {
	if n.Label == label && n.Bounds.W > 0 {
		return n.Bounds.X + min(3, n.Bounds.W-1), n.Bounds.Y
	}
	if opts, ok := n.Hints["options"].([]any); ok {
		sp, _ := n.Hints["spans"].([]any)
		for i, o := range opts {
			if o == label && i < len(sp) {
				return int(sp[i].([]any)[0].(float64)) + 1, n.Bounds.Y
			}
		}
	}
	for _, c := range n.Children {
		if x, y := spot(c, label); x >= 0 {
			return x, y
		}
	}
	return -1, -1
}
