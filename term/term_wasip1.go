//go:build wasip1

package term

import (
	"os"
	"strconv"
	"strings"
	"structs"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/term"
)

// WASI gives a module stdin, stdout and stderr but no terminal control:
// no raw mode, no window size, no resize notice. The host that launches
// the module owns those. It puts its terminal in raw mode before the
// module starts and restores it after, and declares the size in COLUMNS
// and LINES. A host that can also say the size later has the module
// register how to ask it (SetSizeSource). The module then reads key bytes from stdin and writes
// escape sequences to stdout, which WASI already allows.

func openTerminal() (*Screen, error) { return FromFiles(os.Stdin, os.Stdout), nil }

// probeTerminal is false: Detect sends no queries. The host owns the
// terminal, and stdin has no read deadline, so a reply could only be
// read in part and the rest would reach the decoder as keystrokes.
const probeTerminal = false

// hostGraphics is what the host found out by asking the terminal before
// the module started (hosts/rust/gooey-host/src/terminal.rs, probe):
// GOOEY_GRAPHICS names the image protocol and GOOEY_CELL a cell's size in
// pixels, as WxH. The color depth comes in the variables color.go reads.
func hostGraphics(caps *Caps) {
	switch os.Getenv("GOOEY_GRAPHICS") {
	case "kitty":
		caps.Kitty = true
	case "sixel":
		caps.Sixel = true
	}
	w, h, _ := strings.Cut(os.Getenv("GOOEY_CELL"), "x")
	cw, _ := strconv.Atoi(w)
	ch, _ := strconv.Atoi(h)
	if cw > 0 && ch > 0 && cw <= 200 && ch <= 200 {
		caps.CellW, caps.CellH = cw, ch
	}
}

// inputState is how a Screen reads stdin and stops reading it.
type inputState struct {
	// stopped is set by stopInput. Closing stdin would end the module's
	// input for good: WASI cannot open it again, and App.Suspend opens a
	// new Screen over the same stdin. The waiting read below is not in a
	// syscall, so it sees the flag within one inputPoll.
	stopped atomic.Bool

	// fdOnce guards fd, which is read through control: Fd() would switch
	// stdin to blocking mode on a runtime that hands it over non-blocking.
	fdOnce sync.Once
	fd     uint32
	fdErr  error
}

// readInput waits until stdin has input, then reads it.
//
// A WASI module runs on one thread, and Go reads stdin with a blocking
// call there: while it waits for a key, every other goroutine stops, so
// the app never repaints. Runtimes may refuse to make stdin non-blocking
// (Wasmtime answers EBADF), which is what would hand it to Go's poller.
// So the wait happens here instead: poll_oneoff asks whether the
// descriptor is readable without blocking, and between checks the
// goroutine sleeps, which lets the rest of the program run.
func (s *Screen) readInput(p []byte) (int, error) {
	fd, err := s.inputFd()
	if err != nil {
		return 0, err
	}
	for {
		if s.in.stopped.Load() {
			return 0, &os.PathError{Op: "read", Path: s.tty.Name(), Err: os.ErrClosed}
		}
		ready, err := readable(fd)
		if err != nil {
			return 0, err
		}
		if ready {
			return s.tty.Read(p)
		}
		time.Sleep(inputPoll)
	}
}

func (s *Screen) inputFd() (uint32, error) {
	s.in.fdOnce.Do(func() {
		s.in.fdErr = s.control(func(fd int) error {
			s.in.fd = uint32(fd)
			return nil
		})
	})
	return s.in.fd, s.in.fdErr
}

// stopInput ends the decoder's read without closing stdin; see
// inputState.stopped. The read returns os.ErrClosed, as a read of a
// closed tty does.
func (s *Screen) stopInput() { s.in.stopped.Store(true) }

// inputPoll is how long a waiting read sleeps between checks: short
// enough that a key feels immediate, long enough to cost nothing idle.
const inputPoll = 10 * time.Millisecond

// The WASI preview 1 poll_oneoff layouts: a subscription is 48 bytes
// with the fd at 16, an event 32 with the errno at 8. When a layout
// drifts, one array length in each pair below overflows and the build
// fails.
type subscription struct {
	_        structs.HostLayout
	userdata uint64
	tag      uint8
	_        [7]uint8
	fd       uint32
	_        [28]uint8
}

