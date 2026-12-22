# The runner's Web engine, picker and file registration: the surfaces

Status: design, 2026-12-21. It refines `docs/specs/2026-12-21-gooey-runner-design.md`
(PR #651) §2, §4.4, §6 and §9 steps 4, 5 and 7 for one milestone: a `.gooey`
document opens in a desktop window, a double-click shows the engine picker,
and `gooey register` makes the runner the handler for `.gooey` files on
Linux, Windows and macOS. This document fixes the surfaces between the parts, so
each part can be built and tested on its own.

## Decisions

- **Owner, 2026-12-21:** the next UI is "App in a desktop window" (the
  runner design's Web engine), plus "register file types on windows" and
  "mac registration also".
- **Owner, 2026-12-21: "Interim JSON, converge later".** The window draws a
  JSON mirror of the running app (`gooey.view.v0`, below), not
  `gooey.serve.v1`. `gooey.serve.v1` lacks focus, hover, caret, selection,
  resolved style, bounds and key and pointer input (runner design §4.4),
  and its backend (`serve.Open`) accepts only sealed role-set markup, which
  refuses `<x:Property>` and the handler namespaces a runner document uses.
  The runner moves to `gooey.serve.v1` when §9 step 2 adds the mirror
  fields to it.
- **Owner, 2026-12-21: "MSVC via cargo-xwin".** The Windows `gooey.exe` is
  built for `x86_64-pc-windows-msvc` with cargo-xwin and `+crt-static`.
  Only there does `webview2-com-sys` link `WebView2LoaderStatic.lib`; the
  GNU target imports `WebView2Loader.dll` (`webview2-com-sys` 0.38.2,
  `src/lib.rs` `link_webview2`; measured 2026-12-21: a `wry` 0.53 probe
  cross-built for `x86_64-pc-windows-gnu` imports `WebView2Loader.dll`).
- **Call:** the window and the picker use `wry` and `tao` (runner design
  §3), one webview for both, behind the `gooey` crate's `gui` feature (on
  by default). A `--no-default-features` build is console-only.
- **Call:** the renderer is TypeScript in `hosts/web`, with no framework,
  compiled to one HTML file that `gooey` embeds. It is not #600's
  `gooey-react`; the two meet when the runner moves to `gooey.serve.v1`.

## How it runs

```
gooey --engine web app.gooey
  main thread: tao event loop, the wry window, the page
  player thread: run_player(PLAYER, opts with view)   (gooey-host)
     the player: --view /app.gooey → the App on a sink stdout,
                 a view loop: publish(tree) and take-input()
```

The App runs exactly as in the console (layout, focus, bindings,
handlers), drawing its cells into a sink. A view loop in the player reads
the App's tree on the UI goroutine, publishes it when it changed, and
feeds the window's input into the App's one input stream through the
control plane (`control.Service` `SendKeys` and `SendPointer`, as
`spike/side-by-side` `cmd/sidebyside/main.go` does). The page draws the
tree; it holds none of the app's state.

## Surface 1: the WIT interface `gooey:host/view`

In `hosts/wit/world.wit`, beside `process`:

```wit
/// A view of the running app other than its own console: the Web
/// engine's window.
interface view {
  /// Whether a view is attached. The player runs its view loop only
  /// when it is.
  attached: func() -> bool;
  /// The app's tree, a `gooey.view.v0` tree message as JSON.
  publish: func(tree: string);
  /// The input events that arrived since the last call, each a
  /// `gooey.view.v0` input event as JSON. Never blocks; empty when
  /// nothing arrived.
  take-input: func() -> list<string>;
}

world player {
  import process;
  import view;
  export wasi:cli/run@0.2.12;
}
```

Every host links `view`. A console run answers `attached` with false,
ignores `publish` and returns no input.

## Surface 2: `gooey.view.v0` JSON

**Tree message** (player → host → page):

```json
{"v": 0, "rev": 7, "cols": 120, "rows": 40, "title": "hello.gooey", "root": {…node…}}
```

`rev` grows by one for each message the player publishes; the player
publishes only when the tree's JSON changed.

**Node**, every field but `role` and `bounds` omitted when empty:

| field | type | meaning |
|---|---|---|
| `id` | string | position path: `"r"`, then `"r/0"`, `"r/0/2"` … (index among children) |
| `name` | string | the element's `Name` in markup |
| `role` | string | `gooey.SemanticsOf(c).Role`; `""` folds into its children |
| `label` | string | semantics `Name` |
| `value` | any | semantics `Value` (string, number, bool); present whenever the component reports one, `""`, `false` and `0` included |
| `states` | object | `disabled`, `checked`, `selected`, `busy` (bool), `invalid` (string) |
| `hints` | object | semantics `Hints` |
| `focused`, `hovered` | bool | the App's focus manager |
| `bounds` | `{"x","y","w","h"}` | the element's cell rectangle in the App's layout |
| `caret` | int | a TextBox's caret, in runes; present on every field, 0 included |
| `selection` | `[lo, hi]` | a TextBox's selection, in runes |
| `style` | object | the resolved style: `fg`, `bg` (`"#rrggbb"`), `bold`, `dim`, `underline`, `reverse` |
| `children` | array | child nodes |

**Input events** (page → host → player), one JSON object each:

```json
{"keys": {"text": "abc"}}
{"keys": {"gestures": ["tab", "shift+tab", "enter", "ctrl+n"]}}
{"click": {"x": 12, "y": 3}}
{"close": {}}
```

`click` is a left press and release at a cell of the App's layout; the
page computes it from the node's `bounds` (the middle of the element, or
the same fraction along a bar, as `spike/side-by-side` `web.html`
`clickNode` does). `close` ends the App as its own quit does. An event the
player cannot parse is dropped and written to its stderr.

