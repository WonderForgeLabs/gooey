# Running a Gooey app under a WASI host

`gooey FILE.gooey` runs a markup-only document in the terminal it is
started from. Below that, a Go program builds for WASI and runs under any
WASI runtime. Both are here.

## `gooey`: run a document

```sh
(cd hosts/player && OUT=$PWD/target ./build.sh)   # the player component
export GOOEY_PLAYER_WASM=$PWD/hosts/player/target/player.wasm
hosts/web/build.sh                                 # the Web engine's page
export GOOEY_WEB_PAGE=$PWD/hosts/web/dist/page.html
(cd hosts/rust && cargo build --release --locked -p gooey)
hosts/rust/target/release/gooey hosts/player/samples/hello.gooey
```

The `gooey` build embeds the player and the page, and fails unless
`GOOEY_PLAYER_WASM` and `GOOEY_WEB_PAGE` are the absolute paths of
`player.wasm` and `page.html`. `hosts/web/build.sh` needs Node 24 and
pnpm. On Linux the build also needs WebKitGTK's development files
(`libwebkit2gtk-4.1-dev` on Debian and Ubuntu). `cargo build -p gooey
--no-default-features` builds a console-only `gooey`, which needs
neither the page nor WebKitGTK.

`gooey` is one standalone binary. It embeds the player, a Go component
(`hosts/player`) that exports `wasi:cli/run`, and runs it on the
`wasmtime` crate. The host protocol is the WIT world `gooey:host` in
`hosts/wit` (world `player`: it imports `process` and `view`). The WASI WIT it
depends on is wasmtime-wasi's, in `hosts/wit/deps`.

