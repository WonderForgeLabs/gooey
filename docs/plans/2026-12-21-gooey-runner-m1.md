# The Gooey runner, milestone 1: `gooey app.gooey` runs the app Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One standalone executable, `gooey`, that runs a markup-only `.gooey` document in the terminal it is started from, through a Go player component inside a Rust host, with every host capability in a WIT world.

**Architecture:** The Gooey core runs as a Go WebAssembly component, the *player* (`hosts/player`), built by componentize-go and exporting `wasi:cli/run`. The Rust runner (`hosts/rust/gooey`) embeds it, owns the terminal, preopens the document's directory read-only as `/`, and provides the `gooey:host` imports. The player builds the document with Gooey's built-in namespaces and supplies the page's own `<x:Property>` declarations as its state.

**Tech Stack:** Go 1.27.5 or later for the workspace (`hosts/player` itself needs 1.27.1, componentize-go's minimum), componentize-go v0.5.4, Rust 1.100.1, wasmtime 52 and wasmtime-wasi 52 (WASI 0.2), crossterm, cargo-zigbuild with Zig for cross builds.

**Spec:** `docs/specs/2026-12-21-gooey-runner-design.md` (PR #651), §4.1–4.4 and §9 step 1; `docs/ADR/001-wasm-core-and-rust-host.md`.

## Global Constraints

- The host protocol is a WIT world, never a hand-made ABI (owner: "i thought we were using WIT and WASI"). WIT package `gooey:host@0.1.0`; the WASI WIT it depends on is wasmtime-wasi 52's (`wasi:cli@0.2.12`), copied into `hosts/wit/deps`.
- Every binary is standalone (owner: "all of the binaries should be stand alone"): the player is embedded with `include_bytes!`, the C runtime is linked statically, and a built binary imports only OS libraries.
- Standard Go, never a patched one: the WIT world uses no async features, so componentize-go needs no `install-go`. componentize-go needs Go 1.27.1 or later, and the workspace needs what the player needs (owner: "we can upgrade go"). Since #691, `go.work` and every other module, the root one included, say `go 1.27.5`; `hosts/player` keeps `go 1.27.1`, componentize-go's minimum. `docs/ADR/001-wasm-core-and-rust-host.md`, Consequences, is where this is stated for readers.
- A Go component that runs Gooey's loop exports `wasi:cli/run` and is built by componentize-go (design §4.3, measured: a plain `go build` plus the command adapter crashes before `main`).
- The Rust host configures wasmtime with `max_wasm_stack` 8 MiB and `async_stack_size` 16 MiB (design §4.3, measured: Gooey overflows the default).
- Grants (design §5): the document's directory read-only as `/`; only `COLUMNS`, `LINES` and `TERM` in the environment; no process launching without `--allow-process`; no network.
- Gooey's CLAUDE.md rules hold: no line-number citations in docs (cite a file and a symbol), `go vet ./...` and `go test ./...` at the root, the nested-module discovery loop, and the CLAUDE.md citation tests.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A document path that does not exist or is a directory: a clear error and exit code 2 **before** the terminal is put in raw mode; a path with spaces works (Task 4).
2. A document that fails to load (bad markup, an undeclared namespace): the error is printed on a restored terminal and `gooey` exits 1, never a stuck alternate screen (Tasks 2, 4).
3. The player trapping or panicking mid-run: the terminal is reset (mouse, paste and alternate screen off, cursor on, cooked mode) and `gooey` exits non-zero (Task 3).
4. stdin or stdout not a terminal (piped, CI): `gooey FILE` refuses with a message that names `--check`; `gooey --check FILE` works without a terminal (Task 4).
5. A document that reads outside its own directory (`fs:Read "../secret"`): refused by the read-only root, not by luck (Task 2).

---

## File structure

```
hosts/wit/world.wit              gooey:host — the player world (Task 1)
hosts/wit/deps/{cli,clocks,filesystem,io,random,sockets}/*.wit   copied from wasmtime-wasi 52 (Task 1)
host/process.go                  host.Run, ErrNotGranted, ExitError (exists; Task 1 changes wasip1)
host/run_wasip1.go               wasip1: calls the registered runner (Task 1, replaces the hand ABI)
host/runner.go                   SetRunner (Task 1)
hosts/player/go.mod              module github.com/WonderForgeLabs/gooey/hosts/player, go 1.27.1 (Task 2)
hosts/player/load/load.go        Document loading, native-testable (Task 2)
hosts/player/load/load_test.go   (Task 2)
hosts/player/main/…              wasip1-only: generated bindings + the wasi:cli/run export (Task 2)
hosts/player/build.sh            builds player.wasm with componentize-go (Task 2)
hosts/player/samples/hello.gooey, notes.txt   the sample document (Task 2)
hosts/rust/gooey-host/src/player.rs    run_player: the component host (Task 3)
hosts/rust/gooey-host/src/terminal.rs  RawTerminal, Windows VT (Task 3)
hosts/rust/gooey/                 the `gooey` binary crate (Task 4)
.github/workflows/ci.yml          the rust job builds the player; release builds (Task 5)
hosts/README.md, CLAUDE.md, docs/ADR/001-…, docs/specs/2026-12-21-gooey-runner-design.md   (Task 6)
```

### Task 1: The `gooey:host` world, and `host.Run` through a registered runner

**Files:**
- Create: `hosts/wit/world.wit`, `hosts/wit/deps/*/` (copies), `host/runner.go`, `host/runner_test.go`
- Modify: `host/run_wasip1.go` (delete the `//go:wasmimport gooey_host process_run` path)

**Interfaces:**
- Produces (WIT, exact):
  ```wit
  package gooey:host@0.1.0;

  interface process {
    variant run-error {
      refused,              // the host did not grant process launching
      bad-request(string),  // a directory outside the module's root, an empty argv
      not-started(string),  // the program could not be started
    }
    // Runs argv in dir (a path in the module's file system) attached to the
    // host's terminal, and waits for it.
    run: func(dir: string, argv: list<string>) -> result<s32, run-error>;
  }

  world player {
    import process;
    export wasi:cli/run@0.2.12;
  }
  ```
- Produces (Go, `host` package): `type Runner func(dir string, argv []string) (code int, err error)`; `func SetRunner(r Runner)`. On `wasip1`, `Run(dir, name, args...)` calls the registered runner with `filepath.Abs(dir)` and `append([]string{name}, args...)`; no runner registered → `ErrNotGranted`; a non-zero code → `*ExitError{Code}`. Native builds keep `os/exec` and ignore the runner.

- [ ] **Step 1: Copy the WASI WIT.** From `~/.cargo/registry/src/*/wasmtime-wasi-52.0.0/src/p2/wit/deps/` copy `cli.wit clocks.wit filesystem.wit io.wit random.wit sockets.wit`, each into `hosts/wit/deps/<name>/<name>.wit`. Write `hosts/wit/world.wit` as above. Check: `wasm-tools component wit hosts/wit` prints the world without errors.
- [ ] **Step 2: Write the failing test** `host/runner_test.go`, `//go:build wasip1`:
  ```go
  func TestRunWithoutARunnerIsNotGranted(t *testing.T) { SetRunner(nil); if err := Run("/", "go"); !errors.Is(err, ErrNotGranted) { t.Fatal(err) } }
  func TestRunPassesDirAndArgv(t *testing.T) {
      var gotDir string; var gotArgv []string
      SetRunner(func(d string, a []string) (int, error) { gotDir, gotArgv = d, a; return 3, nil })
      err := Run("/cmd", "go", "run", ".")
      var ee *ExitError
      if !errors.As(err, &ee) || ee.Code != 3 || gotDir != "/cmd" || !slices.Equal(gotArgv, []string{"go", "run", "."}) { t.Fatal(err, gotDir, gotArgv) }
  }
  ```
  Run: `GOOS=wasip1 GOARCH=wasm go test -exec ~/.wasmtime/bin/wasmtime ./host` (Go builds the wasip1 test binary and runs it under the Wasmtime CLI). Expected now: FAIL to compile (`SetRunner` undefined).
- [ ] **Step 3: Implement** `host/runner.go` (no build tag: `Runner`, `SetRunner`, guarded by a `sync.RWMutex`) and replace `host/run_wasip1.go`'s body. Delete `processRun` and the answer-code constants.
- [ ] **Step 4: Verify.** `GOOS=wasip1 GOARCH=wasm go test -exec ~/.wasmtime/bin/wasmtime ./host` PASS; `go test ./host` PASS (native); `go vet ./...` clean.
- [ ] **Step 5: Commit** `feat(host): gooey:host WIT world; host.Run on wasip1 calls a registered runner, not a hand-made import`.

### Task 2: The player (`hosts/player`)

**Files:**
- Create: `hosts/player/go.mod` (module `github.com/WonderForgeLabs/gooey/hosts/player`, `go 1.27.1`, `replace github.com/WonderForgeLabs/gooey => ../..`), `hosts/player/load/load.go`, `hosts/player/load/load_test.go`, `hosts/player/main/` (componentize-go output plus `export_wasi_cli_run/run.go`), `hosts/player/build.sh`, `hosts/player/samples/hello.gooey`, `hosts/player/samples/notes.txt`

**Interfaces:**
- Consumes: Task 1's `host.SetRunner`, the WIT world.
- Produces: `func load.Document(fsys fs.FS, name string, disp *gooey.Dispatcher) (gooey.Content, *markup.Context, error)`: reads `name`, declares a value for each of the page's own `<x:Property>` declarations with `markup.Declarations` and `Declaration.AbsentValue()` into `Context.Values`, registers the value namespaces `str.New()`, `sets.New()` and `env.New()` (no names granted) with `markup.RegisterValues` (process-wide, which is the player's whole process) and the handler namespace `fs.New(fsys)` in `Context.Providers`, and returns `markup.Page(fsys, name, ctx)`. `func load.Check(fsys fs.FS, name string) error`: builds the document once, headless, and returns the load error.
- Produces: `player.wasm` with argv `[player, "/<file>"]` or `[player, "--check", "/<file>"]`; exit code 0, 1 with the error on stderr, or 128 plus the signal's number for a `*gooey.SignalError`.

- [ ] **Step 1: Write the failing tests** `load/load_test.go` (native):
  - `TestPageDeclarationsAreItsState`: a page with `<x:Property Name="Who" Type="string" Default="ann"/>` and `<Text>hi {{str:Upper .Who}}</Text>` builds, and `gooey.Compose` at 30×4 renders `hi ANN`.
  - `TestTwoWayBindingWritesDeclaredState`: with `<TextBox Name="who" Text="{{.Who}}"/>`, setting the TextBox's `Text` property to `"zed"` makes the Text render `hi ZED`.
  - `TestUndeclaredNamespaceIsALoadError`: a page using a namespace the player does not grant (`{{exec:Run …}}`) fails `Check` with an error naming it. The player grants `net` (spec §4.1), so `TestNetIsGranted` checks that a page declaring it loads.
  - `TestFsReadRefusesAPathOutsideTheRoot`: over `os.DirFS` of a temp directory with a secret file beside it, the page's `fs:Read` of `notes.txt` delivers its content, and of `../secret.txt` and of the secret's absolute path delivers the fs namespace's error result. A symlink out of the root is followed natively (`os.DirFS` follows it); the WASI preopen is the boundary for that, tested in Task 3.
  - `TestSampleLoads`: `Check(os.DirFS("../samples"), "hello.gooey")` is nil.
  Run: `cd hosts/player && go test ./load`. Expected: FAIL (package missing).
- [ ] **Step 2: Implement** `load.Document` and `load.Check`. Write `samples/hello.gooey`: declared `Who` (string, `world`), `Rush` (bool), `Size` (int, `1`), `Notes` (string, `press the button to read notes.txt`); a `TextBox` bound to `Who`, a `Checkbox` to `Rush`, a `Segmented` (`Small|Medium|Large`) to `Size`, `<Text>hello, {{str:Upper .Who}}</Text>`, a `Button` whose `Click` is ``{{fs:Read `notes.txt` | into .Notes}}`` and a `Text` showing `{{.Notes}}`, and a hint line naming ctrl+c (a markup-only page has no command to bind a key to). `samples/notes.txt`: one line of text.
- [ ] **Step 3: Verify** `cd hosts/player && go test ./load` PASS.
- [ ] **Step 4: The wasm export.** `hosts/player/build.sh` runs `componentize-go --ignore-toml-files -d ../wit -w player bindings` into `main/` (deleting `main/` first), prefixes every generated `.go` file with `//go:build wasip1`, then `componentize-go --ignore-toml-files -d ../wit -w player build -o "${OUT:-target}/player.wasm"` from `main/`. Write `main/export_wasi_cli_run/run.go` (`//go:build wasip1`): `Run()` parses `os.Args` (`--check` optional, then the document path), registers `host.SetRunner` with the generated `process.Run` binding (mapping `run-error` to `host.ErrNotGranted` for `refused`, an error otherwise), runs `load.Check` or builds the app with `load.Document(os.DirFS("/"), …)` and `gooey.NewApp(...).Run`, ending a `*gooey.SignalError` with 128 plus the signal's number (`exitCode`, in `exitcode.go`), never 0. Other errors print to stderr; the result is `Err` on failure.
- [ ] **Step 5: Verify** `OUT=$PWD/target ./build.sh` produces `target/player.wasm`; `wasm-tools component wit target/player.wasm` lists `import gooey:host/process@0.1.0` and `export wasi:cli/run@0.2.12`. `go vet ./...` in `hosts/player` (native) is clean because every wasm-only file carries the tag. From the repo root, the CLAUDE.md nested-module loop is green.
- [ ] **Step 6: Commit** `feat(player): the Gooey player component: a markup-only document with its own declared state`.

### Task 3: The component host in `gooey-host`

<!-- spec-tests: planned -->

**Files:**
- Create: `hosts/rust/gooey-host/src/player.rs`, `hosts/rust/gooey-host/src/terminal.rs`, `hosts/rust/gooey-host/tests/player.rs`
- Modify: `hosts/rust/gooey-host/src/lib.rs` (export the new modules), `hosts/rust/gooey-host/src/process.rs` (WIT impl replaces `process_run` and its answer codes), `hosts/rust/gooey-host/src/main.rs` (use `terminal::RawTerminal`)

**Interfaces:**
- Consumes: Task 1's world, Task 2's `player.wasm` (tests read `GOOEY_PLAYER_WASM`).
- Produces:
  ```rust
  pub struct PlayerOptions { pub args: Vec<String>, pub env: Vec<(String, String)>, pub dir: PathBuf, pub processes: Option<Arc<dyn Handoff>>, pub stdin: Option<AsyncStdinStream> }
  pub fn run_player(component: &[u8], opts: PlayerOptions) -> wasmtime::Result<i32>;
  pub mod terminal { pub struct RawTerminal; impl RawTerminal { pub fn enter() -> Result<Self> } /* Drop resets: mouse 1000/1003/1006 off, paste 2004 off, alt screen 1049 off, cursor on, SGR reset, cooked mode */ pub fn size() -> Result<(u16, u16)>; }
  ```
  `run_player` binds `wasmtime_wasi::p2::add_to_linker_sync`, the `bindgen!` world `player` from `hosts/wit`, preopens `dir` read-only at `/`, and calls the `wasi:cli/run` export; `I32Exit` maps to its code, `run` returning `Err` to 1. `process.run` reuses `host_dir` and the `Handoff`; no grant → `run-error::refused`.

- [ ] **Step 1: Write the failing tests** `tests/player.rs`, each skipped with a printed note when `GOOEY_PLAYER_WASM` is unset:
  - `check_of_the_sample_exits_zero`: `run_player(wasm, { args: ["player", "--check", "/hello.gooey"], dir: hosts/player/samples })` → `Ok(0)`.
  - `check_of_a_broken_document_exits_one`: a temp dir holding `bad.gooey` = `<Gooey><Nope/></Gooey>` → `Ok(1)`.
  - `process_run_is_refused_without_a_grant`: unit test of the `process::Host` impl with `processes: None` → `Err(RunError::Refused)`.
  Keep the existing p1 tests in `tests/run.rs` that do not use `process_run`; delete the ones that do.
- [ ] **Step 2: Run** `GOOEY_PLAYER_WASM=… cargo test -p gooey-host`. Expected: FAIL (`run_player` missing).
- [ ] **Step 3: Implement** `player.rs` and `terminal.rs` (move `RawTerminal` from `main.rs`; add the Windows VT enable from the spike: `ENABLE_VIRTUAL_TERMINAL_INPUT` on stdin, `ENABLE_VIRTUAL_TERMINAL_PROCESSING` on stdout, `#[cfg(windows)]`). Delete the core-module `process_run` from the p1 path; `gooey-host --allow-process` is removed with it (no p1 module can import it any more). <!-- symbols: not-go main.rs -->
- [ ] **Step 4: Verify** `cargo fmt --all --check`, `cargo clippy --workspace --all-targets --locked -- -D warnings`, `GOOEY_PLAYER_WASM=… cargo test --workspace --locked` PASS.
- [ ] **Step 5: Commit** `feat(hosts): run the player component; gooey:host/process in WIT replaces process_run`.

### Task 4: The `gooey` binary

<!-- spec-tests: planned -->

**Files:**
- Create: `hosts/rust/gooey/Cargo.toml` (binary `gooey`), `hosts/rust/gooey/src/main.rs`, `hosts/rust/gooey/src/args.rs`, `hosts/rust/gooey/tests/cli.rs`
- Modify: `hosts/rust/Cargo.toml` (member)

**Interfaces:**
- Consumes: Task 3's `run_player`, `terminal`; `GOOEY_PLAYER_WASM` at build time (`include_bytes!(env!("GOOEY_PLAYER_WASM"))`; a `build.rs` fails with a message naming `hosts/player/build.sh` when it is unset).
- Produces: `gooey [--allow-process] FILE.gooey`, `gooey --check FILE.gooey`, `gooey --version`. Exit codes: the app's code; 1 for a load error; 2 for a usage error, a missing file or no terminal.
- `fn args::parse(argv: &[String]) -> Result<Cmd, Usage>` and `fn args::document(path: &Path) -> Result<(PathBuf /*dir*/, String /*guest path "/name"*/), Usage>` (canonicalizes; a directory or a missing file is a `Usage` error naming the path).

- [ ] **Step 1: Write the failing tests:** unit tests in `args.rs` for `parse` (each form above, an unknown flag, no file) and `document` (relative path, a path with spaces, a directory, a missing file); `tests/cli.rs` (needs the built binary, `env!("CARGO_BIN_EXE_gooey")`): `gooey --check ../../player/samples/hello.gooey` exits 0; `gooey ../../player/samples/hello.gooey` with stdin not a terminal exits 2 and stderr names `--check`; `gooey missing.gooey` exits 2 and stderr names the path.
- [ ] **Step 2: Run** them: FAIL (crate missing).
- [ ] **Step 3: Implement.** Order in `main`: parse → resolve the document → for a run, require a terminal on stdin and stdout (`std::io::IsTerminal`) → read the size → `RawTerminal::enter()` → `run_player` (env `COLUMNS`, `LINES`, `TERM`; `--allow-process` gives the terminal `Handoff` and the paused stdin from `tty`) → exit. `--check` skips the terminal entirely.
- [ ] **Step 4: Verify** the tests PASS; then by hand in tmux: `gooey hosts/player/samples/hello.gooey` draws, typing in the field updates `hello, …`, the button reads `notes.txt`, ctrl+c exits and leaves the shell usable.
- [ ] **Step 5: Commit** `feat(hosts): gooey — run a .gooey document in this terminal`.

### Task 5: CI builds and the standalone binaries

**Files:**
- Modify: `.github/workflows/ci.yml` (the `rust` job; a `gooey-binaries` job)

**Interfaces:**
- Consumes: `hosts/player/build.sh`, the `gooey` crate.

- [ ] **Step 1: The runner image's Go.** Measured 2026-12-20 in the `test` job's log (`image toolchain: go1.27.5`): the player builds with the image's Go, and the discovery matrix vets and tests `hosts/player` like any nested module. If a later image is older than 1.27.1, stop and report: the matrix would fail the module's toolchain check, and moving the pool's image is an eh-homelab/clusters change.
- [ ] **Step 2: componentize-go, pinned.** Download the v0.5.4 release asset `componentize-go-linux-amd64.tar.gz` with its sha256 pinned in the workflow (compute it once from the release), not `go install`, which fetches its binary unpinned at run time.
- [ ] **Step 3: The `rust` job** runs `hosts/player/build.sh` then fmt, clippy and the tests with `GOOEY_PLAYER_WASM` set.
- [ ] **Step 4: The `gooey-binaries` job** (`needs: rust`, same pool tier) installs Zig (pinned version and sha256) and `cargo-zigbuild` (`--locked`, pinned version), builds `gooey` for `x86_64-unknown-linux-musl` and `x86_64-pc-windows-gnu` with `RUSTFLAGS=-C target-feature=+crt-static`, checks the Linux one is static (`file` says `statically linked`) and the Windows one imports only system DLLs (`llvm-objdump -p`, from rustup's `llvm-tools`, lists no `libgcc`, `libwinpthread` or `libstdc++`), and uploads both as workflow artifacts `gooey-linux-x64` and `gooey-windows-x64`.
- [ ] **Step 5: Verify** `actionlint .github/workflows/ci.yml` clean, `go test .` (the repo's CI guards: LFS checkout, superseded runs) PASS, and the CI run on the PR is green with both artifacts present.
- [ ] **Step 6: Commit** `ci: build the player and standalone gooey binaries for Linux and Windows`.

### Task 6: Docs

**Files:**
- Modify: `hosts/README.md`, `CLAUDE.md` (Verify: the player module and its build script), `docs/ADR/001-wasm-core-and-rust-host.md` (decision 1 and Consequences: the core runs as a component built by componentize-go, exporting `wasi:cli/run`; the player module is on Go 1.27; `process_run` is gone), `docs/specs/2026-12-21-gooey-runner-design.md` (§9 step 1 done, with the PR)
- Create: a GitHub issue "cmd/browser: launch demos as a component" (the p1 `gooey-host` path lost `process_run`; the browser needs `host.SetRunner` from a component build to launch again)

- [ ] **Step 1: Write** the changes; cite files and symbols, never line numbers.
- [ ] **Step 2: Verify** `go test .` PASS (the CLAUDE.md citation tests, `TestEveryCitedSymbolResolves`).
- [ ] **Step 3: Commit** `docs: the gooey runner (milestone 1) in hosts/README, CLAUDE.md, ADR-001 and the design`.
