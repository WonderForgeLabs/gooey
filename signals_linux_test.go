package gooey

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey/prop"
)

// These tests send REAL signals to the test process. That is safe only
// because the App has registered handlers for them by the time they
// arrive — an unhandled SIGINT or SIGTSTP would kill or freeze the test
// binary — so each one waits for a frame first, which proves Run got
// past startSignals.
//
// guard keeps the disposition non-default for the whole test even after
// the app has torn its handlers down, so a late or duplicate delivery
// cannot kill the run.
func guard(t *testing.T, sigs ...os.Signal) {
	t.Helper()
	ch := make(chan os.Signal, 8)
	signal.Notify(ch, sigs...)
	t.Cleanup(func() { signal.Stop(ch) })
}

// SIGINT restores the terminal, runs the shutdown hook, and reports
// itself: a program killed by a signal must not exit 0.
func TestSIGINTRestoresRunsShutdownAndReports(t *testing.T) {
	guard(t, syscall.SIGINT)
	tty := newTestTTY(t)
	shutdownRan := make(chan struct{})
	app := NewApp(Tree(&label{text: prop.NewSource("hi")}),
		WithTerminal(tty.open),
		WithShutdown(func(context.Context) error {
			close(shutdownRan)
			return nil
		}, time.Second))

	done := start(t, app)
	tty.waitForFrame(t)
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		var se *SignalError
		if !errors.As(err, &se) {
			t.Fatalf("Run returned %v, want a *SignalError", err)
		}
		if se.Signal != syscall.SIGINT {
			t.Errorf("reported %v, want SIGINT", se.Signal)
		}
		if se.ExitCode() != 130 {
			t.Errorf("exit code %d, want 130 (128+SIGINT)", se.ExitCode())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SIGINT did not end the run")
	}
	select {
	case <-shutdownRan:
	default:
		t.Error("the shutdown hook never ran")
	}
	// Waited for, not snapshotted: Run has returned so the escape is
	// written, but the pty is drained by a goroutine that may not have
	// picked it up yet. Snapshotting here is a flake, and it flaked.
	if !tty.waitForBytes(t, "\x1b[?1049l") {
		t.Error("SIGINT left the terminal on the alternate screen")
	}
}

// A shutdown hook that will not finish must not hold the app hostage.
func TestShutdownHookIsBounded(t *testing.T) {
	guard(t, syscall.SIGTERM)
	tty := newTestTTY(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	app := NewApp(Tree(&label{text: prop.NewSource("hi")}),
		WithTerminal(tty.open),
		WithShutdown(func(ctx context.Context) error {
			<-release // never, within the test's lifetime
			return nil
		}, 200*time.Millisecond))

	done := start(t, app)
	tty.waitForFrame(t)
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a hanging shutdown hook blocked the exit past its timeout")
	}
}

// A shutdown hook's farewell has to reach the terminal, and that is a
// claim about the run loop rather than about the hook: the hook runs on
// its own goroutine, so the only legal way for it to touch the graph is
// App.Post — and a Post is worth nothing if the loop has already stopped
// selecting. Draining and painting once more after the hook returns is
// what makes "paint a farewell" true instead of documentation.
//
// The hook posts and returns rather than posting and waiting. Waiting
// would deadlock by construction: the UI goroutine is parked inside
// gracefulExit until the hook returns, so it cannot run the post.
func TestShutdownHookPaintsItsFarewell(t *testing.T) {
	guard(t, syscall.SIGTERM)
	text := prop.NewSource("hi")
	tty := newTestTTY(t)
	var app *App
	app = NewApp(Tree(&label{text: text}),
		WithTerminal(tty.open),
		WithShutdown(func(context.Context) error {
			app.Post(func() { text.Set("goodbye") })
			return nil
		}, time.Second))

	done := start(t, app)
	tty.waitForFrame(t)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("SIGTERM did not end the run")
	}

	// The raw stream, not the screen: by the time Run returns the app has
	// left the alternate screen, so the farewell is in the bytes that were
	// written, not in the final rendering of them.
	if !tty.waitForBytes(t, "goodbye") {
		t.Error("the shutdown hook's farewell never painted")
	}
}

// The timeout arm is not the give-up arm. A hook that says what it is
// doing and then hangs on the work has already earned the frame it
// asked for, so the drain-and-paint has to sit after the select rather
// than on its successful branch — otherwise the one case where a user
// most wants to see a message is the one that silently discards it.
func TestAbandonedShutdownHookStillPaintsWhatItPosted(t *testing.T) {
	guard(t, syscall.SIGTERM)
	text := prop.NewSource("hi")
	tty := newTestTTY(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var app *App
	app = NewApp(Tree(&label{text: text}),
		WithTerminal(tty.open),
		WithShutdown(func(context.Context) error {
			app.Post(func() { text.Set("draining") })
			<-release // never, within the test's lifetime
			return nil
		}, 200*time.Millisecond))

	done := start(t, app)
	tty.waitForFrame(t)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a hanging shutdown hook blocked the exit past its timeout")
	}
	if !tty.waitForBytes(t, "draining") {
		t.Error("what the hook posted before hanging never painted")
	}
}