- `gooey [--allow-process] FILE` runs the document. `--allow-process`
  grants the `process` import to `host.Run`. It is no sandbox: the player
  may run any program on this machine with any arguments, and nothing
  contains the child. The child runs as your user, with `gooey`'s whole
  environment (not only the player's variables), and can reach any file
  you can. The host checks only the child's starting directory, a path
  under the document's directory with no `..`, and does not resolve
  symlinks, so even that directory can be outside it
  (`hosts/rust/gooey-host/src/process.rs` `ProcessHost`). It is off by
  default, and Windows refuses it with a usage error: the terminal cannot be handed
  to a child there, because the host has no stdin reader it can pause
  (`hosts/rust/gooey-host/src/terminal.rs` `process_grant`). No markup
  document in milestone 1 can call `host.Run`, so the flag grants nothing
  a document can use yet (#656).
- `gooey --check FILE` loads the document and prints its load errors, with
  no terminal needed. `gooey --version` prints the version.
- The document's directory is preopened read-only as `/`, so the document
  reads files beside it and nothing outside. A symlinked document resolves
  to its target's directory (`hosts/rust/gooey/src/args.rs` `document`).
  The page's `<x:Property>` declarations are its state
  (`hosts/player/load` `Document`). The `str`, `sets`, `env`, `fs` and
  `net` namespaces are granted. The player has no network, so a `net`
  call fails when it runs, with the namespace's `ERROR: …` result; the
  document still loads.
- The player's environment is `COLUMNS`, `LINES`, `TERM`, and those of
  the colour variables that `term/color.go` `colorDepthFrom` reads and
  that are set (`gooey-host` `terminal::color_env`): the value where it
  names a terminal or a version, and only `1` where it is a path or an
  identifier. So a 24-bit terminal draws in 24-bit colour. When `TERM` is unset, `gooey` passes
  `TERM=xterm-256color`, so the app still picks 256 colours: Windows
  consoles set no `TERM`. `gooey-host` passes `TERM` only when it is set.
- Exit codes: 0 on a normal run; 1 when the document fails to load, the
  player exits non-zero for any reason, or the terminal cannot enter raw
  mode (the error prints after the terminal is restored); 2 for a usage
  error, a missing file, or no terminal on stdin or stdout; 128 plus the
  signal's number when SIGTERM, SIGHUP, SIGINT or SIGQUIT ends it on unix
  (the terminal is restored first). A SIGINT or SIGQUIT that comes while a
  child has the terminal is the child's, and `gooey` goes on. The player's own non-zero code does not
  reach `gooey`. The component imports `wasi:cli/exit`'s `exit`, which
  carries only success or failure, and not `exit-with-code` (measured
  2026-12-21 with componentize-go v0.5.4: the names in the built
  `player.wasm`, and a player that called `os.Exit(3)`, and one that
  panicked, both made `gooey --check` exit 1).

`hosts/player/build.sh` needs componentize-go on `PATH` and Go 1.27.1 or
later, which every build in this Go workspace needs
([ADR-001](../docs/ADR/001-wasm-core-and-rust-host.md), Consequences).
CI builds the artifacts in Surface 7 of the Web engine spec
(`docs/specs/2026-12-21-gooey-web-engine.md`): Windows (MSVC, with the
Web engine), Linux with the Web engine (WebKitGTK linked dynamically),
Linux console-only (musl, static) and macOS (arm64). The jobs are
`gooey-binaries`, `gooey-linux` and `gooey-macos` in
`.github/workflows/ci.yml`.

## Engines, the picker and `register`

The surfaces are in `docs/specs/2026-12-21-gooey-web-engine.md`, which
refines the runner design, `docs/specs/2026-12-21-gooey-runner-design.md`.

`gooey` has two engines:

- **Console**, the default from a shell: the document runs in the
  terminal `gooey` started in, as above.
- **Web**: `gooey --engine web FILE.gooey` opens a desktop window (`wry`
  and `tao`, crate `hosts/rust/gooey-web`) and draws the running app in
  it. The player runs the App as in the console, on a 120 × 40 grid into
  a sink, and publishes a JSON mirror of its tree (`gooey.view.v0`). The
  page (`hosts/web`, embedded in `gooey`) draws that tree and sends the
  window's keys, clicks and pastes back. Closing the window ends the run.
  The Web engine needs a desktop. On Linux, when `DISPLAY` and
  `WAYLAND_DISPLAY` are both unset or empty, or GTK cannot reach the
  display, `gooey` says so, names `--engine console` and exits 2.

**The picker.** `gooey --picker FILE.gooey` is the command a file
manager runs for a double-clicked document. It shows a window with the
document's name and the two engines. Web turns that window into the
app's window. Console opens a terminal that runs `gooey FILE.gooey`.
When that run exits non-zero, the terminal stays open, shows the exit
code and waits for Enter (on Windows, for any key). The terminal is, on
Linux, the first that exists of `$TERMINAL` (only when its name is one
`gooey` knows), `x-terminal-emulator`, `gnome-terminal`, `ptyxis`,
`kgx`, `konsole` and `xterm`; on Windows, a new `cmd.exe` console; on
macOS, Terminal. "Always use this for .gooey files" remembers the
engine, and the next double-click uses it with no picker. `gooey
settings --forget` clears it. The remembered engine is one line,
`console` or `web`, in `gooey/engine` under the user's config directory:
`$XDG_CONFIG_HOME` or `~/.config` on Linux, `%APPDATA%` on Windows,
`~/Library/Application Support` on macOS. Finder starts an app bundle
with no file name and sends the document as an event, so on macOS
`gooey --picker` with no file waits for the document. On other systems
`--picker` with no file is a usage error.

**The grants.** A window run, from `--engine web` or from the picker,
gets the grants of a shell run without flags: the document's directory
read-only as `/`, no processes and no network. `--allow-process` is for
the console engine only; with `--engine web` it is a usage error. The
page loads only from `gooey`'s own URL (`gooey://localhost/`, on Windows
`http://gooey.localhost/`), and `gooey` serves it with a content policy
that blocks every network request.

**`gooey register`** makes `gooey` the handler for `.gooey` files, for
the current user, with no root or admin. A second `register` changes
nothing. `gooey unregister` undoes `register` as each system's item
below says, and is not an error when nothing is registered.

- **Linux:** `register` writes `~/.local/share/mime/packages/gooey.xml`
  (type `application/x-gooey`, glob `*.gooey`) and
  `~/.local/share/applications/gooey.desktop` (`Exec=<gooey> --picker
  %f`), under `$XDG_DATA_HOME` when it is set. Then it runs
  `update-mime-database`, `update-desktop-database` and `xdg-mime
  default gooey.desktop application/x-gooey`. A missing tool is reported
  and skipped. `unregister` removes the two files by name, without a
  check that `register` wrote them, and runs the first two tools again.
  It leaves the `application/x-gooey=gooey.desktop` line that `xdg-mime
  default` wrote in `mimeapps.list`; once the desktop entry is gone, that
  line names nothing.
- **Windows:** under `HKEY_CURRENT_USER\Software\Classes`, `.gooey`
  names `Gooey.Document`, whose `shell\open\command` is
  `"<gooey.exe>" --picker "%1"`. `unregister` deletes the
  `Gooey.Document` tree. It clears the value of `.gooey` only when that
  value is still `Gooey.Document`, and deletes `.gooey` only when nothing
  else is in it.
- **macOS:** `register` writes the app bundle `~/Applications/Gooey.app`
  (a copy of `gooey`, and an `Info.plist` that declares the `.gooey`
  document type), signs it ad hoc with `codesign`, registers it with
  LaunchServices and makes it the default handler. `unregister`
  unregisters the bundle and removes it. The bundle is not notarized.

Surface 5 of the Web engine spec has each system's details, the
registry values and the plist keys included. A console-only `gooey`
(built with `--no-default-features`) refuses `register`: a registered
document opens with `--picker`, which needs the window.

**Exit codes of a window run:**

- 0 when the window is closed after a normal run, or when the App quits
  (the App's own non-zero code cannot reach `gooey`, as above). A pick of
  Console ends the picker's process with 0; the console run's code shows
  in its terminal.
- 1 when the document fails to load or the player fails, and for Cancel
  or a closed picker. The error shows in the window, and the exit comes
  when the window is closed.
- 2 for a usage error: no desktop, `--engine web --allow-process`,
  `--picker` with no file outside macOS, or no document within five
  seconds on macOS.

A double-clicked document has no stderr that anyone reads, so its errors
show in the window. On Windows, an error from before the window shows in
a message box.

# Running a Gooey app as a WASI module

A Gooey terminal app builds for WASI with the standard Go toolchain and
runs under any WASI runtime:

```sh
GOOS=wasip1 GOARCH=wasm go build -o /tmp/state.wasm ./cmd/state
(cd hosts/rust && cargo build --release --locked -p gooey-host)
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
  cleanup. On unix, `gooey` and `gooey-host` also do this when SIGTERM,
  SIGHUP, SIGINT or SIGQUIT ends them, then exit with 128 plus the signal's
  number (`terminal::restore_on_signal`). SIGKILL leaves the terminal as
  the app left it.
- **Files.** The app's own files (for `cmd/state`, `state.gooey`) come
  from a preopened directory mapped to the module's `/`.

`term` on `wasip1` reads stdin and writes stdout (`term.FromFiles`), and
waits for input with WASI's `poll_oneoff` instead of a blocking read: a
WASI module runs on one thread, and a blocking read of stdin would stop
every goroutine until a key arrived.

## The hosts here

- `rust/` (`gooey-host`, the library and the Preview 1 CLI; `gooey`, the
  standalone runner): the reference host, on the `wasmtime` crate.
  `gooey-host APP.wasm [DIR]` does the steps above itself: raw mode and
  the size through `crossterm`, the reset when the module returns, on a
  panic and on the signals under Cleanup, DIR read-only as `/`, and only
  `COLUMNS`, `LINES`, `TERM` (when it is set) and the colour variables
  as `gooey` passes them (above) in the module's environment.
  - `gooey-host` takes no `--allow-process`: a Preview 1 module has no
    process import. `host.Run` on `wasip1` calls the runner registered
    with `host.SetRunner`, and the player component registers one that
    uses the `gooey:host` `process` import (see `gooey` above).
  - The commands CI's `rust` job runs are in the root `CLAUDE.md`,
    Verify.
- `wasmtime/run.sh`: the Wasmtime CLI with the steps above.
- `dotnet/WasmHost`: a demo host in .NET on the Wasmtime NuGet package.
  It does the same steps from C#. .NET's console writes its own
  keypad-mode sequences at start and exit; they are harmless to Gooey.

The Rust host is where the rest of Gooey's own imports (packs, the
network, `$HOME`, a process whose output is captured) and terminal resize
land (#634).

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
