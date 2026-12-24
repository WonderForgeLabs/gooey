//go:build wasip1

package gooey

import "os"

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

type signalHandle struct{}

func (a *App) startSignals() {}

func (a *App) stopSignals() {}

func signalNumber(os.Signal) int { return 2 }
