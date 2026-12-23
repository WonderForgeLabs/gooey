# Running a Gooey app as a WASI module

A Gooey terminal app builds for WASI with the standard Go toolchain and
runs under any WASI runtime:

```sh
cd cmd/state
GOOS=wasip1 GOARCH=wasm go build -o /tmp/state.wasm .
../../hosts/wasmtime/run.sh /tmp/state.wasm .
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

- `wasmtime/run.sh`: the Wasmtime CLI with the steps above.
- `dotnet/WasmHost`: a demo host in .NET on the Wasmtime NuGet package.
  It does the same steps from C#. .NET's console writes its own
  keypad-mode sequences at start and exit; they are harmless to Gooey.

The reference host is Rust, on the `wasmtime` crate, where the Component
Model, WASI 0.3, Gooey's own imports and terminal resize land (#634).