**Fixtures:** `hosts/web/fixtures/*.tree.json` are tree messages, and
`*.input.json` arrays of input events. The player's tests produce the
tree fixtures from the sample documents; the renderer's tests read them.

## Surface 3: page ↔ host

**Where the page comes from.** The page is served by `gooey-web`'s custom
protocol handler at `gooey://localhost/`, the embedded page HTML at `/` and
nothing else (every other path is 404; no file is ever read). On Windows
wry serves a custom protocol under `http://gooey.localhost/` (WebView2
takes no custom scheme there; `<scheme>.<host>` is wry's form). The host is
`localhost` because a `.localhost` name never leaves the machine (RFC 6761
reserves it for loopback) and browsers do not upgrade it to HTTPS;
`gooey.app` would sit under `.app`, a top-level domain browsers force onto
HTTPS (HSTS preload), so a request for it could miss the handler and go to
the real network.

**What the page may reach: nothing.** The host enforces it; the page's own
code is not trusted to (a double-clicked document is untrusted, runner
design §5, and its values reach the page):

- every page response carries
  `Content-Security-Policy: default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; frame-src 'none'; form-action 'none'; base-uri 'none'`;
- a navigation to any URL but the page's is refused; a new-window request
  is refused; a download is refused;
- an IPC message is accepted only from the page's origin;
- devtools are off in release builds.

**Host → page**, through `WebView::evaluate_script`, the JSON passed as a
string and parsed in the page, never spliced in as an object literal:

- `window.gooey.tree(JSON.parse("…"))`: a tree message (Surface 2);
- `window.gooey.picker(JSON.parse("…"))`: `{"file": "hello.gooey", "engines": ["console", "web"]}`;
- `window.gooey.error(JSON.parse("…"))`: `{"message": "…"}`, an error to
  show in place of the app (a player that failed before its first tree, or
  a console that could not start).

**Page → host**, `window.ipc.postMessage(json)`, one JSON object each: an
input event (Surface 2) from the window; `{"pick": {"engine": "web",
"always": true}}` or `{"cancel": {}}` from the picker. A message of any
other shape is ignored.

## Surface 4: the Rust APIs

**`gooey-host`** (`hosts/rust/gooey-host`):

```rust
/// A view of the running app: the host side of `gooey:host/view`.
pub trait View: Send + Sync {
    fn publish(&self, tree: String);
    fn take_input(&self) -> Vec<String>;
}
// PlayerOptions gains:
pub view: Option<Arc<dyn View>>,  // None: attached() is false
// terminal:
pub fn no_input() -> AsyncStdinStream;                      // never yields, never ends
pub fn no_output() -> Box<dyn StdoutStream + Sync>;         // a sink
```

A player driven by a view gets `no_input()` and `no_output()`: an
inherited stdin is at end of file from a desktop launch (which ends the
App) or takes a shell's keys, and a memory pipe fills with redraws.

**`gooey-web`** (crate `hosts/rust/gooey-web`, `wry` and `tao`). A process
has one GUI event loop (AppKit, GTK and tao each allow one), and macOS
hands a double-clicked document to an app bundle as an open-documents
event (tao `Event::Opened`), not in its arguments; so the picker and the
window run in one loop, entered once:

```rust
pub enum Engine { Console, Web }
pub struct Pick { pub engine: Engine, pub always: bool }
pub struct Gui {
    /// The page HTML (GOOEY_WEB_PAGE).
    pub page: &'static str,
    /// The document. None waits for the OS to hand one over (macOS).
    pub file: Option<PathBuf>,
    /// Some: show the picker with these engines first.
    pub picker: Option<Vec<Engine>>,
    /// Some: no picker; act as if this was picked once the file is known.
    /// Beats `picker`. With neither, the window opens at once.
    pub preset: Option<Pick>,
}
/// An error that is the user's to fix: no display, or no document within
/// five seconds (macOS). `gooey` maps it to exit 2.
pub struct Usage(pub String);   // Display + Error
pub fn run(
    gui: Gui,
    on_pick: impl FnMut(&Path, &Pick) -> Result<bool> + 'static,
    play: impl Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
) -> Result<i32>;
```

`Result` is `wasmtime::Result`, as in `gooey-host`; a `Usage` travels
inside it and is found with `downcast_ref`. What `run` does:

- With a picker: shows it; a pick calls `on_pick(file, &pick)` on the
  main thread. With a preset: calls `on_pick(file, &preset)` as soon as
  the file is known. `Ok(true)` turns the same window into the app window;
  `Ok(false)` ends the loop (the caller started a console), `run` returns
  0. A cancel, or closing the picker, returns 1.
- An `Err` from `on_pick` is shown with `window.gooey.error`; closing the
  window then returns that `Err`.
- The app window runs `play(file, view)` on its own thread with a `View`
  wired to the page. A `play` error before the first tree is shown with
  `window.gooey.error`, and closing the window returns 1. Otherwise `run`
  returns `play`'s exit code.
- Closing the app window sends `{"close": {}}` to the player and waits up
  to two seconds for `play` to return; past that `run` returns 0 and
  leaves the player's thread running. The caller must then end the
  process (return from `main` or `std::process::exit`), without joining
  or dropping anything that waits on the player.
- No display (Linux: `DISPLAY` and `WAYLAND_DISPLAY` unset or empty, or
  GTK cannot open one), or no document within five seconds when `file` is
  None: `Err(Usage(…))`, naming `--engine console` or `gooey FILE.gooey`.

**`gooey`** (the binary), the command line:

```
gooey [--engine console|web] [--allow-process] FILE.gooey
gooey --picker [FILE.gooey]      the file manager's command; no FILE
                                 waits for the OS's open event (macOS)
gooey --check FILE.gooey
gooey register | unregister      for the current user
gooey settings --forget          clears the remembered engine
gooey --version
```

- From a shell, the engine is `console` unless `--engine` says otherwise.
- On macOS, `gooey` started with no arguments from inside an app bundle
  (`…/X.app/Contents/MacOS/gooey`) is `gooey --picker` with no file: a
  bundle's executable gets no arguments from Finder. A `-psn_…` argument,
  which macOS can pass to a bundle's first launch, is ignored there.
- `--picker` with no file is macOS-only; elsewhere it is a usage error. If
  no document arrives within five seconds (the user opened `Gooey.app`
  itself), `gooey` exits 2 with a message naming `gooey FILE.gooey`.
- On Windows, `gooey` started by Explorer (`--picker`) owns a console it
  did not ask for; it releases it (`FreeConsole`) before the picker
  shows, unless the console is shared with a shell
  (`GetConsoleProcessList` names more than this process), and then sets
  its three standard handles to null (`SetStdHandle`), so a child it
  starts does not inherit handles to the freed console. From that point
  its errors reach the user only through the window.
- Every `--picker` path goes through `gooey_web::run`: the remembered
  engine, if there is one, as `preset` (with `always: false`, so it is not
  saved again); else the picker, whose `always` remembers the pick. A
  double-clicked document has no stderr anyone reads, so `run`'s window is
  where its errors show.
- `gooey` exits 2 for a `gooey_web::Usage`, 1 for any other error.
- The page HTML is embedded with `include_str!(env!("GOOEY_WEB_PAGE"))`,
  as the player is with `GOOEY_PLAYER_WASM`.

## Surface 5: registration and the remembered engine

**Linux** (runner design §6, for the current user, no root):

- `~/.local/share/mime/packages/gooey.xml`: type `application/x-gooey`,
  glob `*.gooey`, comment "Gooey document".
- `~/.local/share/applications/gooey.desktop`: `Type=Application`,
  `Name=Gooey`, `Exec=<absolute path of gooey> --picker %f`,
  `MimeType=application/x-gooey;`, `NoDisplay=true`.
- Then `update-mime-database ~/.local/share/mime`,
  `update-desktop-database ~/.local/share/applications` and
  `xdg-mime default gooey.desktop application/x-gooey`; a missing tool is
  reported and skipped, not fatal.
- `XDG_DATA_HOME` replaces `~/.local/share` when it is set.

**Windows** (`HKEY_CURRENT_USER`, no admin):

- `Software\Classes\.gooey` default value `Gooey.Document`.
- `Software\Classes\Gooey.Document` default value `Gooey document`;
  `\DefaultIcon` = `"<gooey.exe>",0`;
  `\shell\open\command` = `"<gooey.exe>" --picker "%1"`.
- Then `SHChangeNotify(SHCNE_ASSOCCHANGED, SHCNF_IDLIST, null, null)`.
- `unregister` deletes the two keys it wrote and only those.

**macOS** (for the current user, no admin):

- `gooey register` writes the app bundle `~/Applications/Gooey.app`:
  `Contents/MacOS/gooey`, a copy of the running executable, and
  `Contents/Info.plist` with `CFBundleIdentifier` `io.wonderforge.gooey`,
  `CFBundleExecutable` `gooey`, `CFBundleName` `Gooey`,
  `CFBundlePackageType` `APPL`, `LSMinimumSystemVersion` `11.0`; an
  exported type (`UTExportedTypeDeclarations`) with identifier
  `io.wonderforge.gooey.document`, description "Gooey document",
  conforming to `public.xml`, tag `public.filename-extension` `gooey`;
  and a document type (`CFBundleDocumentTypes`) for that identifier,
  role `Viewer`, `LSHandlerRank` `Owner`.
- Then `lsregister -f ~/Applications/Gooey.app` (LaunchServices'
  `lsregister`, under `CoreServices.framework`) and
  `LSSetDefaultRoleHandlerForContentType("io.wonderforge.gooey.document",
  kLSRolesAll, "io.wonderforge.gooey")`.
- `unregister` runs `lsregister -u` on the bundle and removes the bundle.
- The bundle is not signed or notarized: a downloaded `gooey` needs its
  quarantine attribute removed before it runs; one built or copied on
  the machine does not.

**The remembered engine:** one line, `console` or `web`, in
`<config dir>/gooey/engine`: `$XDG_CONFIG_HOME` or `~/.config` on Linux,
`%APPDATA%` on Windows, `~/Library/Application Support` on macOS.

## Surface 6: the console engine from a double-click

The picker's Console starts a terminal that runs `<gooey> <file>`: the
same executable and the document, both absolute paths. When that run exits
non-zero, the terminal stays open, shows the exit code and waits for Enter,
so the error can be read; a zero exit closes it. The two paths are always
passed as separate arguments, never spliced into script text:

- **Linux:** the first that exists of `$TERMINAL`, `x-terminal-emulator`,
  `gnome-terminal`, `ptyxis`, `kgx`, `konsole`, `xterm`, with
  `<flag> sh -c '<hold>' <gooey> <file>`, where `<hold>` is
  `"$0" "$1"; c=$?; [ $c -eq 0 ] || { printf '\ngooey exited with code %s. Press Enter to close.\n' "$c"; read _; }; exit $c`
  and `<flag>` follows the terminal's name: `--` for `gnome-terminal`,
  `ptyxis` and `kgx`; `-x` for `xfce4-terminal`, `mate-terminal` and
  `tilix` (their `-e` takes one shell-parsed string); `-e` otherwise.
- **Windows:** `cmd /v:on /c "<hold>"` with the paths in the environment
  variables `GOOEY_EXE` and `GOOEY_FILE`, where `<hold>` is
  `"%GOOEY_EXE%" "%GOOEY_FILE%" || (echo gooey exited with code !errorlevel!. & pause)`
  (cmd expands `%VAR%` inside quotes, and an expanded value is not
  expanded again, so a path cannot inject a command), passed with
  `CommandExt::raw_arg`; under `wt.exe -- …` when `wt.exe` is on `PATH`
  (with `;` escaped as `\;` for wt), else with `CREATE_NEW_CONSOLE`.
- **macOS:** a script `$TMPDIR/gooey-<random>.command`, created new with
  mode 0700: `#!/bin/sh`, `rm -- "$0"`, then the Linux `<hold>` body with
  the two paths single-quoted, opened with `open -a Terminal`. Terminal
  runs a `.command` file without the Automation permission that scripting
  it would need.

## Surface 7: builds

| artifact | target | features | built with |
|---|---|---|---|
| `gooey-windows-x64` | `x86_64-pc-windows-msvc` | `gui` | `cargo xwin`, `+crt-static` |
| `gooey-linux-x64` | `x86_64-unknown-linux-gnu` | `gui` | `cargo`, in a container with `libwebkit2gtk-4.1-dev` |
| `gooey-linux-x64-console` | `x86_64-unknown-linux-musl` | none | `cargo zigbuild`, `+crt-static` |
| `gooey-macos-arm64` | `aarch64-apple-darwin` | `gui` | `cargo` on a GitHub-hosted `macos-latest` runner |

The `gooey-web` tests that open a window run on every pull request in the
Linux desktop job, under a virtual X server (`xvfb-run`), each with its own
timeout; the window's logic is also tested without a display. The Linux
desktop build links WebKitGTK and GTK dynamically (runner design
§3); the console-only build is the static one. A macOS binary links only
the system's frameworks and `libSystem`, which every macOS has. The
self-hosted pools have no Mac, so the macOS artifact is the one job on a
hosted runner (free for a public repository). `hosts/web/build.sh` writes
`hosts/web/dist/page.html`, which `GOOEY_WEB_PAGE` names.

## Left to the builders

- How the view loop paces its reads (a tick, or after each frame).
- The page's look: built with care, readable in light and dark, the app's
  resolved style applied on top.
- Window size and resize (`COLUMNS` and `LINES` are fixed per run in v0:
  120 × 40).