// SIGWINCH is the capability this adds rather than the safety: before
// it, a gooey app's size was fixed at construction.
func TestSIGWINCHResizesTheComposition(t *testing.T) {
	guard(t, syscall.SIGWINCH)
	text := prop.NewSource("resize me")
	app, tty := newTestApp(t, &label{text: text})

	start(t, app)
	tty.waitForFrame(t)

	before := make(chan [2]int, 1)
	app.Post(func() { c, r := app.Size(); before <- [2]int{c, r} })
	if got := <-before; got != [2]int{40, 10} {
		t.Fatalf("initial size %v, want 40x10", got)
	}

	tty.reset()
	tty.setSize(t, 60, 20)
	syscall.Kill(os.Getpid(), syscall.SIGWINCH)

	deadline := time.Now().Add(3 * time.Second)
	var got [2]int
	for time.Now().Before(deadline) {
		ch := make(chan [2]int, 1)
		app.Post(func() { c, r := app.Size(); ch <- [2]int{c, r} })
		if got = <-ch; got == [2]int{60, 20} {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got != [2]int{60, 20} {
		t.Fatalf("size after SIGWINCH is %v, want 60x20", got)
	}
	if !tty.waitFor(t, "resize me") {
		t.Error("the resized composition did not repaint")
	}
	// A frame at the new size: rows-1 line breaks, columns wide.
	//
	// Waiting for a COMPLETE frame is the assertion's only real
	// synchronization, and it has to be. waitFor above polls the
	// modelled screen, which still holds the pre-resize picture — reset
	// clears the bytes, not the model — and "resize me" reads the same
	// before and after, so it is satisfied by stale content and returns
	// having waited for nothing. See waitForCompleteFrame for why the
	// tail of the byte buffer is not a frame (#183).
	frame := tty.waitForCompleteFrame(t)
	if n := strings.Count(frame, "\r\n"); n != 19 {
		t.Errorf("the frame has %d line breaks, want 19 for a 20-row terminal", n)
	}
}

// ctrl+z where the process CANNOT be stopped — an orphaned process
// group, which is what a `go test` binary is, and equally what a
// nohup'd or supervised program is.
//
// The naive dance loops here: the re-raised SIGTSTP does not stop
// anything and is handed back the instant the handler re-registers, so
// the app restores and re-acquires the terminal over and over. The
// contract is to decline instead — keep running, keep the terminal, and
// paint as if nothing happened.
//
// The stopping path itself needs a controlling terminal and a shell to
// continue the process, so it is verified end to end under a job-control
// pty rather than here.
func TestSIGTSTPIsDeclinedWhenTheProcessCannotBeStopped(t *testing.T) {
	guard(t, syscall.SIGTSTP, syscall.SIGCONT)
	text := prop.NewSource("before-stop")
	app, tty := newTestApp(t, &label{text: text})

	start(t, app)
	tty.waitForFrame(t)

	fg := make(chan bool, 1)
	app.Post(func() { fg <- app.Screen().InForeground() })
	if <-fg {
		t.Skip("this test process owns its terminal, so ctrl+z would really stop it")
	}

	syscall.Kill(os.Getpid(), syscall.SIGTSTP)
	time.Sleep(500 * time.Millisecond) // time for a loop to run away

	if n := tty.openCount(); n != 1 {
		t.Errorf("the terminal was re-acquired %d times: ctrl+z looped instead of being declined", n)
	}
	if app.Screen() == nil {
		t.Error("the app gave up the terminal for a stop that could not happen")
	}
	tty.reset()
	app.Post(func() { text.Set("still-running") })
	if !tty.waitFor(t, "still-running") {
		t.Error("the app stopped painting after a declined ctrl+z")
	}
}

// Close means no further posts, ever, and a signal's goroutine posts.
func TestStopSignalsWaitsForItsGoroutine(t *testing.T) {
	guard(t, syscall.SIGWINCH)
	for range 50 {
		a := NewApp(Tree(&label{text: prop.NewSource("hi")}))
		a.startSignals()
		stopped := a.sig.stopped
		if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
			t.Fatal(err)
		}
		a.stopSignals()
		select {
		case <-stopped:
		default:
			t.Fatal("stopSignals returned while the goroutine that posts signals was still running")
		}
	}
}
