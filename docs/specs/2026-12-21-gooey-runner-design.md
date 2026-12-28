# The Gooey runner: open a `.gooey` file and it runs

Status: design, 2026-12-21. Decisions marked "owner" are the owner's words
from the design conversation; decisions marked "call" are the author's,
open to correction.

**Merge order.** This spec merges before the code it records. A path
that is not on `main` when this spec merges comes from one of these PRs,
which merge after it, in this order, and each citation of such a path
names its PR:

1. [#646](https://github.com/WonderForgeLabs/gooey/pull/646): `term` as a
   WASI module, `hosts/README.md`.
2. [#647](https://github.com/WonderForgeLabs/gooey/pull/647): `gooey-host`
   (`hosts/rust`), ADR-001 (`docs/ADR/001-wasm-core-and-rust-host.md`),
   the hand-made `process_run` import.
3. [#659](https://github.com/WonderForgeLabs/gooey/pull/659): the runner
   `gooey` (`hosts/rust/gooey`), the player (`hosts/player`), the WIT
   world (`hosts/wit/world.wit`), the process grant and the colour grant.
4. [#661](https://github.com/WonderForgeLabs/gooey/pull/661): the Web
   engine, the picker, the console launchers and registration
   (`hosts/web`, `hosts/rust/gooey-web`, the Web engine spec
   `docs/specs/2026-12-21-gooey-web-engine.md`).
5. [#668](https://github.com/WonderForgeLabs/gooey/pull/668): packs as
   WASM packages (`hosts/wit/packs.wit`).

## 1. Intent

A standalone executable that is the program for `.gooey` files: start it
from a shell with a document and the app runs in that terminal;
double-click a document in a file manager and you pick an engine to run
it in. The owner: "I want a standalone executable that registers as a
handler for .gooey files. That is the rust renderer", and "it's literally
a runner".

It is the same thing `hosts/rust` (`gooey-host`, #647) started as, grown
up: ADR-001 (`docs/ADR/001-wasm-core-and-rust-host.md`, #647) already
makes the Rust host the place that runs Gooey's core as WASM, owns the
terminal and grants every capability. The runner adds the document as the
unit you open, the engines that draw it, and the OS integration.

## 2. Behaviour

- **From a shell:** `gooey app.gooey` runs the app in that terminal (the
  console engine). No prompt. (owner: option C, "started from shell, runs
  console in that terminal")
- **Double-clicked:** the runner shows an engine picker (owner: "it
  prompts you to pick an engine"):
  - **Console**: launches the system's terminal application with
    `gooey app.gooey` inside it.
  - **Web (TypeScript in a system webview)**: a webview window the runner
    opens itself (owner: "typescript via Tauri"; §3 says which Tauri
    parts).
  - **.NET MAUI desktop**: a native window (owner: ".net maui (desktop?)").
- The picker lists only the engines available on this machine: MAUI has
  no Linux desktop target (Windows and macOS only), so it is absent on
  Linux; Web needs the system webview.
- **Remembering (call):** the picker has an "always use this engine for
  .gooey files" box; `gooey settings` (or the picker opened with a
  modifier key, builder's choice) clears it. Without it the picker shows
  every time.

```
┌─ Open status-board.gooey with ───────────┐
│  ( ) Console   — in a terminal window    │
│  (•) Web       — a window on this desktop│
│                                          │
│  [ ] Always use this for .gooey files    │
│                        [Cancel]  [Open]  │
└──────────────────────────────────────────┘
```

## 3. What is one executable, and what is not

The runner is one Rust executable, `gooey` (call: the name; `gooey-host`
becomes its library crate). It holds:

- the entry points (shell, double-click, `gooey register`, `gooey settings`);
- the core host: wasmtime, the embedded Gooey core as WASM, the host
  imports (process, the view, packs, later network and terminal resize),
  the grants (ADR-001; OPA later);
- the console engine (in-place in a shell; launches the system terminal
  with itself when double-clicked);
- the Web engine: a webview window in the same process, with the
  TypeScript renderer bundled into the executable as web assets;
- the picker, drawn in that same webview (call: no second UI toolkit).

**Tauri, concretely (call):** the runner uses Tauri's own webview and
window libraries, `wry` and `tao`, not the full Tauri app framework. The
runner already owns its event loop, its configuration and its packaging;
the framework's builder, config file and bundler would duplicate them.
The webview is the same one Tauri uses (WebKitGTK, WebView2, WKWebView).

**A machine with no desktop (call):** on Linux the webview links
WebKitGTK and GTK, and a binary that links them cannot start where they
are missing, console mode included. So the GUI parts sit behind a cargo
feature, `gui`, on by default: the desktop build is the one executable
described here; a `--no-default-features` build is a console-only `gooey`
for servers and SSH sessions, without the picker and the Web engine.

**The MAUI engine is not in it.** .NET MAUI cannot live in a Rust
process, so it is a separate .NET executable (`gooey-maui`, call), built
on the MAUI renderer (`clients/dotnet/Gooey.Maui`). ScadBuddy's phone app
is MAUI today, but the owner (2026-12-21): "SB doesn't need to be maui";
Tauri 2 also targets Android and iOS, so the web renderer may serve the
phone too. The MAUI engine stays here because the owner listed it. The
runner starts it and serves the app to it; the runner still owns the app,
MAUI only draws.

**Every binary is standalone** (owner, 2026-12-21: "all of the
binaries should be stand alone"): the WASM components it runs are embedded
in it (`include_bytes!`), and it needs no runtime that the system does
not already have, so one file is the whole install. "Standalone" does not
mean that no C runtime is linked dynamically. On each system:

- **Linux, console-only:** `x86_64-unknown-linux-musl` with
  `cargo zigbuild`, one statically linked executable (#659; its CI job
  fails when `file` does not report it statically linked).
- **Linux, with the Web engine:** WebKitGTK and GTK are system libraries
  and stay dynamic; that is what the `gui` feature is for.
- **Windows, measured 2026-12-21:** the pack test's host, cross-built on
  linux/arm64 for `x86_64-pc-windows-gnu` with `cargo zigbuild` and
  `+crt-static` (Zig 0.17.1 as the linker), is one 33 MB `.exe` that
  imports only DLLs that ship with Windows: kernel32, ntdll, and the
  Universal C Runtime (UCRT), which is part of Windows 10 and later. So
  that build links the C runtime dynamically, against the system's copy.
  The owner ran it on Windows the same day: it works.
- **Windows, the shipped build:** `x86_64-pc-windows-msvc` with
  `cargo xwin` and `+crt-static` (owner, 2026-12-21: "MSVC via
  cargo-xwin"; Web engine spec, #661), because only the MSVC target links
  WebView2's loader statically. With `+crt-static` the MSVC target links
  the UCRT statically too, so this `.exe` is expected to import no UCRT
  DLL. That is not measured yet: `.github/scripts/check-windows-imports.sh`
  (#661) holds the expected import list, written before the first real
  build, and its first CI run is the measurement.
- **macOS:** `aarch64-apple-darwin`, linking only the system's
  frameworks and `libSystem` (Web engine spec, Surface 7, #661).

## 4. How it runs

### 4.1 The player

The core embedded in the runner is a generic **player**: a Go program in
`hosts/player` (#659), its own nested module (§4.3), built as a WASI component with componentize-go
and compiled into the runner (`include_bytes!`), as native code for the
runner's system that `gooey`'s build.rs makes from the component (#655).
It reads the document
named in its arguments and builds it with `markup.Page` and a
`markup.Context` whose `Values` are the document's own `<x:Property>`
declarations; there is no Go view model. Later it resolves the
document's `<Gooey.Packages>` (epic #633; the contract is #668). No code
is compiled per app.

**Namespaces are registered process-wide.** The player
(`hosts/player/load` `Document`, #659) calls `markup.RegisterValues` for
the `str`, `sets` and `env` value namespaces and
`markup.RegisterHandlers` for the `fs` and `net` handler namespaces.
Those registries are process-wide, and the player's process runs one
document, so the registrations are that document's grants. §5's grants
map onto these calls:

| grant (§5) | registration |
| --- | --- |
| the document's directory, read-only | `fs`, rooted at the preopened `/` (the document's directory) |
| no environment variables | `env`, with no names granted: `{{env:Get …}}` of any name is a load error |
| no network | `net` is registered, but no host import gives the player a network |
| string and set helpers | `str` and `sets` (no capability) |

- **A namespace the player does not register** fails at **load time**:
  loading refuses a document that uses it, and `gooey --check` reports
  it.
- **`net` fails at call time.** Go's HTTP client cannot dial under WASI,
  so a `net` call returns the namespace's ordinary `ERROR: …` result; the
  document still loads (call). The network becomes a host import later
  (ADR-001).
- `markup.Context.Providers` (on `main` since #604) grants handler
  namespaces per context, and `markup.Context.ValueProviders` (#931)
  grants value namespaces per context.
  The player does not use it: with one document per process the
  process-wide registries are enough.
- `gooey-host` passes the player its arguments (`[player, "/<file>"]`,
  with `--check` to load only, #659, and `--view` for a window, #661), so
  the runner hands the player the document path.

**Building it into the runner (call):** `build.rs` does not run Go. The
`rust` CI job builds the player with `hosts/player/build.sh` (Go, then
componentize-go, downloaded pinned by sha256) first, and points the Rust
build at the result with `GOOEY_PLAYER_WASM` (#659). The same script
does it for local builds. The wasm is not committed.

Consequence, stated plainly: today every `.gooey` in the repo pairs with
a `main.go` that supplies its view model and commands. Until
`<Gooey.Packages>` exists, the runner runs documents whose logic is only
markup plus the built-in namespaces. A document that needs its own code
waits for packages. The first slice therefore ships markup-only sample
documents (`hosts/player/samples`, #659) to prove the runner end to end.

### 4.2 Modes of the player

- **Console mode** (#659): the player renders with Gooey's own cell and
  pixel renderer to stdout and reads keys from stdin, as the `cmd/*`
  demos do under `gooey-host`. Measured 2026-12-21 on linux/arm64 (#647,
  `hosts/README.md` "Which demos run"): every `cmd/*` and `apps/*` demo
  builds with `GOOS=wasip1`, and every one runs but these, each of which
  needs something a WASI module does not have:
  - `cmd/prefs`: no `$HOME` or `$XDG_CONFIG_HOME` (the host passes
    neither);
  - `apps/gitui`: runs `git` through the `exec` pack and captures its
    output, and `host.Run` hands over the terminal instead;
  - `apps/kanban` and `apps/dynamic-activities`: reach Temporal over the
    network (kanban also starts a companion process).
- **View mode** (#661, interim): `--view /<file>`. The App runs as in the
  console, drawing into a sink, and a view loop publishes its tree as
  `gooey.view.v0` JSON and feeds the window's input into the App's one
  input stream (§4.3).
- **Serve mode** (not built; after §9 step 2): the player runs the
  headless semantic backend (the served-UI stack, #604–#616) and its tree
  travels as `gooey.serve.v1` messages instead of `gooey.view.v0`.

### 4.3 The host protocol is a WIT world

The runner and the player talk through one WIT world, `gooey:host`
(`hosts/wit/world.wit`, #659), as the packages design and ADR-001 already
require ("everything that touches the host is a WIT import"). No
hand-made ABI.

**The player exports only `wasi:cli/run`, and that decides the
direction.** The App's whole loop runs inside the host's one call to
`run` (measured below). wasmtime borrows the instance's store for that
whole call, so the host cannot call a second export of the player while
the app runs; that would need the component model's async features,
which this world does not use. So every exchange while the app runs is an
**import the player calls**:

- `gooey:host/process` (#659): `run`, the terminal handoff of #647, in
  WIT.
- `gooey:host/view` (#661): `attached`, `publish(tree)` and
  `take-input()`. The player pushes its tree when it changes and pulls
  the input that arrived since its last call; `take-input` never blocks.
  A console run answers `attached` with false. The messages are
  `gooey.view.v0` JSON (Web engine spec, Surface 2).
- `gooey:host/packs` (#668): `load`, `check` and `call` for the document's
  packs.
- `gooey:host/terminal`: `size`, the console's size now, or none for a
  run with no console. The player asks ten times a second and lays the
  page out again when the answer changed.
- Later: files, network, secrets, each granted by the runner.

There is no `gooey:serve/session` export (call, replacing this spec's
first draft, which had one with `open`, `get` and `act`: the host could
not call it while `run` holds the store). **Converging on
`gooey.serve.v1`** (§9 step 2, call): the `view` import keeps its
direction, and its messages become the `gooey.serve.v1` tree and the
§4.4 key and pointer events in place of `gooey.view.v0`.

- The Web engine reaches the runner over wry's IPC
  (`window.ipc.postMessage` and `evaluate_script`, Web engine spec,
  Surface 3), and the runner hands that input to the player through
  `take-input`.
- The MAUI engine (not built) is to reach the runner over a local
  `gooey.serve.v1` gRPC endpoint (tonic) bound to the child it started;
  the runner turns its calls into `view` messages.
- The runner's side is generated with wasmtime's `bindgen!`; the player's
  side with componentize-go (Bytecode Alliance), which builds a component
  from a Go module and a WIT world.

**Correction of #647:** `gooey_host.process_run` there is a hand-made
core-module import (pointers, NUL-separated strings, numeric codes),
built because the Go core is a plain WASI preview 1 module and a plain
module cannot use WIT. It is interim: #659 replaces it with
`gooey:host/process`.

**Measured 2026-12-21 on linux/arm64:** componentize-go v0.5.4 with
standard Go 1.27.5 (a patched Go is needed only for the component model's
async features, which this world does not use) builds a Go component
for a world with one custom import and one custom export. A Rust host on
wasmtime 52 with `bindgen!` and `wasmtime_wasi::p2` calls the export, the
Go side calls the host's import inside it, and typed results come back
both ways (`result<s32, string>`: exit codes 0 and 1, and a host error
for a missing program). So the WIT world works end to end with standard
Go (owner: "we can upgrade go").

**The Go pin.** componentize-go needs Go 1.27.1 or later, and that is the
`go` line of [`hosts/player/go.mod`](../../hosts/player/go.mod) (#659).
The runner does not need more than that of any other module.
[#691](https://github.com/WonderForgeLabs/gooey/pull/691) moves `go.work`
and every module on `main`, the root one included, to Go 1.27.5 for its
own reasons. The probe above ran Go 1.27.5.

**Measured 2026-12-21, a pack in Rust:** a pack component written in
Rust (`wit-bindgen`, target `wasm32-wasip2`, 100 KB) exports
`functions.call` and imports a host `env` capability. A Go player
component (componentize-go, 6.7 MB, Gooey's real markup loader and cell
renderer inside) imports `functions` and registers it as a markup value
namespace, so `{{rust:Greet}}`, ``{{rust:Shout `…`}}`` and
`{{rust:WordCount .Sentence}}` resolve to computed properties. The Rust
host links both, each in its own store: the player's import is served by
calling the pack, and the pack's `env.get` sees only the names the host
granted. One render of a bordered document with four pack calls took
0.8 ms; an unknown function rendered as the pack's typed error, not a
trap. Throwaway code; the design it proves is §4.3.

**Measured 2026-12-21, a console loop as a component:** a Go program
that runs Gooey's loop must be a library-style component (componentize-go)
that **exports `wasi:cli/run`**; the host calls `run` and the whole app
runs inside the call, goroutines, timers and stdin included. A plain
`go build` module converted with the Preview 1 command adapter crashes
before `main` (the adapter calls the module's `cabi_realloc` before Go's
runtime exists). Gooey needs a larger wasm stack than wasmtime's default
(the hosts set `max_wasm_stack` 8 MiB, `async_stack_size` 16 MiB).

### 4.4 Every client is a mirror of one running app

Owner, 2026-12-21, after the side-by-side demo (branch
`spike/side-by-side`): "all events and bindings etc", "it's a mirror of
state", "even the selected focus elements", and on colours that differed
between two consoles, that they must not. Decided:

- **One app, many views.** The app runs once, in the player. Every engine
  and every remote client is a view of it: the console, the Web engine, a
  console client on another machine (`gooey attach URL`, the demo's
  `gooey-mirror`), later MAUI. No client holds any of the app's state.
- **The tree carries everything a view needs to look the same:** each
  element's role, value and states; **focus and hover**; a text box's
  **caret and selection**; the **resolved style** the app draws the
  element with (colours, bold, dim, underline, reverse), next to its
  style token (#614); and its **bounds** in the app's layout.
  `gooey.view.v0` (#661) carries all of these but the style token.
- **Input goes back as events, not only as acts.** Every key (in Gooey
  gesture syntax) and every pointer event goes into the app's one input
  stream, so typing lands at Gooey's caret, KeyBindings fire, Tab moves
  Gooey's focus and a click hits what Gooey's hit testing finds. A client
  maps a pointer event from its own layout to the app's: the same offset
  into the same element, or the same fraction along a bar. The semantic
  acts (`invoke`, `set`) stay for clients with no keyboard or pointer
  (ScadBuddy notifications).
- **A console client draws with Gooey's own components**, bound to the
  tree's values, the app's resolved style bound on top, the app's focus
  shown with `FocusState.SetFocused` and its caret with `SetCaret`; it
  previews every key and pointer event (`PreviewKeyHandler`,
  `PreviewMouseHandler`) and sends them on. Measured in the demo: at the
  same width its screen matched the app's, text and colour escapes,
  through focus moves, typing and colour-picker changes.
- **Components without semantics are invisible to every view but the
  app's own console.** The demo found `ColorPicker` had none; it now
  reports a `color` role (value `#rrggbb`, channel, bar geometry), which
  role set v1 lacks. Every component gets semantics, and the role set
  grows to cover them, each with conformance fixtures (#616).
- **This changes `gooey.serve.v1`:** the Node gains focus, hover, caret,
  selection, resolved style and bounds; Act gains key and pointer
  events. These land as one contract change on top of the served-UI
  stack (#604–#616), after it merges.
- **Every view goes through the `view` import** (§4.3); the runner fans
  the player's one stream of trees out to each attached view and merges
  their input into the one `take-input` queue (call).

**The remote endpoint (not built).** Neither #659 nor #661 has a remote
endpoint or `gooey attach`. What exists is the side-by-side demo's guard
(`spike/side-by-side` `cmd/sidebyside/main.go`): plain HTTP on
`127.0.0.1` by default, a 16-byte random token made per run and shown on
the console, read from the URL query `?t=` or an `X-Token` header and
compared in constant time, POST bodies only as JSON, and a POST whose
`Origin` is not the page's own refused. The runner's endpoint (§9 step 3)
follows these calls:

- **Enabling it is a grant.** It is off by default. Only the user turns
  it on, with a flag on a shell command line (`gooey --serve ADDR
  app.gooey`; the builder names the flag); a document cannot turn it on,
  and the picker offers no control for it in the first slice. A remote
  client can type into the app, so the grant gives the app's input to
  whoever holds the token.
- **Transport.** It listens on loopback unless the user names another
  address. On loopback, plain HTTP; on any other address, TLS only.
  Messages are the §4.4 tree and input messages, JSON or protobuf.
- **The token.** 128 random bits per run, made when the endpoint starts,
  printed only on the runner's own console, and never written to a file
  or a log. `gooey attach` sends it in a request header, never in the
  URL, because a URL lands in shell history and proxy logs. The runner
  compares it in constant time and refuses a request without it.

### 4.5 Renderers

The Web and MAUI engines draw the semantic tree, so they show the served
role set only: no `Canvas`, no pixel graphics, no terminal-only
elements. The target renderers are the served-UI clients (ScadBuddy's
web and phone clients); the runner is one more host for them, and the
conformance suite (#616) is how both prove they draw the same thing.
Where they live is already decided by the served-UI design (ScadBuddy
`docs/superpowers/specs/2026-12-19-gooey-served-ui-design.md` §5.5):
`clients/web/gooey-react` (npm package, React 19,
[#600](https://github.com/WonderForgeLabs/gooey/issues/600)) and
`clients/dotnet/Gooey.Maui` (NuGet package), both in Gooey, shipped as
GitHub Release assets. Neither exists yet. Until `clients/web/gooey-react`
does, the Web engine draws with `hosts/web` (#661), an interim TypeScript
renderer for `gooey.view.v0` (§7). The MAUI engine waits for
`Gooey.Maui`.

**Transport (call):** each renderer takes its transport as an interface
with the `gooey.serve.v1` message types, and trees are **pushed** through
it, as §4.3 pushes them to the runner:

- `open(hello, onTree)` starts the view. The transport calls `onTree` with
  the first snapshot and then with every later snapshot or diff, in
  revision order. A renderer never asks for a tree, so it has no `get` and
  no timer. Which surface it is belongs to the transport.
- `act(act)` sends one input message and does not wait for its effect,
  which arrives through `onTree` like any other change. Key and pointer
  events travel as acts too (§4.4: Act gains them); there is no second
  input call.
- `close()` ends the view.

How a tree reaches `onTree` is each transport's own business:

- The runner's Web engine supplies one over wry's IPC. The runner calls
  `onTree` with `evaluate_script` each time the player publishes, and an
  act is a `window.ipc.postMessage` that lands in the `take-input` queue
  (§4.3). Nothing polls. `hosts/web` (#661) already works this way with
  `gooey.view.v0`: the host calls `window.gooey.tree(...)`.
- ScadBuddy's clients supply a network transport, and `gooey-maui`
  supplies a gRPC one to the runner's local endpoint. `ServeService` has
  no streaming call, so these two poll `Get` with the revision they hold,
  and pass on what it returns, and the tree each `Act` answers with, to
  `onTree`. The runner's endpoint answers `Get` from the latest tree the
  player published. The polling lives in the transport, so a streaming
  call added later changes no renderer.

This is a requirement the runner places on the renderers' work.

## 5. Grants: a double-clicked document is untrusted

A document opened by double-click came from anywhere. Following ADR-001
(host grants, packs ask, v0 whole-capability grants):

- default: the document's own directory, read-only, mapped to `/`;
  `COLUMNS`, `LINES`, `TERM` and `COLORTERM`; nothing else;
- **the colour grant:** the host resolves the terminal's colour depth
  itself and tells the player only through `TERM` and `COLORTERM`. It
  passes no terminal identity variable: some hold absolute paths
  (`ALACRITTY_SOCKET`, `WEZTERM_EXECUTABLE`, `GHOSTTY_RESOURCES_DIR`)
  that name the user's home directory or uid. Without a colour variable a
  24-bit terminal draws in 256 colours (measured 2026-12-21). **The built
  code passes more, but no path:** a console run (#659) passes the value
  of each variable that names a terminal or a version (`gooey-host`
  `terminal::VALUE_ENV`), and only `1` for each one whose value is a path
  or an identifier (`terminal::PRESENCE_ENV`). Both lists follow
  `term/color.go`, so a change there widens the grant. A markup document
  cannot read them, because the player grants `env` no names (§4.1). See
  [#681](https://github.com/WonderForgeLabs/gooey/issues/681). A window
  run (#661) already passes exactly `COLUMNS=120`, `LINES=40`,
  `TERM=xterm-256color` and `COLORTERM=truecolor`;
- no process launching, no network, no secrets by default;
- `gooey --allow-process app.gooey` (and later named environment
  profiles) from a shell is how a user grants more. The picker shows no
  grant controls in the first slice (call).

## 6. OS integration

`gooey register` makes the runner the current user's handler for
`.gooey` files, with no installer, no root and no admin; `gooey
unregister` undoes it. #661 builds it on Linux, Windows and macOS; the
exact files, keys and plist entries are in the Web engine spec,
Surface 5:

- **Linux:** a shared-MIME-info type (`application/x-gooey`, glob
  `*.gooey`) under `~/.local/share/mime/packages/` and a `.desktop` entry
  under `~/.local/share/applications/` with `Exec=<gooey> --picker %f`,
  then `update-mime-database`, `update-desktop-database` and
  `xdg-mime default`.
- **Windows:** a ProgID, `Gooey.Document`, for `.gooey` under
  `HKEY_CURRENT_USER\Software\Classes`, opening `"<gooey.exe>" --picker
  "%1"`.
- **macOS:** an app bundle `~/Applications/Gooey.app` that declares the
  document type (a UTI), signed ad hoc and registered with LaunchServices.
  It is not notarized.

**The console engine from a double-click is a security boundary.** The
file name comes from the untrusted side: a document can be named
`$(…).gooey`. So the launcher (`hosts/rust/gooey/src/launch.rs`, #661;
every detail is in the Web engine spec, Surface 6) keeps to these rules:

- It starts the terminal running `<gooey> <file>`, both **absolute
  paths**: the same executable and the document.
- It passes the paths as **separate arguments or environment variables,
  never spliced into script text**, and never interprets them. On Linux
  the argument vector is `[<terminal>, <flag>, "sh", "-c", <hold>,
  <gooey>, <file>]`, where `<hold>` is fixed text that runs `"$0" "$1"`,
  so `sh` gets the paths as `$0` and `$1`. On Windows `cmd.exe`, started
  by its absolute path with `/d` (no AutoRun), reads them from
  `GOOEY_EXE` and `GOOEY_FILE` with delayed expansion, whose result is
  not parsed again. The exception is macOS, whose `.command` script
  holds each path single-quoted, with each `'` written as `'\''`.
- **A per-terminal flag table** (`launch.rs` `KNOWN`): each Linux
  terminal gets the flag that keeps the argument vector (`--`, `-x` or
  `-e`), because some terminals' `-e` takes one shell-parsed string.
- **`$TERMINAL` is used only when its base name is in that table**;
  otherwise the launcher skips it with a note on stderr and tries the
  fixed list in `launch.rs` `TERMINALS`.
- **Windows** always opens a new console (`CREATE_NEW_CONSOLE`), not
  `wt.exe` (a call in the Web engine spec that refines this spec);
  Windows 11 hands it to Windows Terminal when that is the default
  terminal. **macOS** opens the script with `open -a Terminal`.
- A non-zero exit keeps the terminal open with the exit code until the
  user presses Enter, so the error can be read.

## 7. Goals, non-goals, anti-goals

- **Goals:** one executable to install; opening a document is the whole
  user story; the same document runs in every engine; the runner is the
  only holder of authority.
- **Non-goals now:** rendering terminal-only elements in Web or MAUI;
  per-app native builds; an installer; notarizing the macOS bundle or
  signing it beyond ad hoc; running the core inside the Web or MAUI
  engine (they stay renderers of a tree the runner serves).
- **Anti-goals:** a double-clicked document that can run programs or
  reach the network without the user granting it; a second UI model for
  the engines (they draw the served tree, nothing else); bundling
  Chromium (the runner uses the system webview).
- **The accepted exception, with an expiry:** `gooey.view.v0`, the
  interim JSON mirror that `hosts/web` draws (#661, owner 2026-12-21:
  "Interim JSON, converge later"). It exists because `gooey.serve.v1`
  lacks the §4.4 fields. It expires with §9 step 2: when
  `gooey.serve.v1` gains them, the `view` import carries
  `gooey.serve.v1` (§4.3), and `gooey.view.v0` and `hosts/web` are
  removed.

## 8. Approaches considered

- **(A) Core embedded as WASM in the runner** (chosen, owner "Yes"):
  one process; packages sandboxed; the runner carries the views for the
  Web and MAUI engines. Matches ADR-001.
- **(B) A native Go player as a child process serving `gooey.serve.v1`
  on a socket:** fastest to all three engines, but packages would run
  unsandboxed in native Go, against ADR-001, and it would be rebuilt when
  packages arrive. Rejected.
- **Electron for the Web engine:** replaced by Tauri's webview (owner:
  "typescript via Tauri"): Rust like the runner, the system webview, no
  bundled Chromium.

## 9. Order of work

1. **The runner, console engine:** `gooey app.gooey` in a shell, the
   embedded player (a Go component exporting `wasi:cli/run`, §4.3) in
   console mode, `gooey:host/process` in WIT replacing #647's hand-made
   import, a markup-only sample document; standalone Linux (musl) and
   Windows (`x86_64-pc-windows-gnu`, zigbuild) builds. Built in #659
   (plan `docs/plans/2026-12-21-gooey-runner-m1.md`).
2. **The mirror contract (§4.4):** the `gooey.serve.v1` additions (focus,
   hover, caret, selection, resolved style, bounds; key and pointer acts),
   semantics for every component that lacks them (`ColorPicker` first),
   conformance fixtures; after the served-UI stack merges. Then the
   `view` import carries `gooey.serve.v1`, and `gooey.view.v0` is
   removed (§7).
3. **Views of the running app:** the player keeps drawing its console
   while it serves its tree; `gooey attach URL`, the console client of
   §4.4, as a runner subcommand; the remote endpoint with its token
   (§4.4). Not built.
4. **Double-click:** `gooey register`, the picker in a webview, the
   console engine launching the system terminal (§6). Built in #661
   (spec `docs/specs/2026-12-21-gooey-web-engine.md`, plan
   `docs/plans/2026-12-21-gooey-web-engine.md`) on Linux, Windows and
   macOS.
5. **The Web engine:** the webview window and the TypeScript renderer
   ([#600](https://github.com/WonderForgeLabs/gooey/issues/600), shared
   with the web client), a mirror per §4.4. Built in #661 as an interim:
   a `wry` and `tao` window, and `hosts/web` drawing `gooey.view.v0`,
   which the player pushes through the `gooey:host/view` import (§4.3),
   until step 2.
6. **The MAUI desktop engine:** `gooey-maui` on Windows and macOS over
   the runner's local gRPC endpoint. Needs the MAUI renderer. Not built.
7. **Windows and macOS registration and packaging.** Registration built
   in #661 (§6). Packaging is one standalone binary per system (§3):
   #661 moves the Windows build to `x86_64-pc-windows-msvc` with
   cargo-xwin and `+crt-static` in the `gooey-binaries` CI job, and
   builds macOS on a hosted `macos-latest` runner. There is no
   installer, and the macOS bundle is not notarized.

## 10. Left to the builder

- Crate layout under `hosts/rust` (runner binary beside the library).
- How the picker's webview page is built and bundled.
- Where the remembered engine choice is stored (the platform's config
  directory).
- How often the two polling transports call `Get` (§4.5).
- The sample documents.