type event struct {
	_        structs.HostLayout
	userdata uint64
	errno    uint16
	typ      uint8
	_        [5]uint8
	nbytes   uint64
	flags    uint16
	_        [6]uint8
}

var (
	_ [unsafe.Sizeof(subscription{}) - 48]byte
	_ [48 - unsafe.Sizeof(subscription{})]byte
	_ [unsafe.Offsetof(subscription{}.tag) - 8]byte
	_ [8 - unsafe.Offsetof(subscription{}.tag)]byte
	_ [unsafe.Offsetof(subscription{}.fd) - 16]byte
	_ [16 - unsafe.Offsetof(subscription{}.fd)]byte
	_ [unsafe.Sizeof(event{}) - 32]byte
	_ [32 - unsafe.Sizeof(event{})]byte
	_ [unsafe.Offsetof(event{}.errno) - 8]byte
	_ [8 - unsafe.Offsetof(event{}.errno)]byte
	_ [unsafe.Offsetof(event{}.typ) - 10]byte
	_ [10 - unsafe.Offsetof(event{}.typ)]byte
	_ [unsafe.Offsetof(event{}.nbytes) - 16]byte
	_ [16 - unsafe.Offsetof(event{}.nbytes)]byte
)

const (
	eventtypeClock  = 0
	eventtypeFDRead = 1
)

//go:wasmimport wasi_snapshot_preview1 poll_oneoff
//go:noescape
func pollOneoff(in *subscription, out *event, nsubscriptions uint32, nevents *uint32) syscall.Errno

// readable reports whether fd has input now. It polls fd together with
// a clock that has already expired, so the call never waits.
func readable(fd uint32) (bool, error) {
	var subs [2]subscription
	subs[0] = subscription{userdata: 1, tag: eventtypeFDRead, fd: fd}
	subs[1] = subscription{userdata: 2, tag: eventtypeClock}
	var evs [2]event
	var n uint32
	if errno := pollOneoff(&subs[0], &evs[0], 2, &n); errno != 0 {
		return false, errno
	}
	for i := uint32(0); i < n; i++ {
		if evs[i].userdata != 1 {
			continue
		}
		if evs[i].errno != 0 {
			return false, syscall.Errno(evs[i].errno)
		}
		return true, nil
	}
	return false, nil
}

// makeRaw does nothing: the host put the terminal in raw mode.
func (s *Screen) makeRaw() (*term.State, error) { return nil, nil }

func (s *Screen) restoreRaw(*term.State) {}

// sizeSource is what SetSizeSource registered.
var sizeSource atomic.Pointer[func() (cols, rows int, ok bool)]

// SetSizeSource registers how to ask the host for the terminal's size
// now. WASI has no call for it, so a host that can answer gives the
// module an import of its own, and the module passes it here before the
// app starts. A Screen then reports what f answers, and the size in
// COLUMNS and LINES only when f has none; and gooey.App asks again while
// it runs, so it follows a resize. Without a source the size is the one
// the host declared at the start. nil removes the source.
func SetSizeSource(f func() (cols, rows int, ok bool)) {
	if f == nil {
		sizeSource.Store(nil)
		return
	}
	sizeSource.Store(&f)
}

// SizeSource is the registered size source, nil when there is none and
// the size cannot change while the app runs.
func SizeSource() func() (cols, rows int, ok bool) {
	if f := sizeSource.Load(); f != nil {
		return *f
	}
	return nil
}

// hostSize is the size source's answer, or else the size the host
// declared in COLUMNS and LINES.
func hostSize() (cols, rows int, ok bool) {
	if f := sizeSource.Load(); f != nil {
		if c, r, ok := (*f)(); ok && c > 0 && r > 0 {
			return c, r, true
		}
	}
	c, _ := strconv.Atoi(os.Getenv("COLUMNS"))
	r, _ := strconv.Atoi(os.Getenv("LINES"))
	if c <= 0 || r <= 0 {
		return 0, 0, false
	}
	return c, r, true
}
