# The runner's Web engine, picker and registration: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `gooey --engine web app.gooey` draws the running app in a desktop window; a double-clicked `.gooey` file shows the engine picker; `gooey register` makes `gooey` the handler for `.gooey` files on Linux, Windows and macOS.

**Architecture:** the player runs the App as in the console, onto a sink, and a view loop publishes a `gooey.view.v0` JSON mirror of its tree through a new `gooey:host/view` import and feeds the window's input back through the control plane. `gooey-web` (wry, tao) hosts the window and the picker in one webview; the page is TypeScript in `hosts/web`, embedded in `gooey`.

**Tech Stack:** Rust 2024 (wasmtime 52, wry, tao), Go 1.27 with componentize-go v0.5.4, TypeScript (no framework), cargo-xwin for Windows, WebKitGTK on Linux.

**Spec:** `docs/specs/2026-12-21-gooey-web-engine.md` (this branch), refining `docs/specs/2026-12-21-gooey-runner-design.md` (PR #651).

## Global Constraints

- The surfaces in the spec (the WIT `view` interface, `gooey.view.v0`, the page IPC, the Rust APIs, the command line, the registry keys and XDG files) are fixed; a task that needs one changed stops and reports, and does not change it.
- Every binary is standalone (owner, 2026-12-21): the player and the page embedded; `+crt-static` on Windows (MSVC, via cargo-xwin) and on the console-only musl build. The Linux desktop build links WebKitGTK dynamically, the one stated exception.
- The page loads only from `gooey://localhost/` (`http://gooey.localhost/` on Windows); the host, not the page, enforces that it reaches no network (spec Surface 3).
- A double-clicked document gets the same grants as a shell run without flags: read-only `/`, no processes, no network (runner design §5). The picker shows no grant controls.
- Standard Go, never patched; the workspace is Go 1.27.1 (ADR-001 Consequences).
- Gooey's CLAUDE.md rules for code, tests and docs; commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Tasks 1–5 run in parallel, each in its own worktree on its own branch from Task 0's commit, and touch only the files their task lists. `Cargo.toml`, `Cargo.lock`, `hosts/wit/` and the generated bindings are Task 0's alone.

## Review Focus

1. A window closed while the app is busy: the process exits within two seconds, with the terminal (if any) untouched, never hanging on the player thread.
2. A document that fails to load under `--engine web` or from the picker: the error is shown to the user (in the window, or on stderr from a shell), exit 1, not a blank window.
3. `gooey register` run twice, or `unregister` without `register`: no error, nothing duplicated, nothing but its own keys and files removed.
4. A path with spaces or non-ASCII characters through `--picker`, the `.desktop` `Exec` line and the Windows `%1` command: the document opens.
5. No desktop (no `DISPLAY`/`WAYLAND_DISPLAY`) for `--engine web`: a clear error naming `--engine console`, exit 2.

---

### Task 0: the surfaces as code

**Files:**
- Modify: `hosts/wit/world.wit`; regenerate `hosts/player/wit/**` (`hosts/player/build.sh`).
- Create: `hosts/rust/gooey-host/src/view.rs`; modify `src/player.rs`, `src/lib.rs` (link `view`; `PlayerOptions.view`).
- Create: `hosts/rust/gooey-web/{Cargo.toml,src/lib.rs}` with the spec's API (`Gui`, `run`) returning an error "not built yet".
- Modify: `hosts/rust/Cargo.toml`, `Cargo.lock`, `hosts/rust/gooey/{Cargo.toml,build.rs,src/args.rs,src/main.rs}`. <!-- symbols: not-go main.rs -->
- Create: `hosts/web/{build.sh,package.json,tsconfig.json,src/main.ts,fixtures/hello.tree.json,fixtures/hello.input.json}`.

**Interfaces:** Produces every surface in the spec, as compiling stubs.

- [ ] **Step 1:** Add `interface view` and `import view` to `hosts/wit/world.wit` exactly as the spec's Surface 1; run `hosts/player/build.sh`; commit the regenerated bindings (the player does not call `view` yet).
- [ ] **Step 2: Failing tests** in `gooey-host` `tests/player.rs`: `a_console_run_has_no_view` (the hello player runs with `view: None` exactly as before) and in `src/view.rs` `take_input_drains_in_order` (a `View` test double).
- [ ] **Step 3:** Implement `pub trait View` (spec Surface 4), `PlayerOptions.view`, and the `view` host functions: `attached` is `view.is_some()`, `publish` and `take_input` forward, a `None` view ignores and returns empty.
- [ ] **Step 4:** Add to `hosts/rust/Cargo.toml` `[workspace.dependencies]` every crate the later tasks use: `wry`, `tao`, `serde`, `serde_json`, `dirs`; on Windows `windows-sys` with the `Win32_Foundation`, `Win32_Security`, `Win32_System_Console`, `Win32_System_Registry`, `Win32_System_Threading`, `Win32_UI_Shell` and `Win32_UI_WindowsAndMessaging` (`MessageBoxW`) features. `gooey-web` depends on `wry`, `tao`, `serde_json`, and on Windows `dirs` (the WebView2 data directory); `gooey` gets `[features] default = ["gui"]`, `gui = ["dep:gooey-web", "dep:wasmtime"]`, plus `serde_json`, `dirs`, and `windows-sys` for Windows. Run `cargo update -w` once; `Cargo.lock` changes in this task only.
- [ ] **Step 5: Failing tests** in `gooey` `src/args.rs` for every command line in Surface 4: `engine_web`, `engine_unknown_is_usage`, `picker_takes_a_file`, `register_and_unregister`, `settings_forget`, `picker_and_engine_together_is_usage`; then extend `Cmd` (`Run { file, allow_process, engine: Engine }`, `Picker { file }`, `Register`, `Unregister`, `ForgetEngine`) and `parse`.
- [ ] **Step 6:** `gooey/build.rs` reads `GOOEY_WEB_PAGE` (absolute path, as `GOOEY_PLAYER_WASM`) when `gui` is on; `hosts/web/build.sh` writes `hosts/web/dist/page.html` from `src/main.ts` with `tsc` (pinned in `package.json`) and inlines the script; the stub page shows "gooey". `gooey/src/main.rs` routes `register`, `unregister` and `settings --forget` to a usage error "not built yet" (exit 2); with `gui` on, `--engine web` and `--picker` reach the stub `gooey_web::run`, whose "not built yet" error is exit 1 (only a `gooey_web::Usage` is exit 2); with `gui` off they are a usage error "not built yet" (exit 2).
- [ ] **Step 7:** Write `hosts/web/fixtures/hello.tree.json` by hand from `hosts/player/samples/hello.gooey` in the Surface 2 shape (Task 1 replaces it with the player's output) and `hello.input.json` with one of each input event.
- [ ] **Step 8: Verify:** root `go test .`; `cargo fmt --all --check`, `cargo clippy --workspace --all-targets --locked -- -D warnings`, `CI=true cargo test --workspace --locked` with both env vars set; `cargo build --locked -p gooey --no-default-features` without `GOOEY_WEB_PAGE`. Commit.

### Task 1: the player's view mode (Go)

<!-- spec-tests: planned -->

**Files:** Create `hosts/player/view/{view.go,view_test.go}`; modify `hosts/player/wit/exports/export_wasi_cli_run/run.go`; write `hosts/web/fixtures/*.tree.json`; add `view_mode_publishes_the_tree` and `view_mode_takes_keys` to `hosts/rust/gooey-host/tests/player.rs`.

**Interfaces:** Consumes the generated `gooey_host_view` bindings (Task 0). Produces: player argv `[player, "--view", "/<file>"]`.

- [ ] **Step 1: Failing tests** (native, `view_test.go`): `TestTreeOfHello` (the tree message for `hello.gooey` equals `hosts/web/fixtures/hello.tree.json`, with `-update` to rewrite it), `TestTreeCarriesFocusCaretAndStyle` (focus on the TextBox: `focused`, `caret`, a resolved `style` where one is set), `TestKeysReachTheApp` (`{"keys":{"text":"X"}}` makes the heading `XWORLD`), `TestClickHitsTheButton` (a `click` at the button's bounds runs `fs:Read`), `TestBadEventIsDropped`, `TestRevGrowsOnlyOnChange`.
- [ ] **Step 2:** Implement `view` (package `github.com/WonderForgeLabs/gooey/hosts/player/view`): `Tree(app, ctx) ([]byte, error)` on the UI goroutine through `control.NewBridge(app.Post, 0).Do` (ported from `spike/side-by-side` `cmd/sidebyside/main.go` `mirror`, with `id`, lower-case `bounds`), `Apply(svc, bridge, event []byte) error`, and `Loop(ctx, app, mctx, publish func(string), take func() []string)`.
- [ ] **Step 3:** `run.go`: `--view` starts `view.Loop` with the `gooey_host_view` imports when `attached()` is true, and handles `close` by ending the App as its own quit does.
- [ ] **Step 4:** The two Rust tests run the real player with a test `View` (`COLUMNS=120`, `LINES=40`, a sink stdout, a stdin that never yields): the published JSON parses and names the `read notes.txt` button; a `keys` event changes the heading.
- [ ] **Step 5: Verify** `go vet`/`go test ./...` in `hosts/player`, the wasip1 vet step of CLAUDE.md, the Rust workspace tests. Commit.

### Task 2: the page (TypeScript)

**Files:** `hosts/web/src/**`, `hosts/web/test/**`, `hosts/web/build.sh`, `hosts/web/package.json` scripts only (no new dependencies beyond Task 0's, unless the report says why).

**Interfaces:** Consumes `gooey.view.v0` and Surface 3. Produces `hosts/web/dist/page.html`.

- [ ] Load the frontend-design skill before designing the page.
- [ ] **Step 1: Failing tests** (`node --test` on the compiled JS, a DOM shim such as `linkedom` if one is needed and named in the report): `renders every role in hello.tree.json`, `focused node is marked`, `caret and selection are drawn in a field`, `typing posts keys.text`, `tab posts keys.gestures`, `a click posts the middle of the node's bounds`, `a bar click posts the fraction along the bar`, `the picker posts pick with always`, `cancel posts cancel`, `an unknown role folds into its children`.
- [ ] **Step 2:** Implement `window.gooey.tree` (redraw from the message; keep focus and scroll where the DOM node survives), input capture (every key while the window has focus, as gesture syntax; clicks through `bounds`), `window.gooey.picker` (Surface 3, the spec's picker drawing in runner design §2), the app's resolved style on top of a calm default theme, light and dark.
- [ ] **Step 3: Verify** `hosts/web/build.sh` and the tests; open `dist/page.html` in a headless browser with a fixture and attach a screenshot path to the report. Commit.

### Task 3: the window and the picker host (Rust, `gooey-web`)

**Files:** `hosts/rust/gooey-web/src/**`, `hosts/rust/gooey-web/tests/**`.

**Interfaces:** Consumes `gooey_host::View` (Task 0). Produces `Gui` and `run` as the spec's Surface 4.

- [ ] **Step 1: Failing tests** for the parts that need no display: `input_queue_drains_in_order`, `tree_script_escapes_the_message` (the `evaluate_script` text for a tree containing `</script>`, quotes and U+2028 is valid JS that passes the same object), `pick_message_parses` and `cancel_message_parses`, `unknown_ipc_is_ignored`.
- [ ] **Step 2:** Implement: one tao event loop on the main thread, the picker and then the window in it; with `file: None`, wait for `Event::Opened` (macOS); the player on its own thread; `View::publish` sends the tree through an `EventLoopProxy` to `evaluate_script`; IPC messages go to a queue `take_input` drains; window close sends `{"close":{}}`, waits up to two seconds for the player, then returns (Review Focus 1); a player error before the first tree shows the error in the page (Review Focus 2); no display gives an error the caller maps to exit 2 (Review Focus 5). The page is served from `gooey://localhost/` with the spec's Surface 3 policy.
- [ ] **Step 3:** A by-hand run on Linux in a container with WebKitGTK and `xvfb-run` (screenshot path in the report).
- [ ] **Step 4: Verify** fmt, clippy, tests; `cargo zigbuild check -p gooey-web --target x86_64-pc-windows-gnu` and `--target aarch64-apple-darwin`. Commit.

### Task 4: the command line, registration and the console launcher (Rust, `gooey`)

**Files:** `hosts/rust/gooey/src/{main.rs,engine.rs,register.rs,launch.rs}`, `hosts/rust/gooey/tests/**`. <!-- symbols: not-go main.rs -->

**Interfaces:** Consumes Task 0's `Cmd` and `gooey_web::{Gui, run, Engine, Pick}` signatures.

- [ ] **Step 1: Failing tests:** `remembered_engine_round_trips` and `forget_removes_it` (a temp config dir); `linux_register_writes_mime_and_desktop` (temp `XDG_DATA_HOME`, fake `update-mime-database`, `update-desktop-database`, `xdg-mime` on `PATH` that record their argv), `register_twice_is_idempotent`, `unregister_without_register_is_ok`, `exec_line_quotes_spaces` (Review Focus 3 and 4); `terminal_choice_order` and `gnome_terminal_uses_double_dash` (fake terminals on `PATH`); `windows_command_quotes_the_path` (pure string test of the `shell\open\command` value); `macos_info_plist_declares_the_type` (the plist text names the UTI, the extension, `Viewer` and `Owner`) and `macos_command_script_quotes_and_removes_itself` (the bundle-launch rule is Task 0's, in `args.rs`).
- [ ] **Step 2:** Implement Surfaces 5 and 6: `register`/`unregister` for Linux, Windows (`windows-sys` registry calls, `SHChangeNotify`) and macOS (the bundle, `lsregister`, `LSSetDefaultRoleHandlerForContentType`), the remembered engine, the console launchers, `--engine web` through `gooey_web::run` with the player in `--view` mode, and `--picker` (remembered engine, else the picker, then console launch or the window).
- [ ] **Step 3: Verify** fmt, clippy, tests; `cargo zigbuild check -p gooey --target x86_64-pc-windows-gnu` and `--target aarch64-apple-darwin` (`zstd-sys` and `objc2-exception-helper` compile C, so a plain `cargo check` needs a cross C compiler). Commit.

### Task 5: the builds (CI)

**Files:** `.github/workflows/ci.yml`; scripts it calls under `.github/scripts/` if any.

- [ ] **Step 1:** The `rust` job builds the page (`hosts/web/build.sh`, Node pinned) and sets `GOOEY_WEB_PAGE`; the `gooey-binaries` job builds the three Surface 7 artifacts: MSVC with cargo-xwin (pinned, the licence accepted with `XWIN_ACCEPT_LICENSE=1`), the Linux desktop build in a pinned container with `libwebkit2gtk-4.1-dev`, the musl console build with `--no-default-features`; the macOS build on a hosted `macos-latest` runner (actions pinned by SHA); the import check per artifact (Windows: system DLLs only, no `WebView2Loader.dll`; macOS: `otool -L` lists only `/System/Library` and `/usr/lib`).
- [ ] **Step 2: The desktop tests** (spec Surface 7, "The desktop tests"): the Linux desktop job's image gets Xvfb, xauth and dbus; the job lists the ignored tests of `hosts/rust/gooey-web/tests/window.rs` with `cargo test -p gooey-web --test window -- --list --ignored` and runs each in its own process, `timeout 60 xvfb-run dbus-run-session cargo test -p gooey-web --test window -- --ignored --exact NAME`, in a container started with `--shm-size=1g`. With no `window` test target yet, the step passes and says so in the job's summary (Task 3's tests arrive at the merge, Task 6); once the target exists, listing no test fails the step.
- [ ] **Step 3: Verify locally:** actionlint; root `go test .`; each artifact's build command run here (cargo-xwin installed into a temp root; the Linux desktop build in Docker); the Windows import list; the desktop-test step's script run in the Docker image against a one-test `window.rs` scratch file that is not committed. Commit.

### Task 6: integration, docs and the Windows hand-run

Runs after Tasks 1–5 merge into `feat/gooey-web`.

- [ ] **Step 1:** Merge the five branches; the renderer's tests pass against Task 1's regenerated fixtures; the Linux desktop artifact's import check also requires `libwebkit2gtk-4.1` in its `ldd` list (Task 5's list).
- [ ] **Step 2:** A by-hand run on Linux (container, `xvfb-run`): `--engine web hosts/player/samples/hello.gooey`, typing and the button, then close; the picker with both engines.
- [ ] **Step 3:** Docs: `hosts/README.md` (the engines, the picker, `register`), CLAUDE.md Verify (the page build), ADR-001 Consequences (the Windows MSVC build and why), the runner design's §9 steps 4, 5 and 7 status on PR #651's branch.
- [ ] **Step 4:** A signed Windows build for the owner's hand-run: `gooey register`, double-click `hello.gooey`, Web and Console from the picker; the macOS artifact from CI for a hand-run on a Mac when the owner has one.

## Rework after contract round 2

Added after Task 3's rework review (the exit hang): spec Surface 4 "Ending the process after `run`". Task 4: after every `run` that may have opened a window, flush and end with `libc::_exit` / `TerminateProcess`. Task 3: each desktop test ends its process with `libc::_exit(0)` after its assertions (gooey-web's Linux dev-dependency `libc`, on the base); the no-network test gets a positive control (a `securitypolicyviolation` listener posting the blocked URIs, all three asserted); the webview is built on the first `Show` or `Play`, so a preset console run starts no WebKit. Task 5: on a desktop-test timeout, dump the stuck process's stacks (`eu-stack -p`, elfutils in the image) before killing it.

Added after round 3 (an automated security review of Task 2): a paste is the input event `{"paste": {"text": …}}` (spec Surface 2), not `keys.text`. Task 1: the view package applies it as one `input.PasteOf` to the composer, on the UI goroutine, with a test that a pasted newline does not fire an Enter binding. Task 2: the page posts it from the paste event.

<!-- spec-tests: planned -->

The spec's surfaces were revised once more, as one change (with a follow-up after its re-review), with the base code that goes with them: `gooey-host` `terminal::stderr_with_tail` and `Tail`; `x11rb`, a Linux-only dev-dependency of `gooey-web`; `gooey/src/args.rs` refuses `--engine web --allow-process`; `windows-sys` has `Win32_UI_WindowsAndMessaging`; `gooey-web` depends on `dirs` on Windows; `gooey`'s `gui` feature brings `wasmtime`, for the error type of `gooey_web::run` and its closures; the `gooey-web` crate's doc comments state `run`'s rules as the spec does; the stub `gui()` in `gooey/src/main.rs` maps only `gooey_web::Usage` to exit 2. Each task rebases on that commit, then works its list against the spec. A list names the spec section that holds each rule; the spec, not the list, is the rule's text. Each task touches only the files its list names.

**Task 1 (player, Go).** Files: `hosts/player/view/{view.go,view_test.go}`, `hosts/player/wit/exports/export_wasi_cli_run/run.go`, `hosts/web/fixtures/*.tree.json`, the view tests in `hosts/rust/gooey-host/tests/player.rs`.

- `rev` is 1 on the first message; `cols` and `rows` come from `COLUMNS` and `LINES`; `title` is the base name (Surface 2).
- A `choice` node's `hints.spans`, `[[x, w], …]` in cells, from the App's drawing, one per option (Surface 2). Test `TestChoiceSpansAreCells`, with an option that holds a wide character.
- A `field` with `hints.kind` `"password"` is masked, rune for rune, with the caret and selection kept (Surface 2). Test `TestPasswordValueIsMasked` with a test component that reports that kind.
- View mode: arguments `[_, "--view", "/<name>"]`; exit 0 after `close` or the App's quit; exit 1 with the reason on stderr when the document fails to load (Surface 1). Test `TestLoadFailureExitsOne`.
- The Rust view tests give the player exactly `COLUMNS=120`, `LINES=40`, `TERM=xterm-256color`, `COLORTERM=truecolor` (Surface 4).
- Regenerate the tree fixtures.

**Task 2 (page, TypeScript).** Files: `hosts/web/src/**`, `hosts/web/test/**`, `hosts/web/build.sh`, `hosts/web/package.json` scripts.

- `window.gooey.tree`, `picker` and `error` defined while the script runs, before the load event (Surface 3, "When the host calls the page").
- `error({message})`: the message as text (`textContent`), in place of the app or the picker; no input event and no pick after it. A neutral "Loading…" before the first `tree` or `picker` (Surface 3, "The page's states"). Tests: `error shows the message as text`, `no input after error`, `loading shows before the first message`.
- `build.sh`: the meta policy is the first element in `<head>`, equal to the spec's header policy except `script-src 'sha256-<base64>'` of the inlined script, computed in `build.sh` (Node's `crypto`, no new dependency); its comment names `gooey://localhost/` (Surface 3). Test `the meta policy pins the inlined script` (reads `dist/page.html`, hashes the script, compares).
- A choice option is clicked at the middle of its `hints.spans` entry, never from the option text (Surface 2). Test `a choice click posts the middle of the option's span`.
- Keys: a printable character as `text`, a named or modified key as an `input.ParseGesture` gesture, a paste as `keys.text`; no pointer move, wheel or other button; the page never posts `close` (Surface 2).

**Task 3 (window, `gooey-web`).** Files: `hosts/rust/gooey-web/src/**`, `hosts/rust/gooey-web/tests/**`. The doc comments on `Gui`, its fields and `run` in `src/lib.rs` are the contract's: keep their text.

- The URL `gooey://localhost/` (`http://gooey.localhost/` on Windows); the handler serves `/` only for the authority `localhost`, 404 otherwise; the CSP header on every response, a 404 included (Surface 3).
- Navigation and IPC accepted only on the page's exact scheme and authority; new windows `Deny`; downloads refused; `with_devtools(cfg!(debug_assertions))`; `with_incognito(true)`; on Windows the `WebContext` data directory `%LOCALAPPDATA%\gooey\WebView2` from `dirs::data_local_dir()` (Surface 3).
- Calls into the page only after `PageLoadEvent::Finished`, and the current state sent again after every load; `window.gooey.<function>(JSON.parse(<serde_json::to_string of the text>))`; a tree that is not JSON dropped; an error shown through `window.gooey.error`, never by replacing the body (Surface 3).
- `run`'s rules in Surface 4, each with a test where no display is needed: an `on_pick` `Err` shown and returned when the window closes; every `play` `Err` shown, `Ok(1)` on close; an `Ok(code)` while open closes the window; no `eprintln!` of a `play` error; messages that do not fit the stage ignored; an empty `picker` and `file: None` off macOS an `Err` at once; with a preset, no window unless `on_pick` returns `Ok(true)` or `Err`.
- macOS: no document within five seconds shows the message in the window and returns `Err(Usage)` on close (Surface 4).
- The no-display check catches tao's GTK panic before any other thread starts; each deadline has its own timer thread (Surface 4).
- The host drops a `close` the page posts (Surface 2); a pick of an engine not offered is ignored; `picker.file` is the document's base name and `engines` the offered engines in order (Surface 3).
- macOS: every document of every `Event::Opened` that is not the run's own starts `current_exe() --picker <file>`, in every stage, the no-document error included (Surface 4).
- Every test in `tests/window.rs` is `#[ignore = "needs a display"]` (that string exactly), closes its window unattended by sending a `WM_DELETE_WINDOW` `ClientMessage` through `x11rb` to the window it finds by its title, and one checks that the page's `fetch` and `<img>` to a loopback listener make no request (Surface 7).

**Task 4 (command line, registration, launcher, `gooey`).** Files: `hosts/rust/gooey/src/{main.rs,engine.rs,register.rs,launch.rs}`, `hosts/rust/gooey/tests/**`. Its worktree holds uncommitted, unreviewed edits from the stopped round: reconcile them with this list first. `src/args.rs` stays Task 0's.

- Every `--picker` path through `gooey_web::run`, the remembered engine as `preset` with `always: false`; no console launch outside `run`. Keep the stub's `gooey_web::Usage` → exit 2 mapping; no `DISPLAY` check of its own (Surface 4).
- `play`: the player in view mode with exactly the fixed environment; its stderr `gooey_host::terminal::stderr_with_tail(16 * 1024)`; a non-zero exit an `Err` with the tail, decoded lossily; each error printed once (Surface 4). Tests: `view_env_is_fixed`, `play_error_carries_the_stderr_tail`.
- `Gui.file` made absolute with `std::path::absolute`, without touching the file system; a document that cannot be opened is an `Err` from `play` or `on_pick`, shown in the window; nothing of `--allow-process` reaches a window run (`args.rs` refuses it) (Surface 4).
- Windows `--picker`: `FreeConsole` before `run`, then all three standard handles null before any `Command`; no explicit `Stdio` on the console child; every error after that through `MessageBoxW` (Surface 4).
- Surface 6 on every OS: Linux as the argument list, `$TERMINAL` only when its base name is in the table, else skipped with a note; Windows `%SystemRoot%\System32\cmd.exe` by absolute path, `CREATE_NEW_CONSOLE`, `/d /v:on /s /c "<hold>"` with `!GOOEY_EXE!` and `!GOOEY_FILE!`, no `wt.exe`; macOS the script exactly as written. Tests: `unknown_terminal_is_skipped`, `windows_console_command_line` (pure string, a path with `!`, `^`, `%` and `&`), `macos_command_script_quotes_and_removes_itself` updated.
- Windows `unregister` scoped (Surface 5). Test `windows_unregister_plan_keeps_other_values` over the logic that decides what to delete.
- macOS `register` signs the bundle ad hoc after writing it; a failure is an error (Surface 5).

**Task 5 (CI).** Files: `.github/workflows/ci.yml`, `.github/scripts/**`.

- Step 2 above: Xvfb, xauth and dbus in the desktop image; each desktop test in its own process under `xvfb-run` and `dbus-run-session`, `timeout 60`, `--shm-size=1g` (Surface 7). The tests close their windows through `x11rb`, a Rust dev-dependency, so nothing is installed for that beyond Xvfb, xauth and dbus.
- At the merge (Task 6), the Linux desktop artifact's import check also requires `libwebkit2gtk-4.1` in its `ldd` list; it cannot hold before Task 3's window links WebKitGTK.
