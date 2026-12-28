package exechandlers_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
	"unsafe"

	"github.com/WonderForgeLabs/gooey"
	exechandlers "github.com/WonderForgeLabs/gooey/handlers/exec"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/term"
)

// terminal opens a pty and returns an App's way to it. Its output is read
// and dropped.
func terminal(t *testing.T) func() (*term.Screen, error) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	var unlock, n int32
	raw, err := m.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	raw.Control(func(fd uintptr) {
		syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock)))
		if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
			err = e
		}
	})
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	go func() {
		b := make([]byte, 4096)
		for {
			if _, err := m.Read(b); err != nil {
				return
			}
		}
	}()
	return func() (*term.Screen, error) {
		f, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
		if err != nil {
			return nil, err
		}
		return term.FromFile(f), nil
	}
}

// TestACommandEndsWithTheApp: when Run returns, no process of a command that
// still ran is left, whether it obeys SIGTERM or not.
func TestACommandEndsWithTheApp(t *testing.T) {
	for name, script := range map[string]string{
		"obeys":  "sleep 30 & echo $! $$ > %s.new; mv %[1]s.new %[1]s; wait",
		"stands": "trap '' TERM; sleep 30 & echo $! $$ > %s.new; mv %[1]s.new %[1]s; wait",
	} {
		t.Run(name, func(t *testing.T) {
			pids := filepath.Join(t.TempDir(), "pids")
			register(t, []exechandlers.Command{
				{Name: "long", Path: "/bin/sh", Args: []string{"-c", fmt.Sprintf(script, pids)}},
			}, exechandlers.WithKillDelay(200*time.Millisecond))
			ctx := &markup.Context{Values: map[string]any{"Out": prop.NewSource("")}}
			fsys := fstest.MapFS{"page.gooey": {Data: []byte(page("{{sys:Run `long` | into .Out}}"))}}
			app := gooey.NewApp(markup.Page(fsys, "page.gooey", ctx), gooey.WithTerminal(terminal(t)))
			ctx.Dispatcher = app.Dispatcher()
			done := make(chan error, 1)
			go func() { done <- app.Run(context.Background()) }()
			app.Post(func() { app.Composer().HandleKey(input.Named(input.KeyEnter)) })

			var raw []byte
			for end := time.Now().Add(10 * time.Second); raw == nil; time.Sleep(5 * time.Millisecond) {
				raw, _ = os.ReadFile(pids)
				if time.Now().After(end) {
					app.Quit()
					t.Fatalf("the command did not start: Run = %v", <-done)
				}
			}
			app.Quit()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			for _, f := range strings.Fields(string(raw)) {
				pid, err := strconv.Atoi(f)
				if err != nil {
					t.Fatal(err)
				}
				if alive(pid) {
					syscall.Kill(pid, syscall.SIGKILL)
					t.Errorf("process %d still runs after Run returned", pid)
				}
			}
		})
	}
}

// alive reports whether pid runs. A killed grandchild can stay a zombie
// until init reaps it, and that is not running.
func alive(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	_, rest, _ := strings.Cut(string(b), ") ")
	return !strings.HasPrefix(rest, "Z") && !strings.HasPrefix(rest, "X")
}
