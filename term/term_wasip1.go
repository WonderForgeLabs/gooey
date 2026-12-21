//go:build wasip1

package term

import (
	"os"
	"strconv"
	"structs"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/term"
)

// WASI gives a module stdin, stdout and stderr but no terminal control:
// no raw mode, no window size, no resize notice. The host that launches
// the module owns those. It puts its terminal in raw mode before the
// module starts and restores it after, and declares the size in COLUMNS
// and LINES. The module then reads key bytes from stdin and writes
// escape sequences to stdout, which WASI already allows.

func openTerminal() (*Screen, error) { return FromFiles(os.Stdin, os.Stdout), nil }

// closeInput ends the read loop and leaves stdin open (readFile).
func (s *Screen) closeInput() { s.inputClosed.Store(true) }

// readFile waits until f has input, then reads it.
//
// A WASI module runs on one thread, and Go reads stdin with a blocking
// call there: while it waits for a key, every other goroutine stops, so
// the app never repaints. Runtimes may refuse to make stdin non-blocking
// (Wasmtime answers EBADF), which is what would hand it to Go's poller.
// So the wait happens here instead: poll_oneoff asks whether the
// descriptor is readable without blocking, and between checks the
// goroutine sleeps, which lets the rest of the program run.
//
// closed ends the wait with os.ErrClosed. Restore sets it instead of
// closing the file, because the file is the module's only stdin: closed,
// it could not be opened again for the next Screen (a child process
// that borrowed the terminal returns to an app that reads nothing).
func readFile(f *os.File, p []byte, closed *atomic.Bool) (int, error) {
	fd := uint32(f.Fd())
	for {
		if closed.Load() {
			return 0, os.ErrClosed
		}
		ready, err := readable(fd)
		if err != nil {
			return 0, err
		}
		if ready {
			return f.Read(p)
		}
		time.Sleep(inputPoll)
	}
}

// inputPoll is how long a waiting read sleeps between checks: short
// enough that a key feels immediate, long enough to cost nothing idle.
const inputPoll = 10 * time.Millisecond

// The WASI preview 1 poll_oneoff layouts: a subscription is 48 bytes, an
// event 32.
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

// hostSize reads the size the host declared in COLUMNS and LINES.
func hostSize() (cols, rows int, ok bool) {
	c, _ := strconv.Atoi(os.Getenv("COLUMNS"))
	r, _ := strconv.Atoi(os.Getenv("LINES"))
	if c <= 0 || r <= 0 {
		return 0, 0, false
	}
	return c, r, true
}
