# The runtime

`gooey.App` runs a page: it takes the terminal, loops over input, posted work
and frames, and gives the terminal back whatever happens. It is in package
`gooey`, with [the Composer](composition.md), and its place on the map is
`core`.

```mermaid
flowchart TB
  start["start companions"] --> build["build the tree"]
  build --> acquire["take the terminal: raw mode,<br/>detection, the input decoder"]
  acquire --> frame{"needs a frame?"}
  frame -->|yes| paint["Composer.Frame, and flush"] --> wait
  frame -->|no| wait["wait for the next of:<br/>an event, posted work, quit"]
  wait --> frame
  wait -->|quit, a signal,<br/>or the context ends| teardown["stop the goroutines,<br/>give the terminal back"]
  teardown --> stop["stop the jobs of Dispatcher.Go,<br/>then the companions"]
```

The loop is the UI goroutine. Everything that touches a property runs on it.

## What App owns

`App` (`app.go`) is the framework-owned run loop: the terminal's
lifetime, the input decoder, the Dispatcher, frame scheduling,
hot-reload swaps, and the console signal story in one object. It exists
because every demo had been hand-writing the same sixty lines — open
the screen, raw mode, mouse, decoder goroutine, `select` loop, deferred
restore — each copy with its own subtly different bugs. The loop is
deliberately not extensible by adding select cases: everything
asynchronous — timers, signals, watchers, network handlers — reaches
the UI through `App.Post` (the Dispatcher), which is the confinement
rule anyway, and every hook — `BeforeFrame`, `AfterFrame`, `OnEvent`,
`AfterEvent`, `OnSwap` — runs on the UI goroutine, where touching
properties is legal. The tree comes from a `Content` (`Build` +
`Watch`): `markup.Page` for a markup app, `gooey.Tree` for one built in
Go, and `App.Swap` is the same replace-the-composition seam for a tree
that arrives from anywhere else — a control plane pushing markup, most
notably.

### Signals are UI-loop events

The full story is
[specs/2026-08-10-runtime-signals.md](../specs/2026-08-10-runtime-signals.md);
the shape of it: every signal is delivered onto the UI goroutine
through the Dispatcher rather than handled where it lands, because the
terminal work has to be ordered against frames. ctrl+c and SIGINT are
*two different events*: in raw mode `ISIG` is off, so ctrl+c arrives as
byte `0x03`, is decoded into an ordinary key event, and routes through
the tree — the App's quit key matches it only on what the tree
declines, so a component that wants ctrl+c keeps it. An external
SIGINT or SIGTERM is a real signal: it runs the `WithShutdown` hook
(bounded by its timeout, terminal still up), quits the loop, and `Run`
returns a `*SignalError` that `gooey.Exit` turns into exit code 128+n.
SIGWINCH re-queries the size and calls `Composer.Resize` (new buffer,
whole tree dirtied — layout already runs every frame, so the tree
re-measures itself). WASI has no signals: there the App asks the host for
the size every 100 ms instead, when the host gave the module a way to ask
(`term.SetSizeSource`, `signals_wasip1.go`). SIGTSTP does the classic restore/reset/re-raise
dance and declines the stop where POSIX will not honor it (an orphaned
process group). A panic under `Run` restores the terminal *first* and
then re-panics, so the stack trace prints onto a cooked screen.

### Suspend, and why re-acquire invalidates the flush

`App.Suspend(fn)` hands the terminal to fn — an editor, a shell — and
takes it back afterwards. It is only correct because teardown joins the
input decoder (a reader left parked on the tty would eat the child's
keystrokes), and interrupts are shielded while fn runs: the tty driver
signals the whole foreground process group, so the ctrl+c a user aims
at the child arrives here too. On the way back in, the alternate screen
comes back *blank* — the retained buffer is right, the screen is wrong,
and no component needs to repaint. That is exactly what
`Composer.Invalidate` corrects: it forces the next flush to re-send the
whole buffer and every placement, without touching a single paint node.
The same invalidation runs after every acquire, which is why resume
from ctrl+z and return from Suspend repaint correctly with nothing
dirty.

### Companions

Companions ([specs/2026-08-10-companions.md](../specs/2026-08-10-companions.md),
`companion.go`) are the app's background services: work that must be
running for the UI to mean anything and must not outlive it — the
motivating case was a Temporal worker that is not a separate program in
any interesting sense. A `Companion` is `Name`/`Start`/`Wait`, with
`CompanionFunc` for Go code and `CompanionCmd` for a child process, and
its lifetime is made explicit: started *before* the tree is built and
before raw mode, so a service that cannot start prints its error onto a
cooked terminal and a `Build` that talks to it finds it up; supervised
while the app runs, so a companion that dies quits the app and `Run`
reports which one; stopped and waited for on every exit path — quit,
signal, cancellation, panic — *after* the terminal has been handed
back, so a slow shutdown happens on a cooked screen. Cancelling the
app's context is the only stop mechanism, because two stop mechanisms
is one too many. Companions keep running across `Suspend`: they are
background services, and the child owns only the terminal.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-10 | [App owns the loop and the terminal, and a signal is an event of the loop](../specs/2026-08-10-runtime-signals.md) | Built |  |
| 2026-08-10 | [A service that the UI needs starts before it and ends after it](../specs/2026-08-10-companions.md) | Built |  |

<!-- /arch:records -->
