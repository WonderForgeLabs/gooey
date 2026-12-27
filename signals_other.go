//go:build !unix && !wasip1

package gooey

import (
	"os"
	"os/signal"
)

// The non-Unix build keeps the run loop identical and the signal story
// reduced to what the platform actually has: interrupt ends the app.
// SIGWINCH, SIGTSTP and SIGCONT have no equivalent here, so resize is
// not signal-driven and there is no suspend-to-shell.

type signalHandle struct {
	ch            chan os.Signal
	done, stopped chan struct{}
}

func (a *App) startSignals() {
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, os.Interrupt)
	done, stopped := make(chan struct{}), make(chan struct{})
	a.sig = signalHandle{ch: ch, done: done, stopped: stopped}
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case s, ok := <-ch:
				if !ok {
					return
				}
				sig := s
				a.disp.Post(func() { a.gracefulExit(sig) })
			}
		}
	}()
}

// stopSignals returns when the goroutine has ended, so no signal is posted
// after it. The wait is short: Post does not block.
func (a *App) stopSignals() {
	if a.sig.ch == nil {
		return
	}
	signal.Stop(a.sig.ch)
	close(a.sig.done)
	<-a.sig.stopped
	a.sig = signalHandle{}
}

func signalNumber(os.Signal) int { return 2 }
