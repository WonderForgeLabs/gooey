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
- [ ] **Step 4:** Add to `hosts/rust/Cargo.toml` `[workspace.dependencies]` every crate the later tasks use: `wry`, `tao`, `serde`, `serde_json`, `dirs`; on Windows `windows-sys` with the `Win32_System_Registry`, `Win32_UI_Shell`, `Win32_System_Threading`, `Win32_Foundation` features. `gooey-web` depends on `wry`, `tao`, `serde_json`; `gooey` gets `[features] default = ["gui"]`, `gui = ["dep:gooey-web"]`, plus `serde_json`, `dirs`, and `windows-sys` for Windows. Run `cargo update -w` once; `Cargo.lock` changes in this task only.
- [ ] **Step 5: Failing tests** in `gooey` `src/args.rs` for every command line in Surface 4: `engine_web`, `engine_unknown_is_usage`, `picker_takes_a_file`, `register_and_unregister`, `settings_forget`, `picker_and_engine_together_is_usage`; then extend `Cmd` (`Run { file, allow_process, engine: Engine }`, `Picker { file }`, `Register`, `Unregister`, `ForgetEngine`) and `parse`.
- [ ] **Step 6:** `gooey/build.rs` reads `GOOEY_WEB_PAGE` (absolute path, as `GOOEY_PLAYER_WASM`) when `gui` is on; `hosts/web/build.sh` writes `hosts/web/dist/page.html` from `src/main.ts` with `tsc` (pinned in `package.json`) and inlines the script; the stub page shows "gooey". `main.rs` routes each new `Cmd` to an error "not built yet" with exit 2. <!-- symbols: not-go main.rs -->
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
- [ ] **Step 2: Verify locally:** actionlint; root `go test .`; each artifact's build command run here (cargo-xwin installed into a temp root; the Linux desktop build in Docker); the Windows import list. Commit.

### Task 6: integration, docs and the Windows hand-run

Runs after Tasks 1–5 merge into `feat/gooey-web`.

- [ ] **Step 1:** Merge the five branches; the renderer's tests pass against Task 1's regenerated fixtures.
- [ ] **Step 2:** A by-hand run on Linux (container, `xvfb-run`): `--engine web hosts/player/samples/hello.gooey`, typing and the button, then close; the picker with both engines.
- [ ] **Step 3:** Docs: `hosts/README.md` (the engines, the picker, `register`), CLAUDE.md Verify (the page build), ADR-001 Consequences (the Windows MSVC build and why), the runner design's §9 steps 4, 5 and 7 status on PR #651's branch.
- [ ] **Step 4:** A signed Windows build for the owner's hand-run: `gooey register`, double-click `hello.gooey`, Web and Console from the picker; the macOS artifact from CI for a hand-run on a Mac when the owner has one.
