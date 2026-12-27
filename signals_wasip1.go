//go:build wasip1

package gooey

import (
	"os"
	"time"

	"github.com/WonderForgeLabs/gooey/term"
)

// WASI preview 1 delivers no signals: the host owns the terminal, and in
// raw mode ctrl+c reaches the app as a key. So the app subscribes to
// none.
//
// The app gives up nothing: ctrl+c arrives as a key in raw mode, and
// SIGTERM, SIGHUP or SIGINT sent to the host ends it. On unix, `gooey`
// and `gooey-host` put the terminal back first and exit with 128 plus
// the signal's number (hosts/rust/gooey-host/src/terminal.rs
// restore_on_signal).
//
// Subscribing would cost more than nothing. signal.Notify starts
// os/signal's loop, and in go1.27.5 on wasip1 the runtime's wait for a
// signal (notetsleepg in runtime/lock_wasip1.go) yields in a loop and
// never blocks. With a goroutine always runnable, the scheduler never idles
// into its network poller (runtime/netpoll_wasip1.go), so a read that
// waits there never wakes. In a component a file read waits there, so
// fs:Read would never deliver, and the loop would hold a core while the
// app is idle. hosts/rust/gooey-host/tests/player.rs
// a_click_that_reads_a_file_shows_the_file runs that read.

type signalHandle struct{ done, stopped chan struct{} }

// resizePoll is how often a running app asks the host for the terminal's
// size: often enough that a resize looks immediate, and one host call
// each time.
const resizePoll = 100 * time.Millisecond

// startSignals starts the one part of the console signal story WASI can
// have, SIGWINCH's: with a size source (term.SetSizeSource), the app asks
// for the size every resizePoll and re-targets the composition when the
// answer changed. The timer sleeps between asks, so unlike a signal
// subscription it lets the scheduler idle.
func (a *App) startSignals() {
	ask := term.SizeSource()
	if ask == nil {
		return
	}
	done, stopped := make(chan struct{}), make(chan struct{})
	a.sig = signalHandle{done: done, stopped: stopped}
	go func() {
		defer close(stopped)
		tick := time.NewTicker(resizePoll)
		defer tick.Stop()
		var cols, rows int
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if c, r, ok := ask(); ok && (c != cols || r != rows) {
					cols, rows = c, r
					a.disp.Post(a.checkSize)
				}
			}
		}
	}()
}

// stopSignals returns when the goroutine has ended, so no size change is
// posted after it.
func (a *App) stopSignals() {
	if a.sig.done == nil {
		return
	}
	close(a.sig.done)
	<-a.sig.stopped
	a.sig = signalHandle{}
}

// checkSize re-targets the composition when the terminal's size is no
// longer the app's (resized does nothing when it still is). While a child
// process has the terminal the app has no screen, and taking the terminal
// back asks for the size again.
func (a *App) checkSize() {
	if a.suspended || a.screen == nil {
		return
	}
	if cols, rows, ok := a.screen.SizeOK(); ok {
		a.resized(cols, rows)
	}
}

func signalNumber(os.Signal) int { return 2 }
