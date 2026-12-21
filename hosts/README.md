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
- **Cleanup.** On any exit the host turns off mouse tracking, bracketed
  paste, the alternate screen and the hidden cursor, then restores the
  terminal. An app that is killed never runs its own cleanup.
- **Files.** The app's own files (for `cmd/state`, `state.gooey`) come
  from a preopened directory mapped to the module's `/`.

`term` on `wasip1` reads stdin and writes stdout (`term.FromFiles`), and
waits for input with WASI's `poll_oneoff` instead of a blocking read: a
WASI module runs on one thread, and a blocking read of stdin would stop
every goroutine until a key arrived.

## The hosts here

- `rust/` (`gooey-host`): the reference host, on the `wasmtime` crate.
  `gooey-host [--allow-process] APP.wasm [DIR]` does the steps above
  itself: raw mode and the size through `crossterm`, the reset on every
  exit (a panic included), DIR read-only as `/`, and only `COLUMNS`,
  `LINES` and `TERM` in the module's environment.
  - `--allow-process` grants the `gooey_host.process_run` import (Go: the
    `host` package, `host.Run`): the module may run any program on this
    machine, in DIR or below it. Off by default. Each child gets the
    terminal: the host stops reading it (its stdin reader polls and can be
    paused, where wasmtime's own would keep a read pending and take the
    child's keys), leaves raw mode, waits, and takes the terminal back.
  - A module that uses `host.Run` imports `gooey_host`, so only
    `gooey-host` can run it; the Wasmtime CLI and the .NET demo refuse it
    at start (an unknown import). `cargo fmt --all --check`, `cargo clippy
  --workspace --all-targets -- -D warnings` and `cargo test --workspace`
  in `hosts/rust` are what CI's `rust` job runs.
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
