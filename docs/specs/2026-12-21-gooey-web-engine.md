# The runner's Web engine, picker and file registration: the surfaces

Status: design, 2026-12-21. It refines `docs/specs/2026-12-21-gooey-runner-design.md`
(PR #651) §2, §4.3, §4.4, §4.5, §6 and §9 steps 4, 5 and 7 for one milestone: a `.gooey`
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
  So `hosts/web` is the interim renderer for `gooey.view.v0`, and the
  pushed `view` import (Surface 1) replaces the runner design §4.3's pulled
  `gooey:serve/session` export, until `gooey.serve.v1` gains the mirror
  fields (§9 step 2). Then the runner converges on `gooey.serve.v1` and on
  `clients/web/gooey-react` (§4.5).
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
  compiled to one HTML file that `gooey` embeds.
- **Call: no `wt.exe`** (this refines runner design §6). The console engine
  on Windows always opens a new console (Surface 6). A tab that `wt.exe`
  opens can start in Windows Terminal's running process or reload the
  environment from the registry, so the variables that carry the paths may
  not arrive (unmeasured); a new console gets them, and Windows 11 still
  hands it to Windows Terminal when that is the default terminal.
- **Call: the Windows console flash is accepted.** `gooey.exe` is a
  console-subsystem program, so Explorer's launch shows a console, which
  `FreeConsole` (Surface 4) closes; with Windows Terminal as the default
  terminal, a Terminal window can flash.

## How it runs

```
gooey --engine web app.gooey
  main thread: tao event loop, the wry window, the page
  player thread: run_player(PLAYER, opts with view)   (gooey-host)
     the player: --view /app.gooey → the App on a sink stdout, 120 × 40,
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

**The player in view mode.** Its arguments are `[_, "--view", "/<name>"]`,
`<name>` the document's base name in the preopened directory, as a console
run's `/<name>`. With `attached()` false it is a console run of that
document. It exits 0 after a `close` event or the App's own quit, and 1,
with the reason on stderr, when the document fails to load. Its
environment is fixed (Surface 4).

## Surface 2: `gooey.view.v0` JSON

**Tree message** (player → host → page):

```json
{"v": 0, "rev": 7, "cols": 120, "rows": 40, "title": "hello.gooey", "root": {…node…}, "screen": {…screen…}}
```

`rev` is 1 on the first message and grows by one for each message the
player publishes; the player publishes only when the tree's JSON changed.
`cols` and `rows` are the App's grid: 120 and 40 (the `COLUMNS` and
`LINES` of Surface 4) until the page asks for its window's size. `title` is
the document's base name.

**Screen** (added 2026-12-23): what the App drew, and what the page shows.
The first page drew the tree itself, each role in a desktop look of its own,
and so had no layers, clipping, menus, tab strip or picker: a document looked
right in a terminal and wrong in the window. The tree stays, for a screen
reader and the pointer's shape.

| field | type | meaning |
|---|---|---|
| `styles` | array | the styles below (`style`); 0 is the default |
| `rows` | array | one per row, each an array of spans `{"x","w","t","s"}`: the text `t` from column `x`, `w` columns wide, in style `s` (0 omitted) |
| `images` | array | `{"bounds", "src"}`: a PNG `data:` URL over those cells, in paint order |

A span holds one style, and only glyphs a monospaced font draws in one
column; any other glyph is a span of its own, and equal block characters
side by side are one. Blanks that show nothing are left out. An unset color
is the terminal's: light gray on near black, in either color scheme.

**Desktop rendering** (added 2026-12-23): a document whose root says
`Render="desktop"`, or a run with `--render desktop`, has `"render":
"desktop"` in its messages, after `title`; any other message is as it was.
The page then shows the same cells with three changes. The rows are taller.
Text is in the desktop's font, each word group starting at its own column.
And over the cells of a `button`, `check`, `choice`, `field`, `progress` or
`group` it draws that control, at the element's `bounds`.

The page draws a control only where the cells there are what that element
draws (a button's `[ label ]`, a frame's four corners), and otherwise leaves
the cells: they are always right, and the control is a picture of them. So a
control the page does not know shows as it does without this. Two fields are
sent only with it:

- `covered`, true on one of those elements where something drawn later (a
  menu, a toast, a later sibling on the same cells) lies over part of it, or
  part of it is outside what holds it. The page leaves it as cells.
- `hints.prompt` on a `field`: the width in cells of the prompt before its
  text, when it has one. The page draws the box after it.

**The switch** (added 2026-12-24,
[#762](https://github.com/WonderForgeLabs/gooey/issues/762)): once a page
has shown a `button`, `check`, `choice`, `field` or `progress`, the window
has a bar at its lower edge with a "Native controls" switch, and F9 presses
it. No document can have bound that key: Gooey has no name for a function
key. The bar is the window's and not the document's, so every document with
controls has it with no change to its file, and it takes its height from the
app's rows, never lying over them. A press sends a `render` event; the
player answers with the same App's tree in the other look, so what was
typed, ticked and focused stays. It lasts for the run: the next one opens as
the document or `--render` says.

Input does not change: a click is still at a cell. The `.row` spans keep
their text and columns, transparent where a control is drawn, so a test
reads the page as it does without this.

**Node**, every field but `role` and `bounds` omitted when empty:

| field | type | meaning |
|---|---|---|
| `id` | string | position path: `"r"`, then `"r/0"`, `"r/0/2"` … (index among children) |
| `name` | string | the element's `Name` in markup |
| `role` | string | `gooey.SemanticsOf(c).Role`; `""` folds into its children |
| `label` | string | semantics `Name` |
| `value` | any | semantics `Value` (string, number, bool); present whenever the component reports one, `""`, `false` and `0` included; absent for NaN and the infinities, which JSON cannot hold; masked on a password field (below) |
| `states` | object | `disabled`, `checked`, `selected`, `busy` (bool), `invalid` (string) |
| `hints` | object | semantics `Hints`; on a `choice`, also `spans` (below) |
| `focused`, `hovered` | bool | the App's focus manager |
| `bounds` | `{"x","y","w","h"}` | the element's cell rectangle in the App's layout |
| `caret` | int | a TextBox's caret, in runes; present on every field, 0 included |
| `selection` | `[lo, hi]` | a TextBox's selection, in runes |
| `style` | object | the resolved style: `fg`, `bg` (`"#rrggbb"`, or `"#rrggbbaa"`), `bold`, `dim`, `underline`, `reverse` |
| `children` | array | child nodes |

**A choice's option spans.** A `choice` node's `hints.spans` is
`[[x, w], …]`, one pair per option in `hints.options` order: where the App
draws that option, `x` a column of the App's layout (as `bounds.x` is) and
`w` its width in cells. The player computes them from the App's drawing.
The page clicks option `i` at `{"x": x + ⌊w/2⌋, "y": bounds.y +
⌊bounds.h/2⌋}` and never derives a position from the option text.

**A password field's value.** A `field` whose `hints.kind` is `"password"`
carries `value` with each rune replaced by `•` (U+2022), so the clear text
is never in the tree; `caret` and `selection` are unchanged (they count
runes, and the mask has as many). `screen` is what the component drew, cell
for cell, and nothing masks it: a component that reports `"password"` must
paint bullets itself, on every frame, as it must for a terminal. With both,
the clear text never leaves the player. No component reports that kind on
2026-12-21 (`components/textbox.go` `TextBox.Semantics` reports `"text"`);
the rule binds the first one that does.

**Input events** (page → host → player), one JSON object each:

```json
{"keys": {"text": "abc"}}
{"keys": {"gestures": ["tab", "shift+tab", "enter", "ctrl+n"]}}
{"click": {"x": 12, "y": 3}}
{"mouse": {"kind": "press", "x": 12, "y": 3, "button": "left", "shift": true}}
{"resize": {"cols": 118, "rows": 38}}
{"paste": {"text": "two\nlines"}}
{"render": "desktop"}
{"close": {}}
```

- `keys` carries `text`, `gestures` or both; with both, `text` is applied
  first, then the gestures in order, as `control.Service.SendKeys` does. A
  printable character the user types is sent as `text`; a named or
  modified key as a gesture, in `input.ParseGesture`'s syntax: the
  modifiers `ctrl+`, `alt+` and `shift+`, and the key names of
  `input/key.go` `keyNames`.
  A letter with ctrl and shift is `ctrl+shift+a`: `input.ParseGesture`
  reads it as `ctrl+a`, since a terminal sends one byte for both, but it is
  not the quit key as `ctrl+c` is. On a layout of another script, ctrl with a
  letter is the Latin letter of that key (`ctrl+c` for `ctrl+с`), which is
  all `input.ParseGesture` takes.
- What an input method commits is `text` too, sent once, at the end of its
  composition (added 2026-12-26,
  [#677](https://github.com/WonderForgeLabs/gooey/issues/677)). The keys it
  takes meanwhile are not sent: an event with `isComposing`, or with
  `keyCode` 229, the only sign of it on the keydown WebKit sends after
  `compositionend`. The App does not know of text that is still being
  composed; the page shows it at the caret.
- `paste` carries the clipboard's plain text. The player hands it to the
  App as one `input.PasteOf(input.PasteEvent{Text: …})`, exactly what a
  terminal's bracketed paste delivers: it reaches only the focused
  component's paste handling (a single-line field keeps one line), never
  key bindings, so a pasted newline or tab is not an Enter or a Tab.
- `click` is a left press and release at a cell of the App's layout; the
  page computes it from the node's `bounds` (the middle of the element, or
  the same fraction along a bar, as `spike/side-by-side` `web.html`
  `clickNode` does; a choice's option from `hints.spans`).
- `mouse` is what a terminal reports: `kind` is `press`, `release`, `move`,
  `wheelup` or `wheeldown`, `button` `left`, `middle` or `right` (omitted for
  none), with `ctrl`, `alt` and `shift`. The page sends a move once per cell.
  When 32 events or more wait for the player, the host keeps only the last
  of consecutive moves with the same button and modifiers; it drops nothing
  else.
- `resize` is the App's new size, what fits in the window.
- `render` is how the page is to be drawn from now on, `"cells"` or
  `"desktop"`. It is for the view loop and not the App, which only has its
  pictures drawn again for the height of the other look's cells.
- `ctrl+c` ends the App when nothing in it takes the key, as in a terminal.
  The page also puts a focused field's selection on the clipboard with it,
  and leaves the key to the browser when text in the page is selected.
- `close` ends the App as its own quit does. It comes only from the host
  (Surface 4, closing the window); the host drops a `close` the page posts.
- An event the player cannot parse is dropped and written to its stderr.

**Where an input method composes.** Browsers let one compose only in an
element that can be edited, and show its candidates at that element's caret.
The page has one such element, over the cell of the field's caret as the App
drew it. It has the browser's focus while the App's focus is a `field`,
except a password's, and gives it up while the mouse is down and while text
in the page is selected. On any other element the page's letter keys are
shortcuts, so nothing is composed there.

**Known gaps** ([#677](https://github.com/WonderForgeLabs/gooey/issues/677)):

- On macOS, Option with a key is text, the character it makes there, so an
  `alt+` gesture of a letter or digit cannot be pressed on a layout that
  makes one (Option+X is `≈`). Terminals differ here: the usual default is
  text, with a setting that makes one or both Option keys alt, and gooey has
  no such setting yet.
- A component that takes text but whose role is not `field` gets the keys
  and no input method.
- Measured on no system's input method yet; the tests send the events
  Chromium and WebKit are known to send. On macOS a letter held in a field
  can open the accent menu, whose choice would come after the letter and not
  replace it (unmeasured).
- An Enter that ends a composition only ends it. A Korean input method
  composes every syllable, so a line that ends in one takes a second Enter
  (unmeasured).

**Fixtures:** `hosts/web/fixtures/*.tree.json` are tree messages, and
`*.input.json` arrays of input events. The player's tests produce the
tree fixtures from the sample documents; the renderer's tests read them.

## Surface 3: page ↔ host

**Where the page comes from.** The page's URL is `gooey://localhost/`, and
on Windows `http://gooey.localhost/`: wry 0.58 serves a custom protocol
there as `http://<scheme>.<host>/` and hands the handler the request with
its URI turned back into `gooey://localhost/` (`wry`
`src/custom_protocol_workaround.rs` `apply_uri_work_around`). The
navigation and IPC handlers see the `http://gooey.localhost/` form. The
protocol handler serves the embedded page HTML at `/` only for the
authority `localhost`, and answers 404 for every other path or authority
(on Windows wry's filter is `http://gooey.*`, so `http://gooey.example.com/`
reaches the handler too); no file is ever read. The host is `localhost`
because a `.localhost` name never leaves the machine (RFC 6761 reserves it
for loopback) and browsers do not upgrade it to HTTPS; `gooey.app` would
sit under `.app`, a top-level domain browsers force onto HTTPS (HSTS
preload), so a request for it could miss the handler and go to the real
network.

**What the page may reach: nothing.** The host enforces it; the page's own
code is not trusted to (a double-clicked document is untrusted, runner
design §5, and its values reach the page):

- every response from the protocol handler carries the header
  `Content-Security-Policy: default-src 'none'; script-src 'sha256-<base64>'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; frame-src 'none'; form-action 'none'; base-uri 'none'`,
  the hash that of the page's inlined script. That header is the guarantee.
  `gooey`'s `build.rs` computes the hash from the page it embeds
  (`gooey/src/page_scripts.rs`; a page with several scripts gets a hash for
  each) and stops the build when the page's own copy, below, does not name
  the same. (Until 2026-12-26 the header said `'unsafe-inline'`;
  [#676](https://github.com/WonderForgeLabs/gooey/issues/676).)
- The page carries a second copy, a `<meta http-equiv="Content-Security-Policy">`
  that is the first element in `<head>` (`hosts/web/build.sh` writes it, with
  its own computation of the hash): the same policy. So the policy holds
  even where a WebKit does not enforce a header on a custom-scheme document
  (unmeasured but on WebKitGTK, which does: the desktop tests' own pages
  have no copy).
- By either, no inline event handler and no inserted script runs. Scripts
  the host runs with `evaluate_script` are not blocked by `script-src`; what
  they fetch is still bound by the policy.
- A navigation is allowed only when its URL's scheme and authority are
  exactly the page's (`gooey` and `localhost`; on Windows `http` and
  `gooey.localhost`); every other is refused. A new-window request is
  refused (`NewWindowResponse::Deny`; with no handler WebView2 opens its own
  window). A download is refused (a download-started handler that returns
  false; wry's default allows it).
- An IPC message is accepted only when its request URI's scheme and
  authority are exactly the page's. On GTK that URI is the main frame's
  current URI, not the sender's; the check holds there only because
  navigation is locked and the policy refuses frames.
- Devtools are on only in debug builds (`with_devtools(cfg!(debug_assertions))`).
- Every webview is incognito (`with_incognito(true)`). On Windows the
  `WebContext` data directory is `%LOCALAPPDATA%\gooey\WebView2`
  (`dirs::data_local_dir()`); without one, WebView2 writes
  `<exe dir>\gooey.exe.WebView2`, which fails in a read-only folder and
  clutters the folder `gooey.exe` was downloaded to.

**When the host calls the page.** The page defines `window.gooey.tree`,
`picker` and `error` while its script runs, before the load event. The
host calls them only after `PageLoadEvent::Finished`. After every load (a
reload too) it sends the current state again: the picker request, the
newest tree, or the error.

**Host → page**, through `WebView::evaluate_script`, as
`window.gooey.<function>(JSON.parse(<literal>))`, where `<literal>` is
`serde_json::to_string` of the message's JSON text: the JSON is passed as a
string and parsed in the page, never spliced in as an object literal. The
host drops a published tree that does not parse as JSON.

- `window.gooey.tree(…)`: a tree message (Surface 2);
- `window.gooey.picker(…)`: `{"file": "hello.gooey", "engines": ["console", "web"]}`;
  `file` is the document's base name, `engines` the offered engines in
  order, never empty;
- `window.gooey.ask(…)` (added 2026-12-24): `{"file": "hello.gooey",
  "lines": ["read the files in /docs"]}`, what the document wants of this
  computer, for the person to answer before it runs
  (`docs/specs/2026-12-24-gooey-pack-grants.md` §5). The page shows the
  lines as text;
- `window.gooey.error(…)`: `{"message": "…"}`, an error to show in place of
  the app or the picker. `message` is plain text, and the page shows it as
  text, never as HTML.

**The page's states.** Before the first `tree` or `picker`, the page shows
a neutral "Loading…". `tree` draws the app, `picker` the picker, and
`error` replaces either. After `error` the page posts no input event and no
pick; only closing the window ends it.

**Page → host**, `window.ipc.postMessage(json)`, one JSON object each: an
input event (Surface 2) from the window; `{"pick": {"engine": "web",
"always": true}}` or `{"cancel": {}}` from the picker; `{"allow": {}}` or
`{"cancel": {}}` from the question. The host ignores a
message of any other shape, a message that does not fit the stage (input
while the picker shows, a pick or cancel while the app runs, anything after
an error), and a pick of an engine the picker did not offer.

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
pub fn stderr_with_tail(limit: usize) -> (Box<dyn StdoutStream + Sync>, Tail);
#[derive(Clone)] pub struct Tail { … }                       // a clone reads the same bytes
impl Tail { pub fn contents(&self) -> Vec<u8>; }             // the last `limit` bytes, oldest first
```

`stderr_with_tail` is a stderr for a player whose errors the user reads
in a window: every write goes to this process's stderr, its controls
escaped as it arrives, the line feed kept
(`gooey_host::escape::Lines`: every other C0 control, DEL and invalid
byte is `\xNN`, a C1 control `\u00NN`;
[#674](https://github.com/WonderForgeLabs/gooey/issues/674)),
and the last `limit` bytes are kept. `Tail::contents` returns the raw
bytes; a caller that shows them decodes them lossily.

A player driven by a view gets `no_input()` and `no_output()`: an
inherited stdin is at end of file from a desktop launch (which ends the
App) or takes a shell's keys, and a memory pipe fills with redraws. Its
arguments are Surface 1's, and its environment is exactly `COLUMNS=120`,
`LINES=40`, `TERM=xterm-256color` and `COLORTERM=truecolor`: none of the
caller's variables pass, so a run from a shell and a double-click draw
alike.

**`gooey-web`** (crate `hosts/rust/gooey-web`, `wry` and `tao`). A process
has one GUI event loop (AppKit, GTK and tao each allow one), and macOS
hands a double-clicked document to an app bundle as an open-documents
event (tao `Event::Opened`), not in its arguments; so the picker and the
window run in one loop, entered once:

```rust
pub enum Engine { Console, Web }
pub struct Pick { pub engine: Engine, pub always: bool }
/// The page, and what of it may run.
pub struct Page {
    /// Its HTML.
    pub html: &'static str,
    /// The `script-src` sources of the policy it is served with (Surface 3).
    pub script_src: &'static str,
}
pub struct Gui {
    /// The page (GOOEY_WEB_PAGE).
    pub page: Page,
    /// The document, an absolute path. None waits for the OS to hand one
    /// over (macOS only).
    pub file: Option<PathBuf>,
    /// Some: show the picker with these engines (never empty) first.
    pub picker: Option<Vec<Engine>>,
    /// Some: no picker; act as if this was picked once the file is known.
    /// Beats `picker`. With neither, the app window opens at once.
    pub preset: Option<Pick>,
}
/// An error that is the user's to fix: no display, or no document within
/// five seconds (macOS). `gooey` maps it to exit 2.
pub struct Usage(pub String);   // Display + Error
pub struct Ask {
    pub file: String,
    pub lines: Vec<String>,
    pub allow: Box<dyn FnOnce() + Send>,
}
pub fn run(
    gui: Gui,
    on_pick: impl FnMut(&Path, &Pick) -> Result<bool> + 'static,
    // What the document wants, asked before `play`, on a thread of its own
    // (docs/specs/2026-12-24-gooey-pack-grants.md §5).
    ask: impl Fn(&Path) -> Result<Option<Ask>> + Send + 'static,
    play: impl Fn(&Path, Arc<dyn View>) -> Result<i32> + Send + Sync + 'static,
) -> Result<i32>;
```

`Result` is `wasmtime::Result`, as in `gooey-host`; a `Usage` travels
inside it and is found with `downcast_ref`. What `run` does, in the order
a run meets it:

- **Before anything shows.** `file: None` off macOS, or an empty
  `picker`, is an `Err` at once. No display is `Err(Usage(…))` naming
  `--engine console`: on Linux, `DISPLAY` and `WAYLAND_DISPLAY` unset or
  empty, or GTK cannot open one. tao 0.38 has no fallible GTK start (it
  panics, "Failed to initialize gtk backend!"), so `run` catches that panic,
  swapping the panic hook for the call; that is safe only before any other
  thread runs, so `run` does it first.
- **The window.** There is one window. It opens when the first stage that
  shows something starts, and later stages reuse it.
- **Other documents (macOS).** Every document of every `Event::Opened`
  that is not this run's own document starts `current_exe() --picker
  <file>` as a new process, in every stage, the no-document error
  included, and this run carries on. With `file: None`, the first document
  of the first `Opened` is the run's own.
- **Waiting for the document** (`file: None`, macOS). No document within
  five seconds: the window shows `window.gooey.error` with "Open a .gooey
  file to run it, or run `gooey FILE.gooey` from a terminal.", and closing
  it returns `Err(Usage(…))` with that message.
- **The picker** (`picker` Some, no `preset`). A pick of an offered engine
  calls `on_pick(file, &pick)` on the main thread. A cancel, or closing the
  picker, returns `Ok(1)`.
- **A preset.** `run` calls `on_pick(file, &preset)` as soon as the file
  is known. No window shows unless `on_pick` returns `Ok(true)` or `Err`,
  or the wait for the document runs out.
- **What `on_pick` returns.** `Ok(true)` turns the window into the app
  window. `Ok(false)` ends the loop (the caller started a console), and
  `run` returns `Ok(0)`. An `Err` is shown with `window.gooey.error`, and
  closing the window then returns that `Err`.
- **The app.** The app window runs `play(file, view)` on its own thread
  with a `View` wired to the page. `play` returns `Ok(code)` only for a run
  that ended normally (`gooey`'s `play`, below, makes a non-zero player
  exit an `Err`). Every `Err` from `play` is shown with
  `window.gooey.error`, whenever it comes, before the first tree or after
  it; closing the window then returns `Ok(1)`. An `Ok(code)` while the
  window is open (the App quit) closes the window, and `run` returns
  `Ok(code)`.
- **Closing the app window** sends `{"close": {}}` to the player and waits
  up to two seconds for `play` to return: `Ok(code)` returns `Ok(code)`,
  an `Err` returns `Ok(1)`. Past the two seconds `run` returns `Ok(0)` and
  leaves the player's thread running.
- **Ending the process after `run`.** After any `run` that may have opened
  a window, the caller flushes its own stdout and stderr and ends the
  process without running exit handlers: `libc::_exit(code)` on Linux and
  macOS, `TerminateProcess(GetCurrentProcess(), code)` on Windows. Returning
  from `main` or `std::process::exit` is not enough: libc `exit()` runs the
  native libraries' exit handlers, and one joins threads that a stopped loop
  leaves behind (measured 2026-12-22 in Docker, WebKitGTK 2.54.5 and Mesa
  25.0.7: Mesa's u_queue handler `pthread_join`s its cache-queue threads
  inside `exit()`; 2 of about 110 runs of a busy close hung there), and the
  player's thread may still be running past the two-second wait. A desktop
  test ends its process the same way after its assertions.
- **Deadlines.** The GTK loop ignores `ControlFlow::WaitUntil`, so each
  deadline (the five seconds, the two seconds) has its own timer thread
  that wakes the loop through an `EventLoopProxy`.
- **Output.** `run` writes no `play` error to stderr; it shows it. `gooey`
  prints only an `Err` that `run` returns.

**`gooey`** (the binary), the command line:

```
gooey [--engine console|web] [--allow-process] FILE.gooey
gooey --render cells|desktop FILE.gooey
                                 in a window, drawn so
gooey --picker [FILE.gooey]      the file manager's command; no FILE
                                 waits for the OS's open event (macOS)
gooey --check FILE.gooey
gooey register | unregister      for the current user
gooey settings --forget          clears the remembered engine
gooey settings --forget-access   clears what pages were allowed on the screen
gooey --version
```

- From a shell, the engine is `console` unless `--engine` says otherwise.
- `--render` (added 2026-12-23) is used in place of the document's own
  `<Gooey Render="…">`. It is for a window, so with no `--engine` it means
  `--engine web`, and with `--engine console`, `--check` or `--picker` it is
  a usage error. The player gets it as `--view --render=…`.
- `--allow-process` applies to the console engine only; with
  `--engine web` it is a usage error (exit 2). Every window run has no
  processes, a read-only `/` and no network.
- On macOS, `gooey` started with no arguments from inside an app bundle
  (`…/X.app/Contents/MacOS/gooey`) is `gooey --picker` with no file: a
  bundle's executable gets no arguments from Finder. A `-psn_…` argument,
  which macOS can pass to a bundle's first launch, is ignored there.
- `--picker` with no file is macOS-only; elsewhere it is a usage error.
  When no document arrives, `run`'s window says so (above), and `gooey`
  exits 2 once it is closed.
- On Windows, `gooey` started by Explorer (`--picker`) owns a console it
  did not ask for; it releases it (`FreeConsole`) before it calls `run`,
  unless the console is shared with a shell
  (`GetConsoleProcessList` names more than this process), and then sets
  its three standard handles to null (`SetStdHandle`), before it builds
  any `Command`. A child then gets no explicit `Stdio`: with all three
  handles null, std sets no `STARTF_USESTDHANDLES`, so a child started with
  `CREATE_NEW_CONSOLE` gets its new console's handles (an explicit
  `Stdio::null()` would give it `NUL`). Writes to a null standard handle go
  nowhere. From that point `gooey` shows each error `gooey` itself prints,
  an `Err` that `run` returns among them, with `MessageBoxW`
  (`MB_OK | MB_ICONERROR`, caption `Gooey`); the player's forwarded stderr
  goes to the null handle.
- Every `--picker` path goes through `gooey_web::run`: the remembered
  engine, if there is one, as `preset` (with `always: false`, so it is not
  saved again); else the picker, whose `always` remembers the pick. A
  double-clicked document has no stderr anyone reads, so `run`'s window is
  where its errors show.
- `gooey` makes `Gui.file` absolute without touching the file system
  (`std::path::absolute`). A document that cannot be opened is an `Err`
  from `play` or `on_pick`, shown in the window.
- `gooey`'s `play` runs the player in view mode (Surface 1, with the
  environment above, `processes: None`) with
  `terminal::stderr_with_tail(16 * 1024)` as its stderr: the player's
  stderr goes to `gooey`'s as it arrives, and a non-zero exit is an `Err`
  whose message is the tail, decoded lossily.
- `gooey` exits 2 for a `gooey_web::Usage` and for a mistake on its own
  command line, and 1 for any other error.
- The page HTML is embedded with `include_str!(env!("GOOEY_WEB_PAGE"))`,
  as the player is with `GOOEY_PLAYER_WASM`; the hash of its script is
  `env!("GOOEY_WEB_SCRIPT_SRC")`, which `build.rs` sets.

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
- `unregister` deletes the `Software\Classes\Gooey.Document` tree. It
  clears `.gooey`'s default value only when that value is `Gooey.Document`,
  and deletes the `.gooey` key only when it is then empty (no value, no
  subkey: another app's `OpenWithProgids` can live there). Then
  `SHChangeNotify` as above.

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
- Then it signs the bundle ad hoc, `codesign --force --sign - ~/Applications/Gooey.app`,
  so one signature covers the copied executable and the `Info.plist`; a
  failure is an error.
- Then `lsregister -f ~/Applications/Gooey.app` (LaunchServices'
  `lsregister`, under `CoreServices.framework`) and
  `LSSetDefaultRoleHandlerForContentType("io.wonderforge.gooey.document",
  kLSRolesAll, "io.wonderforge.gooey")`.
- `unregister` runs `lsregister -u` on the bundle and removes the bundle.
- The bundle is not notarized: a downloaded `gooey` needs its quarantine
  attribute removed before it runs, and `std::fs::copy` may carry that
  attribute to the bundle's copy (unmeasured; the hand-run on a Mac checks
  it); one built on the machine has none.

**The remembered engine:** one line, `console` or `web`, in
`<config dir>/gooey/engine`: `$XDG_CONFIG_HOME` or `~/.config` on Linux,
`%APPDATA%` on Windows, `~/Library/Application Support` on macOS.

## Surface 6: the console engine from a double-click

The picker's Console starts a terminal that runs `<gooey> <file>`: the
same executable and the document, both absolute paths. When that run exits
non-zero, the terminal stays open, shows the exit code and waits for Enter,
so the error can be read. On Linux and Windows a zero exit closes it; on
macOS, Terminal's own setting for a shell that exits decides. The paths
reach the shell as arguments or environment variables, never spliced into
script text, except in the macOS script, where each is single-quoted.

- **Linux:** the argument list `[<terminal>, <flag>, "sh", "-c", <hold>,
  <gooey>, <file>]`, where `<hold>` is
  `"$0" "$1"; c=$?; [ $c -eq 0 ] || { printf '\ngooey exited with code %s. Press Enter to close.\n' "$c"; read _; }; exit $c`.
  `<terminal>` is the first that exists of `$TERMINAL`,
  `x-terminal-emulator`, `gnome-terminal`, `ptyxis`, `kgx`, `konsole`,
  `xterm`. `$TERMINAL` is used only when its base name is in the table
  below, else skipped with a note on stderr: some terminals' `-e` takes one
  shell-parsed string, which would run a hostile file name such as
  `$(…).gooey` as shell. `<flag>` follows the terminal's base name:

  | base name | `<flag>` |
  |---|---|
  | `gnome-terminal`, `ptyxis`, `kgx` | `--` |
  | `xfce4-terminal`, `mate-terminal`, `tilix` | `-x` (their `-e` takes one shell-parsed string) |
  | `x-terminal-emulator`, `konsole`, `xterm` | `-e` (it keeps the argument list; for `x-terminal-emulator`, by Debian policy) |

- **Windows:** `%SystemRoot%\System32\cmd.exe`, started by that absolute
  path (Rust's `Command` on Windows searches the application's own
  directory first), with `CREATE_NEW_CONSOLE` and the command line
  `/d /v:on /s /c "<hold>"`, passed with `CommandExt::raw_arg`. The paths
  are in the environment variables `GOOEY_EXE` and `GOOEY_FILE`, and
  `<hold>` is
  `"!GOOEY_EXE!" "!GOOEY_FILE!" || (echo gooey exited with code !errorlevel!. & pause)`.
  `/d` skips the AutoRun commands, and `/s` makes cmd strip exactly the
  outer quotes. The result of a `!var!` expansion is not processed again,
  so a path with `!`, `^`, `%` or `&` reaches `gooey` as it is (with
  `%GOOEY_FILE%` under `/v:on`, delayed expansion would run on the expanded
  path and drop its `!`).
- **macOS:** a script `$TMPDIR/gooey-<random>.command`, created new with
  mode 0700, opened with `open -a Terminal`:

  ```sh
  #!/bin/sh
  rm -- "$0"
  '<gooey>' '<file>'; c=$?; [ $c -eq 0 ] || { printf '\ngooey exited with code %s. Press Enter to close.\n' "$c"; read _; }; exit $c
  ```

  with each `'` in a path written as `'\''`. Terminal runs a `.command`
  file without the Automation permission that scripting it would need.

## Surface 7: builds

| artifact | target | features | built with |
|---|---|---|---|
| `gooey-windows-x64` | `x86_64-pc-windows-msvc` | `gui` | `cargo xwin`, `+crt-static` |
| `gooey-linux-x64` | `x86_64-unknown-linux-gnu` | `gui` | `cargo`, in a container with `libwebkit2gtk-4.1-dev` |
| `gooey-linux-x64-console` | `x86_64-unknown-linux-musl` | none | `cargo zigbuild`, `+crt-static` |
| `gooey-macos-arm64` | `aarch64-apple-darwin` | `gui` | `cargo` on a GitHub-hosted `macos-latest` runner |

**The desktop tests.** Every test in `hosts/rust/gooey-web/tests/window.rs`
opens a window and is `#[ignore = "needs a display"]`; the window's logic
is also tested without a display, in tests that are not ignored. The Linux
desktop job runs them on every pull request: it lists them with
`cargo test -p gooey-web --test window -- --list --ignored` and runs each
in its own process (GTK belongs to one thread), as
`cargo test -p gooey-web --test window -- --ignored --exact NAME`, under
`xvfb-run` and `dbus-run-session`, each with `timeout 60`, in a container
started with `--shm-size=1g` (WebKitGTK needs more than Docker's 64 MB
default) whose image has Xvfb, xauth and dbus. The tests close their
window unattended, as a window manager would: they find it by its title
and send it a `WM_DELETE_WINDOW` `ClientMessage`, through `x11rb` (a
Linux-only dev-dependency of `gooey-web`). One of them checks that a page
reaches nothing: its `fetch` and its `<img>` aimed at a loopback listener
make no request there.

The Linux desktop build links WebKitGTK and GTK dynamically (runner design
§3); the console-only build is the static one. A macOS binary links only
the system's frameworks and `libSystem`, which every macOS has. CI
builds each artifact on a standard GitHub-hosted runner (free for a public
repository). `hosts/web/build.sh` writes
`hosts/web/dist/page.html`, which `GOOEY_WEB_PAGE` names.

## Left to the builders

- How the view loop paces its reads (a tick, or after each frame).
- The page's look: built with care, readable in light and dark, the app's
  resolved style applied on top.
- The window's size in pixels and what a resize does; the App's grid stays
  120 × 40 in v0 (Surface 4).
