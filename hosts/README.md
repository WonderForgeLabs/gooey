# Running a Gooey app under a WASI host

`gooey FILE.gooey` runs a markup-only document in the terminal it is
started from. Below that, a Go program builds for WASI and runs under any
WASI runtime. Both are here.

## `gooey`: run a document

```sh
(cd hosts/player && OUT=$PWD/target ./build.sh)   # the player component
export GOOEY_PLAYER_WASM=$PWD/hosts/player/target/player.wasm
(cd hosts/rust && cargo build --release -p gooey)
hosts/rust/target/release/gooey hosts/player/samples/hello.gooey
```

The `gooey` build embeds the player and fails unless `GOOEY_PLAYER_WASM`
is the absolute path of its `player.wasm`.

`gooey` is one standalone binary. It embeds the player, a Go component
(`hosts/player`) that exports `wasi:cli/run`, and runs it on the
`wasmtime` crate. The host protocol is the WIT world `gooey:host` in
`hosts/wit` (world `player`: it imports `process`). The WASI WIT it
depends on is wasmtime-wasi's, in `hosts/wit/deps`.

- `gooey [--allow-process] FILE` runs the document. `--allow-process`
  grants the `process` import to `host.Run`. It is off by default.
- `gooey --check FILE` loads the document and prints its load errors, with
  no terminal needed. `gooey --version` prints the version.
- The document's directory is preopened read-only as `/`, so the document
  reads files beside it and nothing outside. A symlinked document resolves
  to its target's directory (`hosts/rust/gooey/src/args.rs` `document`).
  The page's `<x:Property>` declarations are its state
  (`hosts/player/load` `Document`). The `str`, `sets`, `env` and `fs`
  namespaces are granted.
- Exit codes: the app's own code on a normal run; 1 when the document
  fails to load or the terminal cannot enter raw mode (the error prints
  after the terminal is restored); 2 for a
  usage error, a missing file, or no terminal on stdin or stdout.

`hosts/player/build.sh` needs Go 1.27.1 or later (the player is its own
module; the root module's `go` directive does not change) and
componentize-go on `PATH`. CI builds Linux (musl) and Windows (gnu)
binaries of `gooey` (`.github/workflows/ci.yml`, job `gooey-binaries`).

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

- `rust/` (`gooey-host`, the library and the Preview 1 CLI; `gooey`, the
  standalone runner): the reference host, on the `wasmtime` crate.
  `gooey-host APP.wasm [DIR]` does the steps above
  itself: raw mode and the size through `crossterm`, the reset on every
  exit (a panic included), DIR read-only as `/`, and only `COLUMNS`,
  `LINES` and `TERM` in the module's environment.
  - `gooey-host` takes no `--allow-process`: a Preview 1 module has no
    process import. `host.Run` on `wasip1` calls the runner registered
    with `host.SetRunner`, and the player component registers one that
    uses the `gooey:host` `process` import (see `gooey` above).
  - `cargo fmt --all --check`, `cargo clippy --workspace --all-targets --
    -D warnings` and `cargo test --workspace` in `hosts/rust` are what
    CI's `rust` job runs.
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
`go run` through `host.Run`. Under `gooey-host` that call has no runner,
so the browser lists the demos but cannot launch one until it builds as a
component (#652).

The rest stop at start on something a WASI module does not have:

- `cmd/prefs`: no `$HOME` or `$XDG_CONFIG_HOME` (the host passes neither).
- `apps/gitui`: runs `git` through the `exec` pack, which captures the
  output; `host.Run` hands over the terminal instead, so gitui waits for a
  capturing process import.
- `apps/kanban`, `apps/dynamic-activities`: reach Temporal over the network
  (kanban also starts a companion process).
