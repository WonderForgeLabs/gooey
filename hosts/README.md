# Running a Gooey app as a WASI module

A Gooey terminal app builds for WASI with the standard Go toolchain and
runs under any WASI runtime:

```sh
GOOS=wasip1 GOARCH=wasm go build -o /tmp/state.wasm ./cmd/state
(cd hosts/rust && cargo build --release)
hosts/rust/target/release/gooey-host /tmp/state.wasm cmd/state
```

## What the host does

WASI gives a module stdin, stdout and stderr, arguments, environment
variables, preopened directories and clocks, but no terminal control. So
the program that launches the module does that part:

- **Raw mode.** The host puts the terminal in raw mode (no echo, no line
  buffering) before the module starts. `term` does not try on `wasip1`.
- **Size.** The host passes it in `COLUMNS` and `LINES`. WASI has no
  resize notice, so a resize while the app runs is not seen yet.
- **Cleanup.** When the app ends, the host turns off mouse tracking,
  bracketed paste, the alternate screen and the hidden cursor, then
  restores the terminal. An app that is killed never runs its own
  cleanup. Which ways of ending each host covers is in its entry below.
- **Files.** The app's own files (for `cmd/state`, `state.gooey`) come
  from a preopened directory mapped to the module's `/`.

`term` on `wasip1` reads stdin and writes stdout (`term.FromFiles`), and
waits for input with WASI's `poll_oneoff` instead of a blocking read: a
WASI module runs on one thread, and a blocking read of stdin would stop
every goroutine until a key arrived.

## The hosts here

- `rust/` (`gooey-host`): the reference host, on the `wasmtime` crate.
  `gooey-host [--allow-process] APP.wasm [DIR]` does the steps above
  itself: raw mode and the size through `crossterm`, DIR read-only as
  `/`, and only `COLUMNS`, `LINES` and `TERM` in the module's
  environment. The reset runs when the module returns, on a panic, and
  on SIGTERM, SIGHUP or SIGINT, after which the host exits with 128 plus
  the signal's number (`terminal::restore_on_signal`). A SIGINT that
  comes while a child has the terminal is the child's, and the host goes
  on. SIGKILL leaves the terminal as the app left it.
  - `--allow-process` grants the `gooey_host.process_run` import (Go: the
    `host` package, `host.Run`). Off by default. It is no sandbox: the
    module may run any program on this machine with any arguments, and
    nothing contains the child. The child runs as your user, with the
    host's whole environment (not only the module's three variables), and
    can reach any file you can. The host checks only the child's starting
    directory, a path under DIR with no `..`, and does not resolve
    symlinks, so even that directory can be outside DIR. Each child gets
    the terminal: the host stops reading it (its stdin reader polls and
    can be paused, where wasmtime's own would keep a read pending and take
    the child's keys), leaves raw mode, waits, and takes the terminal
    back. On Windows the host has no such reader, so it refuses the flag.
  - A module that uses `host.Run` imports `gooey_host`, so only
    `gooey-host` can run it; the Wasmtime CLI and the .NET demo refuse it
    at start (an unknown import).
  - CI's `rust` job runs, in `hosts/rust`, `cargo fmt --all --check`,
    `cargo clippy --workspace --all-targets --locked -- -D warnings` and
    `cargo test --workspace --locked`.
- `wasmtime/run.sh`: the Wasmtime CLI with the steps above.
- `dotnet/WasmHost`: a demo host in .NET on the Wasmtime NuGet package.
  It does the same steps from C#. .NET's console writes its own
  keypad-mode sequences at start and exit; they are harmless to Gooey.

The Rust host is where the Component Model, Gooey's own imports (packs,
processes, the network) and terminal resize land (#634).

## Which demos run

Measured 2026-12-21 on linux/arm64 with `gooey-host`: every `cmd/*` and
`apps/*` builds with `GOOS=wasip1`. These start, take keys and quit
cleanly: `cmd/` browser, cards, colors, finder, logview, markuplog,
pixels, probe, props, reader, state, sysmon, toolkit, typeahead, and
`apps/` intro, introdeck, introtarget, scene, soundboard, store, synth,
wysiwyg. `cmd/browser` and `cmd/markuplog` look for files from the repo
root, so DIR is the root for them. `cmd/browser` launches each demo with
`go run` through `host.Run`, so it needs `--allow-process`, and the demo
it launches runs natively on the host, not as WASM:

```sh
GOOS=wasip1 GOARCH=wasm go build -o /tmp/browser.wasm ./cmd/browser
hosts/rust/target/release/gooey-host --allow-process /tmp/browser.wasm .
```

The rest stop at start on something a WASI module does not have:

- `cmd/prefs`: no `$HOME` or `$XDG_CONFIG_HOME` (the host passes neither).
- `apps/gitui`: runs `git` through the `exec` pack, which captures the
  output; `host.Run` hands over the terminal instead, so gitui waits for a
  capturing process import.
- `apps/kanban`, `apps/dynamic-activities`: reach Temporal over the network
  (kanban also starts a companion process).
