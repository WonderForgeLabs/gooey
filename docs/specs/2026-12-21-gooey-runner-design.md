# The Gooey runner: open a `.gooey` file and it runs

Status: design, 2026-12-21. Decisions marked "owner" are the owner's words
from the design conversation; decisions marked "call" are the author's,
open to correction.

## 1. Intent

A standalone executable that is the program for `.gooey` files: start it
from a shell with a document and the app runs in that terminal;
double-click a document in a file manager and you pick an engine to run
it in. The owner: "I want a standalone executable that registers as a
handler for .gooey files. That is the rust renderer", and "it's literally
a runner".

It is the same thing `hosts/rust` (`gooey-host`) started as, grown up:
ADR-001 (`docs/ADR/001-wasm-core-and-rust-host.md`) already makes the
Rust host the place that runs Gooey's core as WASM, owns the terminal and
grants every capability. The runner adds the document as the unit you
open, the engines that draw it, and the OS integration.

## 2. Behaviour

- **From a shell:** `gooey app.gooey` runs the app in that terminal (the
  console engine). No prompt. (owner: option C, "started from shell, runs
  console in that terminal")
- **Double-clicked:** the runner shows an engine picker (owner: "it
  prompts you to pick an engine"):
  - **Console**: launches the system's terminal application with
    `gooey app.gooey` inside it.
  - **Web (TypeScript in Tauri)**: a webview window the runner opens
    itself (owner: "typescript via Tauri").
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
  imports (process, files, later network and terminal resize), the
  grants (ADR-001; OPA later);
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
runner
starts it and serves the app to it; the runner still owns the app, MAUI
only draws.

**Every binary is standalone** (owner, 2026-12-21: "all of the
binaries should be stand alone"): the WASM components it runs are embedded
in it (`include_bytes!`), and the C runtime is linked statically, so one
file is the whole install. Measured 2026-12-21: the pack test's host,
cross-built on linux/arm64 for `x86_64-pc-windows-gnu` with
`cargo zigbuild` and `+crt-static` (Zig 0.17.1 as the linker), is one
33 MB `.exe` that imports only Windows system DLLs (kernel32, ntdll, the
Universal C Runtime of Windows 10 and later). The owner ran it on Windows the same day: it works.
The Linux webview (WebKitGTK) is a system library and stays dynamic;
that is what the `gui` feature is for.

## 4. How it runs

### 4.1 The player

The core embedded in the runner is a generic **player**: a Go program
(`cmd/player`, call; new, part of step 1) built with `GOOS=wasip1`,
compiled once into the runner (`include_bytes!`). It reads the document
named in its arguments and builds it with `markup.Build` and a
`markup.Context` that registers Gooey's built-in handler and value
namespaces (`net`, `fs`, `env`, `str`, `sets`) and no Go view model:
state comes from the document's own `<x:Property>` declarations. Later it
resolves the document's `<Gooey.Packages>` (epic #633). No code is
compiled per app.

- `net` under WASI: Go's HTTP client cannot dial there, so a `net` call
  fails at call time with the namespace's ordinary error result; the
  document still loads (call). The network becomes a host import later
  (ADR-001).
- `gooey-host` gains module arguments (today it passes only the program
  name), so the runner can hand the player the document path.

**Building it into the runner (call):** `build.rs` does not run Go. The
`rust` CI job builds `cmd/player` with Go first (the self-hosted runner
image has Go, as `ci.yml`'s `test` job relies on) and points the Rust
build at the result with `GOOEY_PLAYER_WASM`; a script in `hosts/rust`
does both for local builds. The wasm is not committed.

Consequence, stated plainly: today every `.gooey` in the repo pairs with
a `main.go` that supplies its view model and commands. Until
`<Gooey.Packages>` exists, the runner runs documents whose logic is only
markup plus the built-in namespaces. A document that needs its own code
waits for packages. The first slice therefore ships one or more
markup-only sample documents to prove the runner end to end.

### 4.2 Two modes of the player

- **Console mode:** the player renders with Gooey's own cell and pixel
  renderer to stdout and reads keys from stdin, exactly as `cmd/*` demos
  do under `gooey-host` today (measured 2026-12-21: 22 of 26 run).
- **Serve mode:** the player runs the headless semantic backend (the
  served-UI stack, #604–#616) and speaks `gooey.serve.v1` (`Open`, `Get`,
  `Act`) instead of drawing.

### 4.3 The host protocol is a WIT world

The runner and the player talk through one WIT world, `gooey:host`, as
the packages design and ADR-001 already require ("everything that touches
the host is a WIT import"). No hand-made ABI.

- **Imports (the host provides):** `gooey:host/process` (`run`, the
  terminal handoff of #647), and later `gooey:host/terminal` (size,
  resize), files, network, secrets, each granted by the runner.
- **Exports (the host calls):** `gooey:serve/session` with `open`, `get`
  and `act`, carrying the `gooey.serve.v1` messages. Every
  `ServeService` call is unary (`proto/gooey/serve/v1/serve.proto` on
  #611), so a plain function call fits: no streams. A renderer learns of
  changes by calling `get`; the runner calls it after each `act` and on a
  short timer, and pushes what comes back to the engine (call).
- The Web engine reaches the runner over Tauri IPC and the MAUI engine
  over a local `gooey.serve.v1` gRPC endpoint (tonic) bound to the child
  it started; the runner turns both into calls on the export.
- The runner's side is generated with wasmtime's `bindgen!`; the player's
  side with componentize-go (Bytecode Alliance), which builds a component
  from a Go module and a WIT world.

**Correction of #647:** `gooey_host.process_run` there is a hand-made
core-module import (pointers, NUL-separated strings, numeric codes),
built because the Go core is a plain WASI preview 1 module and a plain
module cannot use WIT. It is interim: it is replaced by
`gooey:host/process` when the player builds as a component.

**Measured 2026-12-21 on linux/arm64:** componentize-go v0.5.4 with
standard Go 1.27.5 (a patched Go is needed only for the component model's
async features, which this world does not use) builds a Go component
for a world with one custom import and one custom export. A Rust host on
wasmtime 52 with `bindgen!` and `wasmtime_wasi::p2` calls the export, the
Go side calls the host's import inside it, and typed results come back
both ways (`result<s32, string>`: exit codes 0 and 1, and a host error
for a missing program). So the WIT world works end to end with standard
Go; Gooey moves to Go 1.27 for it (owner: "we can upgrade go").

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
- **The runner carries one export for all of it**, `gooey:serve/session`
  (§4.3), whose messages are the `gooey.serve.v1` protobufs. A remote
  client reaches it through the runner with a per-run token, same-origin,
  JSON or protobuf over HTTP (the demo's guard), off by default.

### 4.5 Renderers

The Web and MAUI engines draw the semantic tree, so they show the served
role set only: no `Canvas`, no pixel graphics, no terminal-only
elements. They are the same renderers as the served-UI clients
(ScadBuddy's web and phone clients); the runner is one more host for
them, and the conformance suite (#616) is how both prove they draw the
same thing. Neither renderer exists yet; the runner's Web and MAUI
engines wait for them. Where they live is already decided by the
served-UI design (ScadBuddy `docs/superpowers/specs/2026-12-19-gooey-served-ui-design.md`
§5.5): `clients/web/gooey-react` (npm package, React 19) and
`clients/dotnet/Gooey.Maui` (NuGet package), both in Gooey, shipped as
GitHub Release assets. They are not built by this plan.

**Transport (call):** each renderer takes its transport as an interface
of the three calls (`open`, `get`, `act` with the `gooey.serve.v1`
message types). ScadBuddy's clients supply a network transport; the
runner's Web engine supplies one over Tauri IPC; `gooey-maui` supplies a
gRPC one to the runner's local endpoint. This is a requirement the runner
places on the renderers' work.

## 5. Grants: a double-clicked document is untrusted

A document opened by double-click came from anywhere. Following ADR-001
(host grants, packs ask, v0 whole-capability grants):

- default: the document's own directory, read-only, mapped to `/`;
  `COLUMNS`, `LINES`, `TERM`, and the terminal's colour variables
  (`COLORTERM` and the identity variables `term/color.go` reads, which
  hold no secrets; without them a 24-bit terminal draws in 256 colours,
  measured 2026-12-21); nothing else;
- no process launching, no network, no secrets by default;
- `gooey --allow-process app.gooey` (and later named environment
  profiles) from a shell is how a user grants more. The picker shows no
  grant controls in the first slice (call).

## 6. OS integration

- **Linux (first, call):** `gooey register` writes, for the current
  user, a shared-MIME-info type (`application/x-gooey`, glob `*.gooey`)
  under `~/.local/share/mime/packages/` and a `.desktop` entry under
  `~/.local/share/applications/` with `Exec=gooey --picker %f`, then runs
  `update-mime-database` and `update-desktop-database` and sets the
  default with `xdg-mime default`. `gooey unregister` undoes it. No
  installer and no root.
- **Console engine on Linux:** the first that exists of `$TERMINAL`,
  `x-terminal-emulator`, `gnome-terminal`, `konsole`, `xterm` (call), run
  with `gooey app.gooey`.
- **Windows and macOS:** later. Windows registers a ProgID for `.gooey`
  in the user's registry and launches Windows Terminal (`wt.exe`) or the
  console host for the console engine. macOS needs an `.app` bundle
  declaring a document type (UTI) and launches Terminal.app. Both are
  where the MAUI engine exists.

## 7. Goals, non-goals, anti-goals

- **Goals:** one executable to install; opening a document is the whole
  user story; the same document runs in every engine; the runner is the
  only holder of authority.
- **Non-goals now:** rendering terminal-only elements in Web or MAUI;
  per-app native builds; an installer; Windows and macOS packaging in the
  first slice; running the core inside the Web or MAUI engine (they stay
  renderers of a tree the runner serves).
- **Anti-goals:** a double-clicked document that can run programs or
  reach the network without the user granting it; a second UI model for
  the engines (they draw the served tree, nothing else); bundling
  Chromium (Tauri uses the system webview).

## 8. Approaches considered

- **(A) Core embedded as WASM in the runner** (chosen, owner "Yes"):
  one process; packages sandboxed; the runner carries serve for the Web
  and MAUI engines. Matches ADR-001.
- **(B) A native Go player as a child process serving `gooey.serve.v1`
  on a socket:** fastest to all three engines, but packages would run
  unsandboxed in native Go, against ADR-001, and it would be rebuilt when
  packages arrive. Rejected.
- **Electron for the Web engine:** replaced by Tauri (owner: "typescript
  via Tauri"): Rust like the runner, the system webview, no bundled
  Chromium.

## 9. Order of work

1. **The runner, console engine:** `gooey app.gooey` in a shell, the
   embedded player (a Go component exporting `wasi:cli/run`, §4.3) in
   console mode, `gooey:host/process` in WIT replacing #647's hand-made
   import, one markup-only sample document; standalone Linux and Windows
   builds. Built in #659 (plan
   `docs/plans/2026-12-21-gooey-runner-m1.md`).
2. **The mirror contract (§4.4):** the `gooey.serve.v1` additions (focus,
   hover, caret, selection, resolved style, bounds; key and pointer acts),
   semantics for every component that lacks them (`ColorPicker` first),
   conformance fixtures; after the served-UI stack merges.
3. **Views of the running app:** the player keeps drawing its console
   while it serves its tree; `gooey attach URL`, the console client of
   §4.4, as a runner subcommand; the remote endpoint with its token.
4. **Double-click on Linux:** `gooey register`, the picker in a webview,
   the console engine launching the system terminal. Built in #661
   (spec `docs/specs/2026-12-21-gooey-web-engine.md`, plan
   `docs/plans/2026-12-21-gooey-web-engine.md`), with the picker and the
   console launch on Windows and macOS too.
5. **The Web engine:** the Tauri window and the TypeScript renderer
   (#600, shared with the web client), a mirror per §4.4. Built in #661
   as an interim: a `wry` and `tao` window (no Tauri), and `hosts/web`
   drawing `gooey.view.v0`, a JSON mirror the player pushes through a
   `gooey:host` `view` import, until `gooey.serve.v1` gains the §4.4
   fields (step 2) and the runner converges on it.
6. **The MAUI desktop engine:** `gooey-maui` on Windows and macOS over
   the runner's local gRPC endpoint. Needs the MAUI renderer.
7. **Windows and macOS registration and packaging.** Registration built
   in #661: `gooey register` writes the current user's `HKEY_CURRENT_USER`
   keys on Windows and an ad hoc signed `~/Applications/Gooey.app` on
   macOS. Packaging is one standalone binary per system (Windows: MSVC,
   static CRT); there is no installer, and the macOS bundle is not
   notarized.

## 10. Left to the builder

- Crate layout under `hosts/rust` (runner binary beside the library).
- How the picker's webview page is built and bundled.
- Where the remembered engine choice is stored (the platform's config
  directory).
- The sample documents.
