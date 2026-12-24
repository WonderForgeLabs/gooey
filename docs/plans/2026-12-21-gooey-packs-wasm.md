# Packs as WASM packages, milestone 1 (`str` and `sets`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A document declares `<Package Id="gooey.dev/packs/str" Mode="wasm" Source=… Digest=…>` and the `gooey` runner runs `str` (and `sets`) as a WASM component built from the same Go code as the native pack, with identical results.

**Architecture:** Each pack's logic moves into pure Go functions on text (`handlers/pure`, `strcore`, `setscore`). The native provider wraps them in computeds; a componentize-go component (`hosts/packs`) exports them as the `gooey:pack` world. The player reads `<Gooey.Packages>`, asks the host to load each pack through a new `gooey:host/packs` import, and registers a markup provider backed by it. The Rust host reads and digests the file, refuses any import beyond the Go runtime's WASI set, and runs the pack in its own fuel-, deadline- and memory-limited store.

**Tech Stack:** Go 1.27.1 or later (measured with 1.27.5), componentize-go v0.5.4, Rust 1.100.1, wasmtime 52 and wasmtime-wasi 52 (WASI 0.2.12), sha2 0.10.

**Spec:** `docs/specs/2026-12-21-gooey-packs-wasm.md` (the contract, round 3: every surface below is stated there once; this plan cites its sections and does not restate them). Design: `docs/specs/2026-12-21-packages-and-wasm-functions.md` §3, §5, §6, §7, §12.

## Global Constraints

- The contract is the spec. A task that finds a surface wrong stops and reports; it does not change a surface another task consumes.
- File ownership is exclusive: only the task whose **Files** list names a file edits it, and a file two tasks list is edited in task order. Task 0 owns every shared file: the WIT, every generated binding, `go.work`, `vendor/`, every `go.mod`/`go.sum`, `hosts/rust/Cargo.toml`, `hosts/rust/gooey-host/Cargo.toml` and `hosts/rust/Cargo.lock`.
- **This plan file is shared, and each task owns its own section and its own Review Focus rows.** A section that carries the spec-tests "planned" marker names Go tests that do not exist yet; the root guard `gooey.TestNoMarkedSectionNamesALandedTest` fails as soon as one does. So in the commit that adds its tests, each task removes the marker from its own section and from its own Review Focus subsection and writes each of its Go test names qualified by its directory name (str.TestParityCasesNative, sets.…, packs.…, each in backticks once the test exists), as `specclaims_test.go`'s `testFuncsUnder` matches them, which makes them live citations that `gooey.TestEveryCitedTestNameResolves` checks. Root `go test .` passes after every task.
- **Merge order (spec §1, Ruling 5):** `feat/gooey-packs` rebases onto `feat/gooey-web` after the Web engine integrates, re-applying this branch's linker line and fields in the conflicting files the spec lists. Until then the tasks build on `feat/gooey-packs` as it is.
- WIT: `gooey:pack@0.1.0` and `gooey:host@0.1.0`; WASI `@0.2.12` (wasmtime-wasi 52's).
- Generated bindings are never edited by hand; `hosts/player/build.sh` and `hosts/packs/build.sh` regenerate them, and CI fails on a difference.
- Tools: `export PATH=$HOME/.cache/componentize-go/bin:$HOME/.local/go/bin:$HOME/go/bin:$HOME/.cargo/bin:$PATH GOTOOLCHAIN=go1.27.5`. Nothing machine-wide: no `go clean -cache`, no `pkill`.
- Native behaviour of `str` and `sets` does not change: their existing test files are not edited, and they pass after every task.
- Gooey's CLAUDE.md rules hold: `go vet ./...` and `go test ./...` at the root, the nested-module discovery loop, the Rust Verify block, no line-number citations, cite a file and a symbol.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never amend.

## Review Focus

The spec's §10 inputs. Each task owns the rows in its subsection below and makes them live in its own commit, as the Global Constraints say.

### Review Focus rows: Task 2

- A `wasm` entry whose `Id` is under a reserved prefix (`gooey.dev/handlers/str`) is a load error naming it: `markup.TestAWasmPackageUnderAReservedPrefixIsALoadError`. Two entries with one `Id`: `markup.TestADuplicatePackageIdIsALoadError`.

### Review Focus rows: Task 3

- A wasm `Id` with a native provider outside the reserved prefixes is a load error and the host sees no `Load`: `packs.TestAWasmPackageWithANativeIdIsALoadError`.
- A looping, trapping, exhausted, timed-out or disabled call renders `ERROR: fx:<Fn>: <message>`: `packs.TestAFailedCallRendersAsAnError`. A non-text result: `packs.TestANonTextResultRendersAsAnError`.

### Review Focus rows: Task 4

Rust tests (not Go, so no marker): `a_looping_call_runs_out_of_fuel_and_the_next_call_works`, `a_sleeping_call_does_not_wait`, `a_pack_that_fails_three_times_is_disabled`, `a_panic_is_trapped_with_its_stderr_line`, `an_exit_is_trapped_with_its_code`, `a_hungry_call_is_out_of_memory`, `a_wrong_digest_is_a_digest_mismatch_naming_both`, `a_missing_file_is_not_found`, `a_source_outside_the_directory_is_refused`, `a_fifo_is_not_a_regular_file`, `a_component_that_imports_a_host_interface_is_refused`, `check_imports_names_the_first_ungranted_interface`, `a_pack_over_its_call_time_is_disabled`, `a_store_count_limit_is_enforced`, `a_large_random_read_is_bounded`.

### Review Focus rows: Task 6

Rust tests: `a_panic_in_a_pack_renders_as_an_error_and_the_player_keeps_running`, `a_panic_message_with_controls_reaches_the_screen_escaped`, `a_non_text_result_renders_as_an_error_through_the_player`, `a_digest_mismatch_fails_the_check_with_exit_one`, `a_native_id_fails_the_check_and_loads_nothing`.

---

## File structure

```
hosts/wit/deps/gooey-pack/pack.wit    gooey:pack@0.1.0, spec §3 (Task 0)
hosts/wit/packs.wit                   gooey:host/packs, spec §5 (Task 0)
hosts/wit/world.wit                   + import packs (Task 0)
hosts/player/wit/**                   regenerated bindings (Task 0)
hosts/packs/**                        the pack module: build.sh, packrt, export body, str/sets/fixture mains (Task 0)
handlers/pure/pure.go                 Arg, Pack (Task 0)
handlers/pure/purenative/             the native adapter (Task 1)
handlers/str/strcore/, handlers/sets/setscore/   the pure cores (Task 0 stub, Task 1)
handlers/{str,sets}/testdata/parity.json, parity_test.go   shared cases, native leg (Task 0)
markup/packages.go, markup/markup.go  PackageDecl, Packages, LoadedPackages (Task 0 stub, Task 2)
markup/resources.go, markup/usercontrol.go   the root slot and the control/include refusal (Task 2)
hosts/player/packs/                   the player's packs provider (Task 0 types, Task 3)
hosts/player/load/load.go             Document/Check/Snapshot/ParseSize (Task 0 signatures, Task 3)
hosts/rust/gooey-host/src/packs.rs    PackHost (Task 0 types, Task 4)
.github/workflows/ci.yml              (Task 5)
hosts/rust/gooey-host/tests/parity.rs, hosts/packs/testdata/, hosts/player/load/parity_test.go, docs   (Task 6)
```

Order: Task 0 first; Tasks 1–5 in parallel (disjoint files; Task 2 edits `markup/markup.go` after Task 0); Task 6 last.

### Task 0: The surfaces as code, the pack runtime and the shared fixtures

**Files:**
- Create: `hosts/wit/deps/gooey-pack/pack.wit`, `hosts/wit/packs.wit` (spec §3, §5, verbatim)
- Modify: `hosts/wit/world.wit` (`import packs;`, first in `world player`)
- Regenerate: `hosts/player/wit/**` (run `hosts/player/build.sh`)
- Create: `hosts/packs/go.mod`, `hosts/packs/go.sum`, `hosts/packs/build.sh`, `hosts/packs/wit/**` (generated), `hosts/packs/wit/exports/export_gooey_pack_functions/functions.go`, `hosts/packs/packrt/packrt.go`, `hosts/packs/packrt/packrt_test.go`, `hosts/packs/str/main.go`, `hosts/packs/sets/main.go`, `hosts/packs/fixture/main.go`
- Modify: `go.work` (`./hosts/packs`), `vendor/` (`go work vendor`)
- Modify: `.gitignore` (`hosts/packs/target/`, where `build.sh` writes when `OUT` is unset)
- Modify: `markup/boundaryfields_test.go` (`LoadedPackages` withheld in `boundaryPartition` and `rowPartition`, with a probe at each seam) and `docs/markup-reference.md` (the partition paragraph's withheld half names it); both guards fail on a new `Context` field
- Modify: this plan's Task 4 section (the bare Rust file name spelled as its path, `hosts/rust/gooey-host/src/packs.rs`, because `TestEveryCitedSymbolResolves` reads it as a symbol of the new Go package `packs`)
- Create: `handlers/pure/pure.go`, `handlers/str/strcore/strcore.go` (stub), `handlers/sets/setscore/setscore.go` (stub)
- Create: `handlers/str/testdata/parity.json`, `handlers/str/parity_test.go`, `handlers/sets/testdata/parity.json`, `handlers/sets/parity_test.go`
- Create: `markup/packages.go` (stub); Modify: `markup/markup.go` (the Context field)
- Create: `hosts/player/packs/packs.go` (types, stub `Register`)
- Modify: `hosts/player/load/load.go`, `hosts/player/load/load_test.go`, `hosts/player/wit/exports/export_wasi_cli_run/run.go` (the new `host` argument, passed `nil`)
- Modify: `hosts/rust/Cargo.toml` (`sha2 = "0.10"`, `wasmtime-wasi-io = "52"` and `serde_json = "1"` in `[workspace.dependencies]`), `hosts/rust/gooey-host/Cargo.toml` (`sha2.workspace = true`, `wasmtime-wasi-io.workspace = true`: the sync bindings link `wasi:io/error` through `wasmtime_wasi_io::bindings`, which wasmtime-wasi does not re-export; the crate is already in `Cargo.lock` through wasmtime-wasi; and `[dev-dependencies] serde_json.workspace = true` for Task 6's `hosts/rust/gooey-host/tests/parity.rs`, which reads the parity cases and cannot add a dependency under `--locked`; 1.0.157 is already in `Cargo.lock`), `hosts/rust/Cargo.lock`
- Create: `hosts/rust/gooey-host/src/packs.rs` (types and stub bodies); Modify: `hosts/rust/gooey-host/src/lib.rs`, `hosts/rust/gooey-host/src/player.rs`, `hosts/rust/gooey/src/main.rs`, every `PlayerOptions { … }` literal under `hosts/rust/*/tests/`
- This plan: this section

**Interfaces:**
- Produces the WIT of spec §3 and §5, exactly.
- Produces, Go, root module:
  - `handlers/pure`: `type Arg struct { Literal bool; Text, Path string }`, `type Pack struct { Names []string; Check func(fn string, args []Arg) error; Eval func(fn string, args []string) (string, error) }` (spec §8.1).
  - `handlers/str/strcore` and `handlers/sets/setscore`: `var Pack pure.Pack`, a stub with one name (`Stub`) whose `Check` and `Eval` return the error `strcore: not built (plan Task 1)` (setscore likewise). Task 1 replaces both files.
  - `markup/packages.go`: `type PackageDecl struct { ID, Mode, Source, Digest string }`; `func Packages(src []byte) ([]PackageDecl, error)` returning `nil, nil` until Task 2. `markup/markup.go`: `Context` gains `LoadedPackages map[string]PackageDecl` (spec §6.1: each package loaded this run, as first declared), unread until Task 2.
- Produces, Go, `hosts/player/packs`: the types and `Host` of spec §8.4, final; `Register(h Host, dir string, decls []PackageDecl) (map[string]PackageDecl, error)` stubbed to return an empty map when no decl is `wasm`, and the error `packs: not built (plan Task 3)` otherwise.
- Produces, Go, `hosts/player/load`: `Document(fsys fs.FS, name string, disp *gooey.Dispatcher, host packs.Host)` and `Check(fsys fs.FS, name string, host packs.Host) error` (the new last argument unused until Task 3); callers pass `nil`.
- Produces, Go, `hosts/packs` (module `github.com/WonderForgeLabs/gooey/hosts/packs`, `go 1.27.1`, requiring `github.com/WonderForgeLabs/gooey` at the pinned pseudo-version `hosts/player/go.mod` requires, and `go.bytecodealliance.org/pkg v0.4.1`, with `replace … => ../..`): `packrt` exactly as spec §8.3, implemented; the export body forwarding `Describe`, `Check`, `Call` to it with generated-type conversion; the mains; `build.sh` as spec §8.3 (each pack built from its own directory with `-d ../../wit`).
- Produces, the fixture pack (`hosts/packs/fixture/main.go`, registered with `packrt.Register`), functions and behaviour (the tests call its prefix `fx`):
  - `Echo` (value): the argument texts joined with `,`.
  - `Picky` (value): `Check` fails for any bound argument with `Picky takes literals only, got .<path>`; `Call` returns `picky`.
  - `Wordy` (value): `Check` fails with a message of 4,096 `w`s.
  - `Number` (value): returns `Value{Kind: KindInt, Int: 7}`.
  - `Big` (value): returns 2 MiB of `x`. `Mojibake` (value): returns the string `"\xff"`.
  - `Shout` (event): `strings.ToUpper` of its first argument.
  - `Loop` (value): `for {}`. `Sleep` (value): `time.Sleep(time.Hour)`, then `slept`. `Panic` (value): writes to a nil map. `PanicControls` (value): panics with `"\x1b[2J\rforged"`. `Hungry` (value): appends 1 MiB slices to a package-level slice forever. `Exit` (value): `os.Exit(3)`. `Random` (value): reads 1 MiB with `crypto/rand.Read`, then `random`.
- Produces, Rust (`hosts/rust/gooey-host/src/packs.rs`): every public item of spec §7.1, with the `PackLimits`/`PackPolicy` defaults, `RUNTIME_IMPORTS` (spec §7.3's list), `TYPES_IMPORT` and `ImportProblem` final; `check_imports` implemented (spec §7.2 step 9); `PackHost::new` storing its arguments; the three `Host` methods returning `LoadError::Refused("not built (plan Task 4)")` and `CallFailure::NotLoaded(id)`. The pack-world `bindgen!` of spec §7.1 lives in this file as `mod pack`. `PlayerOptions` gains `pub packs: PackPolicy`; `run_player` builds the `PackHost` and links `gooey::host::packs` and `gooey::host::process` with their per-interface `add_to_linker`; `lib.rs` exports `pub mod packs` and re-exports `PackPolicy`, `PackLimits`. Every `PlayerOptions` literal passes `packs: PackPolicy::default()`.
- Produces the shared case files, schema spec §9, with these cases (`B(path, text)` bound, `L(text)` literal; values measured 2026-12-21 from today's native providers):
  - `handlers/str/testdata/parity.json`: Upper `B(A,héllo)` → `HÉLLO`; Lower `B(A,ÀB)` → `àb`; Trim `B(A,␠␠a b␠␠)` → `a b`; Replace `B(A,a-b-a) L(a) L(x)` → `x-b-x`; Join `L(/) L(x) B(A,)` → `x/`; Default `B(A,) L(none)` → `none`; Default `B(A,set) L(none)` → `set`; Pad `B(A,日本) L(6)` → `日本␠␠`; Pad `B(A,abcdefgh) L(4)` → `abcdefgh`; Truncate `B(A,hello world) L(6)` → `hello…`; Truncate `B(A,日本語) L(4)` → `日…`; Truncate `B(A,abc) L(1)` → `…`; load errors: Pad `B(A,x) B(W,6)` → `Pad width must be a backtick literal, not .W — a width is load-time configuration, resolved when the page loads`; Pad `B(A,x) L(x)` → ``Pad width `x` is not an integer``; Truncate `B(A,x) L(0)` → `Truncate width must be at least 1, got 0`; Upper `B(A,x) L(y)` → `Upper takes 1 argument, got 2`; Replace `B(A,x)` → `Replace takes 3 arguments (the text, the old substring, the new one), got 1`; Join `L(/)` → `Join takes a separator and at least one value, got 1 argument(s)`; Nope `()` → `unknown function "Nope"; str provides: Upper, Lower, Trim, Replace, Join, Default, Pad, Truncate`.
  - `handlers/sets/testdata/parity.json`: Concat `L(Hover Nav) B(A,Nav,Text)` → `Focus Alpha Numeric Punct Space Nav Hover`; Concat `B(A,)` → empty; Without `L(All) L(Start)` → `Focus Alpha Numeric Punct Space Nav Edit Escape Chords Bindings Mnemonics Pointer Hover`; When `B(C,false) L(Pointer)` → empty; When `B(C,true) L(Pointer) L(Hover)` → `Pointer Hover`; Group `L(Text)` → `Focus Alpha Numeric Punct Space`; Group `B(G,Nope)` → empty; Has `B(A,Hover Nav) L(Nav)` → `true`; Has `L(Text) L(Nope)` → `false`; load errors: Group `L(Nope)` → `unknown group "Nope"; the groups are: All, Keys, Mouse, None, Text`; Concat `()` → `Concat takes at least one set, got 0`; Without `L(All)` → `Without takes a set and at least one set to remove, got 1 argument(s)`; When `B(C,true)` → `When takes a condition and at least one set, got 1 argument(s)`; Has `L(Nav)` → `Has takes 2 arguments (the set and a name), got 1`; Nope `()` → `unknown function "Nope"; sets provides: Concat, Without, When, Group, Has`.

- [x] **Step 1: The WIT.** Write both files and the world line. Check: `wasm-tools component wit hosts/wit` prints `world player` with `import gooey:pack/types@0.1.0;`, `import packs;`, `import process;`.
- [x] **Step 2: The native legs first.** Write `str.TestParityCasesNative` in `handlers/str/parity_test.go` (package `strhandlers_test`) and `sets.TestParityCasesNative` in `handlers/sets/parity_test.go` (package `sethandlers_test`): read `testdata/parity.json`; per case (a subtest named by the case), register the pack's provider, build `<Gooey xmlns:ns="URI"><Text>[{{ns:Fn args}}]</Text></Gooey>` with each bound argument as `prop.NewSource(text)` in `Context.Values`, compose 120×1 with `gooey.NewComposer`, and assert `strings.TrimRight(render.RowText(cells, 0), " ")` equals `"[" + want + "]"`; for a `load_error` case assert `markup.Build`'s error contains it. Also assert the file holds at least one case of each kind and that every string in it is valid UTF-8. The packages' existing test files already declare helpers (`grant`, `load`, `paint` in str's), so the new file's helpers are named `parity…`. Run `go test ./handlers/str ./handlers/sets -run TestParityCasesNative`: PASS against today's providers (that is what makes the cases the native truth).
- [x] **Step 3: The Go stubs and signatures** listed above; `go vet ./...` at the root and in `hosts/player` clean; `go test ./hosts/player/...` (in its module) PASS.
- [x] **Step 4: packrt, test first.** `hosts/packs/packrt/packrt_test.go` with a fake `Impl`: `packrt.TestDescribeListsEveryFunction` (`FromPure` of a two-name `pure.Pack` describes both with `Value` true, `Event` false); `packrt.TestRegisterRefusesAnImplWithNoFunction` (panics); `packrt.TestCheckClassifiesAnUnlistedFunctionAsUnknown` (an `Impl.Check` error for an unlisted name is `UnknownFunction` with the same message, a nil for an unlisted name is `UnknownFunction` `unknown function "Nope"`; an error for a listed name is `BadArguments`); `packrt.TestCheckPassesShapesAsArgs` (`Shape{Literal: false, Text: "W"}` reaches `Impl.Check` as `pure.Arg{Path: "W"}`, a literal as `pure.Arg{Literal: true, Text: …}`); `packrt.TestCallOfAnUnlistedFunctionIsUnknown` (the message is `Impl.Check`'s for that name); `packrt.TestCallRefusesANonTextArgument` (an int argument → `BadArguments` `argument 2 is int; this pack takes text`); `packrt.TestCallWrapsAnErrorAsFailed`; a result of any kind but text or int → `Failed` (since replaced: every kind crosses, `packrt.TestCallTakesTheKindsAFunctionSays`). Run `cd hosts/packs && go test ./packrt`: FAIL, then implement, then PASS.
- [x] **Step 5: The module and its build.** `go.work` entry, `go work vendor`, `hosts/packs/build.sh`, the export body, the mains, the fixture. Check: `OUT=$PWD/target hosts/packs/build.sh` writes `str.wasm`, `sets.wasm`, `fixture.wasm` and `digests.txt`; `wasm-tools component wit target/fixture.wasm` shows `export gooey:pack/functions@0.1.0` and only spec §2's imports; a second run leaves `git status hosts/packs/wit` clean; `GOOS=wasip1 GOARCH=wasm go vet $(go list ./hosts/packs/... | grep -v -e /wit/imports/ -e /wit/exports/wit_exports)` clean (measured 2026-12-22: the generated `wit/exports/wit_exports` trips vet's `unsafeptr` check as the generated imports do, so it is excluded too, here and in Task 5's vet line).
- [x] **Step 6: The player's bindings.** `OUT=$PWD/target hosts/player/build.sh`; commit the regenerated `hosts/player/wit` (new `imports/gooey_host_packs`, `imports/gooey_pack_types`).
- [x] **Step 7: Rust.** The `hosts/rust/gooey-host/src/packs.rs` surface, the `player.rs` wiring, the literal sites, and both `Cargo.toml` files; one `cargo build --offline --tests` adds `sha2`, `wasmtime-wasi-io` and `serde_json` to gooey-host's entry in `Cargo.lock`, and every later command takes `--locked`. Check from `hosts/rust`: `cargo fmt --all --check`, `cargo clippy --workspace --all-targets --locked -- -D warnings`, `GOOEY_PLAYER_WASM=… cargo test --workspace --locked` PASS (the player tests still pass: `--check` of the sample loads no package).
- [x] **Step 8: Verify the tree.** Root `go vet ./...`, `go test ./...`; the CLAUDE.md nested-module loop prints `all nested modules green`; `go list -f '{{.Dir}}' go.bytecodealliance.org/pkg/wit/types` prints a path under `vendor/`.
- [x] **Step 9: Make this section's citations live** (Global Constraints) and **commit** `feat(packs): the gooey:pack and gooey:host/packs contract as code, the pack runtime, and the parity cases`.

### Task 1: The pure cores of `str` and `sets`, and the native adapter

**Files:**
- Create: `handlers/pure/purenative/purenative.go`, `handlers/pure/purenative/purenative_test.go`, `handlers/str/strcore/strcore_test.go`, `handlers/sets/setscore/setscore_test.go`
- Modify (replace the stubs): `handlers/str/strcore/strcore.go`, `handlers/sets/setscore/setscore.go`
- Modify: `handlers/str/str.go`, `handlers/sets/sets.go` (become forwards)
- This plan: this section

**Interfaces:**
- Consumes: Task 0's `pure.Arg`, `pure.Pack`; the parity cases and native legs.
- Produces: `strcore.Pack`, `setscore.Pack` (spec §8.1); `func Values(p pure.Pack) markup.ValueProvider` in `purenative` (spec §8.2). `strcore` exports the `Name…` constants, `AllNames()`, `Ellipsis`, `Check`, `Eval`; `setscore` the `Name…` constants, `AllNames()`, `Split`, `Canonical`, `GroupNames`, `Check`, `Eval`. `handlers/str` and `handlers/sets` keep every exported name they have today, forwarding to these.

- [x] **Step 1: Write the failing tests.**
  - `purenative_test.go`: `purenative.TestValuesReturnsCheckErrorsAtLoad` (a `Pack` whose `Check` fails → `markup.Build` fails with that text); `purenative.TestValuesReadsEveryArgumentBeforeEval` (an `Eval` that returns `args[0]` only; set the SECOND argument's source, and the computed re-evaluates — count `Eval` calls, want 2 after one `Set`); `purenative.TestValuesRendersAnEvalErrorAsText` (an `Eval` error `boom` under prefix `x`, function `F` → the text `ERROR: x:F: boom`); `purenative.TestValuesPassesLiteralsAndPaths` (`Check` sees `pure.Arg{Literal: true, Text: "6"}` and `pure.Arg{Path: "Name"}`).
  - `strcore_test.go`: `strcore.TestStrcoreNamesAreTheInventory` (`Pack.Names` equals `AllNames()` and `strhandlers.AllNames()`); `strcore.TestStrcoreEvalIsTotalAfterCheck` (for every parity case with `want`, `Check` passes and `Eval` of the argument texts gives `want`).
  - `setscore_test.go`: `setscore.TestSetscoreNamesAreTheInventory`, `setscore.TestSetscoreEvalIsTotalAfterCheck`, same shape.
  Run `go test ./handlers/...`: FAIL (stub errors, missing `Values`).
- [x] **Step 2: Implement.** Move each function's logic and its error text unchanged into `Check` (arity, literal-only width, the width parse, a literal group name, unknown functions with the inventory list) and `Eval` (the body that ran inside the computed; `Pad`/`Truncate` re-parse the width). `strcore` imports `render`; `setscore` imports the root `gooey` package. Then `strhandlers.Provider.NewValue` and `sethandlers.Provider.NewValue` return `purenative.Values(…Pack).NewValue(c)`.
- [x] **Step 3: Verify.** `go test ./handlers/... ./markup/...` PASS, the existing str and sets suites and both native parity legs among them; `go vet ./...` clean; `cd hosts/packs && OUT=$PWD/target ./build.sh` still builds; root `go test .` PASS.
- [x] **Step 4: Make this section's citations live** and **commit** `refactor(handlers): str and sets as pure cores; the native providers wrap them`.

### Task 2: `<Gooey.Packages>` in markup

**Files:**
- Modify (replace the stub): `markup/packages.go`
- Modify (after Task 0): `markup/markup.go` (the page's build applies spec §6.1's rules and reads `Context.LoadedPackages`; `parseDocument` serves pages, includes and controls alike, so the page-only rules hang off the page's build)
- Modify: `markup/resources.go` (`rootResources` accepts `Packages`, leaves it to `packages.go`, and names both slots in its error), `markup/resources_test.go` (the root-slot row of its resource load-error table takes the new message), `markup/usercontrol.go` (a control or include file with the block is refused)
- Modify: `docs/markup-reference.md` (the sentence "`<Gooey.Resources>` is the root's only property element" becomes "the root's property elements are `<Gooey.Resources>` and `<Gooey.Packages>`", and a `<Gooey.Packages>` paragraph: the elements and attributes of spec §6.1, with a link to the spec)
- Create: `markup/packages_test.go`
- This plan: this section and "Review Focus rows: Task 2"

**Interfaces:**
- Consumes: Task 0's `PackageDecl`, `Context.LoadedPackages`.
- Produces: `markup.Packages(src)` applying every spec §6.1 rule that needs no registry (the reserved prefixes among them), and the page's build applying them again, checking each `native` entry against both registries, and refusing a `wasm` entry whose `Id` is not in `Context.LoadedPackages` or whose `Source` or `Digest` differs from it. Every message is spec §6.2's markup table, verbatim.

- [x] **Step 1: Write the failing tests** (package `markup_test`; pages paint at 80 columns or more):
  - `markup.TestPackagesReadsEachPackage`: two entries (wasm with Source/Digest, native) → two decls in order, `Mode` `native` when absent.
  - `markup.TestPackagesRefusesEachBadEntry`: a table with one row per spec §6.2 markup row that needs no registry; each asserts `markup.Packages(src)` and `markup.Build` fail with an error containing that row's message. It includes scheme-like Sources (`data:x`, `a+b:x`), text in either element, and whitespace that is allowed.
  - `markup.TestADuplicatePackageIdIsALoadError`.
  - `markup.TestAWasmPackageUnderAReservedPrefixIsALoadError`: `gooey.dev/handlers/str` and `wonderforge.io/gooey/serve` as `wasm` Ids.
  - `markup.TestAPackageNoNamespaceNamesIsALoadError`.
  - `markup.TestANativePackageTheHostLacksIsALoadError`: a `native` entry for `acme:none` with no provider.
  - `markup.TestAWasmPackageTheHostDidNotLoadIsALoadError`: no `LoadedPackages` → the message; with the `Id` in it and a value provider registered for it → the page builds.
  - `markup.TestANativePackageBuildsAsWithoutTheBlock`: `Mode="native"` for a registered native provider builds and paints the same text as the page without the block.
  - `markup.TestAControlFileMayNotDeclarePackages`: an include and a UserControl file with the block each fail with its message.
  - `markup.TestAnIncludeReachesAPageDeclaredPackage`: the page declares `acme:a` (in `LoadedPackages`, a value provider registered); an include with its own `xmlns:a="acme:a"` and no block uses `{{a:F}}` and builds.
  - `markup.TestAChangedPackageIsALoadError`: `LoadedPackages` holds `acme:a` with `Source` `a.wasm`; a page declaring it with `Source` `b.wasm` (and one with another `Digest`) fails with spec §6.2's "packages changed" message.
  - `markup.TestTheFirstFaultInRowOrderIsReported` (Ruling 7): one row for each pair of faults that are adjacent in spec §6.2's row order and that one entry, or the block, can hold; each row wants the earlier fault. It includes a control file's block.
  - `markup.TestAReservedPrefixLookalikeIsALoadError` (Rulings 8 and 9): a wasm Id that contains a reserved prefix anywhere once its case is folded (`Gooey.dev/handlers/str`, `https://gooey.dev/handlers/str`, `https://u@gooey.dev/handlers/x`, `acme:mirror/gooey.dev/handlers/x`, …) is refused with the reserved-prefix message; an Id outside the prefixes still reads.
  - `markup.TestAnotherRootPropertyElementNamesBothSlots`: `<Gooey.Nope>` fails with `<Gooey> does not accept the property element <Gooey.Nope>; the root's slots are <Gooey.Resources> and <Gooey.Packages>`.
  Run `go test ./markup -run 'Package|RootProperty|ControlFile|Include|ResourceLoadErrors'`: FAIL.
- [x] **Step 2: Implement** with the parse `markup.Declarations` uses (`parseDocument`), reading the root's `Packages` slot.
- [x] **Step 3: Verify** `go test ./markup/...` and root `go test ./...` PASS (the root suite checks `docs/markup-reference.md`'s citations); `go vet ./...` clean.
- [x] **Step 4: Make this section's and its Review Focus rows' citations live** and **commit** `feat(markup): <Gooey.Packages> declares native and wasm packages`.

### Task 3: The player's packs provider, the wasip1 import, and `--snapshot`

**Files:**
- Modify (replace the stub): `hosts/player/packs/packs.go`
- Create: `hosts/player/packs/provider.go`, `hosts/player/packs/packs_test.go`, `hosts/player/wit/exports/export_wasi_cli_run/packs.go` (wasip1)
- Modify: `hosts/player/load/load.go`, `hosts/player/load/load_test.go`, `hosts/player/wit/exports/export_wasi_cli_run/run.go`
- This plan: this section and "Review Focus rows: Task 3"

**Interfaces:**
- Consumes: Task 0's `packs` types and `Host` (`(*LoadError).Error()` is spec §5's `<message>` less its source: for `LoadDigestMismatch` and `LoadForbiddenImport` the text that follows `<source> `, for the other kinds the whole `<message>`; `Register` composes `package "<id>" (<Source>): …` from it), `PackageDecl`, `Context.LoadedPackages`, the generated `gooey_host_packs` binding; `markup.Packages(src)` (a stub returning nothing until Task 2 lands; every test here builds decls by hand and pages without a block).
- Produces: `packs.Register` (spec §8.4: its Ruling 2 and Ruling 6 checks before any `Load`, `path.Join(dir, Source)`, the run's record of loaded packages); the value and handler providers of spec §6.2 (messages from spec §4 and §6.2's player table); `type witHost struct{}` implementing `packs.Host` over the binding; `load.Document`/`load.Check` in spec §8.4's order (a)–(d); `load.Snapshot(fsys fs.FS, name string, host packs.Host, cols, rows int) (string, error)`; `load.ParseSize(s string) (cols, rows int, err error)`; `packs.Forget`, which removes the providers `Register` registered (step (a)); the argv grammar and usage of spec §8.4, every mode passing `witHost{}`.

- [x] **Step 1: Write the failing tests** (`packs_test.go`, a fake `Host` in the test file whose functions are Go closures and which records every call; pages paint at 80 columns; the registries are process-wide, so each test revokes every provider it or `Register` registered in `t.Cleanup` and uses Ids of its own):
  - `packs.TestRegisterLoadsEachWasmPackage`: decls wasm `acme:a`, native `acme:b` → one `Load("acme:a", source, digest)`, the returned set is `{acme:a: true}`.
  - `packs.TestRegisterReusesAPackageThisRunLoaded`: a second `Register` with the same `acme:a` decl makes no second `Load` and registers the same functions; `packs.TestRegisterRefusesAChangedPackage`: then a decl for `acme:a` with another `Source` (and one with another `Digest`) → spec §6.2's player "packages changed" message, and no `Load`.
  - `packs.TestSourceIsJoinedToTheDocumentsDirectory`: `dir` `sub`, `Source` `packs/a.wasm` → `Load` gets `sub/packs/a.wasm`; `dir` `.` → `packs/a.wasm`.
  - `packs.TestAWasmPackageWithANativeIdIsALoadError`: with a native value provider registered for `acme:native`, a wasm decl for it → spec §6.2's player message, and the fake saw no `Load` for any decl.
  - `packs.TestALoadErrorNamesThePackage`: one subtest per spec §5 player-message row, e.g. `*LoadError{Kind: LoadDigestMismatch, Declared: "sha256:aa…", Actual: "sha256:bb…"}` → `package "acme:a" (a.wasm): a.wasm has digest sha256:bb…; the document says sha256:aa…`, and `LoadForbiddenImport` with `wasi:sockets/tcp@0.2.12` → `… a.wasm imports wasi:sockets/tcp@0.2.12, which this host does not grant a pack`.
  - `packs.TestCheckRunsAtLoad`: the fake's `Check` returns `*Failure{Kind: FailPack, Message: "Picky takes literals only, got .X"}` → `markup.Build` fails containing `markup: {{fx:Picky …}}: Picky takes literals only, got .X`; `Check` received `[]Shape{{Literal: false, Text: "X"}}`.
  - `packs.TestValueCallsAreComputedOverEveryArgument`: `{{fx:Echo .A .B}}` paints `1,2`; after `B.Set("3")` and a frame, `1,3`; the fake's `Call` got `[]Value{{KindText,"1"},{KindText,"3"}}`.
  - `packs.TestAnInvalidUTF8ArgumentIsSentAsValidText`: a bound `"a\xffb"` reaches `Call` as `"a\uFFFDb"` (the replacement character).
  - `packs.TestAFailedCallRendersAsAnError`: one subtest per spec §4 call-time row (the fake's `Call` returns each `*Failure` kind) → the painted text is `ERROR: fx:Loop: <message>` with §4's message.
  - `packs.TestANonTextResultRendersAsAnError`: `Call` returns `Value{Kind: KindInt}` → `ERROR: fx:Number: the pack returned int; markup takes text` (since: an int shows as text, and an image is what cannot).
  - `packs.TestAnEventFunctionDeliversItsResult`: `Click="{{fx:Shout .A | into .Out}}"`, invoke the Button's command, drain the dispatcher → `Out` is the fake's result.
  - `packs.TestAValueSiteOfAnEventFunctionIsALoadError` and `packs.TestAnEventSiteOfAValueFunctionIsALoadError`: spec §6.2's player messages.
  - Review round 1 (Ruling 10, Forget, escaping): `packs.TestASinglePositionPackGetsThePlayersMessage` (an event site of a value-only pack, and a value site of an event-only pack, get spec §6.2's player messages); `packs.TestAnUnlistedFunctionReachesCheck` (in either position, the pack's unknown-function message); `packs.TestRegisterForgetsTheLastRegistersProviders`; `packs.TestEscapeControlsWritesEachControlAsAnEscape` and `packs.TestPackAndHostTextIsEscapedInMessages` (an ESC, a BEL, U+009B and DEL in a pack's message and in a `LoadError` come out as `\x1b`, `\x07`, `\u009b`, `\x7f`). Round 2: a lone invalid byte (0x9B, 0xFF) is escaped as `\xNN` too, and `packs.TestRegisterEscapesTheIdAndSourceInItsErrors` (the native-Id and "packages changed" errors escape the Id).
  In `load_test.go`: `load.TestSnapshotRendersTheFirstFrame` (the sample `hello.gooey` at 40×6: the snapshot's first line equals `render.RowText` of the composed frame, right-trimmed, and it ends in one newline); `load.TestParseSize` (`40x6` → 40, 6; `0x6`, `1001x6`, `40`, `x6`, `40x6x1` → spec §8.4's error).
  Run `cd hosts/player && go test ./...`: FAIL.
- [x] **Step 2: Implement** `Register`, the providers (each argument read with `Arg.String()` and `strings.ToValidUTF8` before `Host.Call`; an event site calls on the UI goroutine and `Target.Deliver`s), the load changes, `Snapshot`, `ParseSize`, the wasip1 `witHost` (generated type ↔ `packs` type, nothing else), and the argv grammar in `run.go`.
- [x] **Step 3: Verify** `cd hosts/player && go vet ./... && go test ./...` PASS; `OUT=$PWD/target ./build.sh` builds; `GOOS=wasip1 GOARCH=wasm go vet $(go list ./... | grep -v /wit/imports/)` clean; root `go test .` PASS.
- [x] **Step 4: Make this section's and its Review Focus rows' citations live** and **commit** `feat(player): wasm packages through gooey:host/packs, as markup providers; --snapshot`.

### Task 4: The Rust host loads, limits and calls packs

**Files:**
- Modify (replace the stub bodies): `hosts/rust/gooey-host/src/packs.rs`
- Create: `hosts/rust/gooey-host/tests/packs.rs`

**Interfaces:**
- Consumes: Task 0's surface in `hosts/rust/gooey-host/src/packs.rs`; `GOOEY_PACKS_DIR` (`str.wasm`, `sets.wasm`, `fixture.wasm`, from `hosts/packs/build.sh`) and `GOOEY_PLAYER_WASM`. Each test skips with a printed note when its file's variable is unset, and fails instead when `CI` is set (spec §9).
- Produces: spec §7.2–§7.4, every `load-error` string of spec §6.2's host table and every `call-failure` of spec §5.

- [ ] **Step 1: Write the failing tests.** A helper copies a component into a fresh temp directory as `p.wasm`, computes its `sha256:<hex>` with `sha2`, and builds `PackHost::new(dir, PackPolicy::default())`.
  - Unit, in `hosts/rust/gooey-host/src/packs.rs`: `check_imports_names_the_first_ungranted_interface` (`["wasi:cli/stdout@0.2.12", "wasi:sockets/tcp@0.2.12", "gooey:host/process@0.1.0"]` → `Forbidden("wasi:sockets/tcp@0.2.12")`; `gooey:pack/types@0.1.0` and every `RUNTIME_IMPORTS` name at `@0.2.3` → `None`; `gooey:pack/types@0.2.0` → `OtherContract("0.2.0")`; `gooey:pack/functions@0.1.0`, `wasi:cli/stdout@0.3.0` and a bare `wasi:cli/stdout` → `Forbidden`); `classify_maps_each_failure` (`Trap::OutOfFuel`, `Trap::Interrupt`, a trap after a refused growth, an `I32Exit(3)`, another error → the spec §7.4 cases); `describe_rules_refuse_each_bad_list` (the validation over names and positions: each spec §6.2 `describe` rule); `messages_are_cut_at_a_char_boundary` (a 2,000-byte message of `é` → at most 1,024 bytes plus the ellipsis, valid UTF-8, ending `…`).
  - `the_limits_admit_every_built_pack`: `str`, `sets` and `fixture` load under `PackLimits::default()`; for each of `instances`, `memories` and `tables`, lowering the limit one at a time from the default finds the smallest value each pack loads under, and each default is at least twice that (record the values in the commit message).
  - `a_store_count_limit_is_enforced`: `instances: 1` → `Invalid` with spec §6.2's "needs more than 1 instances to start" string; the same for `memories: 0` and `tables: 0`.
  - `loads_the_fixture_and_describes_it`: `load` → the fixture's functions, `Shout` with `EVENT` only, the rest `VALUE` only; `call("fx", "Echo", [text a, text b])` → `text("a,b")`.
  - `check_errors_come_back_as_the_packs_own`: `check("fx", "Picky", [bound("X")])` → `Pack(BadArguments("Picky takes literals only, got .X"))`; `Wordy` → its message cut to `message_bytes`.
  - `a_wrong_digest_is_a_digest_mismatch_naming_both`: `DigestMismatch { declared, actual }` with the real digest as `actual`; `a_malformed_digest_is_invalid` (`sha256:ABC`).
  - `a_missing_file_is_not_found`; `a_non_component_file_is_invalid` (a file of `not wasm`); `a_too_large_file_is_invalid` (`component_bytes: 8`).
  - `a_source_outside_the_directory_is_refused`: `../p.wasm`, `/p.wasm`, `//p.wasm`, `a//p.wasm`, `./p.wasm`, `a/../p.wasm` → `Refused` with the "must be a path relative to the document's root" string, and (unix) a symlink in the directory to a pack outside it → `Refused` with the "must name a file inside the document's root" string.
  - `a_fifo_is_not_a_regular_file` (unix, `libc::mkfifo`): `Invalid("p.wasm is not a regular file")`, returned without blocking.
  - `a_refused_policy_loads_nothing`: `wasm: false` → `Refused("this host does not grant WASM packages")`.
  - `too_many_packages_are_invalid`: `packages: 2`, a third `load` → `Invalid("a document may load at most 2 WASM packages")`.
  - `a_pack_too_big_to_start_is_invalid`: `memory_bytes: 2 << 20` → the spec §6.2 "needs more memory" string.
  - `a_component_that_imports_a_host_interface_is_refused`: the player component as the pack → `ForbiddenImport(name)` with `name` starting `gooey:host/`.
  - `loading_the_same_id_twice_is_invalid`; `a_call_to_an_unloaded_id_is_not_loaded`.
  - `a_looping_call_runs_out_of_fuel_and_the_next_call_works`: `Loop` → `OutOfFuel`; then `Echo` → `text`.
  - `a_sleeping_call_does_not_wait`: `Sleep` → `OutOfFuel` in under 1 s of wall time.
  - `a_pack_that_fails_three_times_is_disabled`: `Loop` three times, then `Echo` → `Disabled("package \"fx\" failed 3 times and is disabled for this run")`, returned in under 10 ms.
  - `a_pack_over_its_call_time_is_disabled`: `call_time: 1 ms`, one `Loop`, then `Echo` → `Disabled` with spec §7.4's call-time string.
  - `a_panic_is_trapped_with_its_stderr_line`: `Panic` → `Trapped(m)` with `m` containing `; stderr: panic: assignment to entry in nil map`.
  - `an_exit_is_trapped_with_its_code`: `Exit` → `Trapped("exited with code 1")` (`wasi:cli/exit@0.2` carries only ok or err; the unit test checks the mapping of `I32Exit(3)`).
  - `a_hungry_call_is_out_of_memory`: `Hungry` with `memory_bytes: 16 << 20` → `OutOfMemory`; then `Echo` works.
  - `an_invalid_utf8_result_is_trapped`: `Mojibake` → `Trapped(_)`.
  - `a_large_result_is_too_large`: `Big` → `ResultTooLarge("the pack returned 2097152 bytes; a result may be at most 1048576")`.
  - `a_large_random_read_is_bounded`: `Random` → `Trapped(m)` with `m` containing `exceeds limit 4096` (Go's `crypto/rand` reads the whole buffer in one `random_get`, and wasmtime-wasi's `p2/host/random.rs` refuses a length over `max_random_size`).
  Run `GOOEY_PACKS_DIR=… GOOEY_PLAYER_WASM=… cargo test -p gooey-host --test packs`: FAIL.
- [ ] **Step 2: Implement** spec §7.2's steps in order, §7.3's linker, and §7.4's engine, ticker (started at the first `load`), limiter, fuel, call-time sum, raw result types and instance replacement. The linker links only `RUNTIME_IMPORTS`, with the per-interface calls of `p2::add_to_linker_with_options_sync` minus its sockets lines. The pieces are public in wasmtime-wasi 52 (read in review 2): `p2::bindings::sync`, `WasiCli`, `WasiClocks`, `WasiFilesystem`, `WasiRandom`, `WasiCtx::random()` and the blanket `…View` impls; only `HasIo` is private, and a local `HasData` type replaces it. Then `allow_shadowing(true)` and the two `subscribe-*` functions returning `wasmtime_wasi::p2::subscribe` (wasmtime-wasi's public re-export) of a `Pollable` whose `ready` returns at once, and the stderr sink. If linking only `RUNTIME_IMPORTS` fails, the task stops and reports; it does not link more.
- [ ] **Step 3: Verify** from `hosts/rust`: `cargo fmt --all --check`; `cargo clippy --workspace --all-targets --locked -- -D warnings`; `GOOEY_PACKS_DIR=… GOOEY_PLAYER_WASM=… CI=true cargo test --workspace --locked` PASS; root `go test .` PASS.
- [ ] **Step 4: Commit** `feat(hosts): load WASM packs by digest, with no imports, under fuel, deadline and memory limits`.

### Task 5: CI builds the packs

**Files:**
- Modify: `.github/workflows/ci.yml` (the `rust` job)

**Interfaces:**
- Consumes: `hosts/packs/build.sh` (Task 0).
- Produces: in the `rust` job, spec §9: a "Build the packs" step after "Build the player" (`OUT="$RUNNER_TEMP/packs" hosts/packs/build.sh`, then `GOOEY_PACKS_DIR=$RUNNER_TEMP/packs` into `$GITHUB_ENV`); "Check the generated bindings" covering `hosts/packs/wit` as it covers `hosts/player/wit` (diff and untracked); the wasip1 vet step adding `$(go list ./hosts/packs/... | grep -v -e '/wit/imports/' -e '/wit/exports/wit_exports')` (the generated `wit/exports/wit_exports` trips vet's `unsafeptr` check as the generated imports do; the hand-written `export_gooey_pack_functions` is still vetted); an `actions/upload-artifact@v4` step named `gooey-packs` with `str.wasm`, `sets.wasm` and `digests.txt`, `if-no-files-found: error`.

- [ ] **Step 1: Edit** the job; keep its timeout unless a measured run needs more (record the run's step times in the commit message if it changes).
- [ ] **Step 2: Verify** `actionlint .github/workflows/ci.yml` clean; root `go test .` PASS (the workflow guards); on the PR, the `rust` job is green with the `gooey-packs` artifact present.
- [ ] **Step 3: Commit** `ci: build the WASM packs, check their bindings, and run the host's pack tests`.

### Task 6: Integration: parity through WASM, pages through the player, and the docs

**Files:**
- Create: `hosts/rust/gooey-host/tests/parity.rs`, `hosts/packs/testdata/parity-page.gooey`, `hosts/packs/testdata/parity-page.txt`, `hosts/player/load/parity_test.go`, `hosts/packs/paritypage_test.go` (`packs.TestTheParityPageBuilds`: the module that ships a page builds it, as `markup.TestEveryModuleShippingAPageBuildsOneInATest` requires)
- Modify: `hosts/packs/fixture/main.go` (`PanicControls`, for the escaping test)
- Modify: `hosts/README.md`, `CLAUDE.md` (Verify: build the packs, `GOOEY_PACKS_DIR`), `docs/specs/2026-12-21-gooey-packs-wasm.md` (Status: built, with the PRs)
- This plan: this section and "Review Focus rows: Task 6"

**Interfaces:**
- Consumes: everything above; `str.wasm`, `sets.wasm`, `fixture.wasm` from `GOOEY_PACKS_DIR` (with `CI` set, unset fails); `GOOEY_PLAYER_WASM`.
- Produces: the parity page: `xmlns:str="gooey.dev/handlers/str"`, `xmlns:sets="gooey.dev/handlers/sets"`; an `<x:Property>` `Who` (string, `wörld`), `Mode` (bool), `Allow` (string, `Hover Nav`); a `<!-- packages -->` line directly after the root's opening tag; Texts using `str:Upper`, `str:Pad` with brackets around it, `str:Truncate`, `str:Default`, `sets:Concat`, `sets:When .Mode`, `sets:Has`; `parity-page.txt` is its 80×8 native snapshot.

- [x] **Step 1: Write the failing tests.**
  - `hosts/player/load/parity_test.go`: `load.TestTheParityPageRendersNatively`: `load.Snapshot(os.DirFS("../../packs/testdata"), "parity-page.gooey", nil, 80, 8)` equals `parity-page.txt`. `load.TestWithoutAHostAWasmPackageIsALoadError`: `load.Check(…)` of a page with a `wasm` entry and a `nil` host fails with `this host does not load WASM packages`. `load.TestAPageWithPackagesLoadsThemThroughTheHost`: with a fake `packs.Host` serving `acme:a`, `load.Check(…)` of a page declaring it passes and the fake saw one `Load` with the page's Source and Digest. `load.TestDocumentForgetsTheLastDocumentsPackages`: a page that loads `acme:a` through the fake, then a second `load.Document` of a page without it: `acme:a` has no provider in either registry.
  - `parity.rs`: `str_parity_cases` and `sets_parity_cases` (each case of the shared file through `PackHost`: a `load_error` case → `check` gives `Pack(e)` whose message equals it; otherwise `check` passes and `call` with the argument texts gives `Value::Text(want)`); `the_parity_page_renders_the_same_through_wasm` (copy the page, `str.wasm` and `sets.wasm` into a temp directory, rewrite the two `xmlns` values to `gooey.dev/packs/str` and `gooey.dev/packs/sets`, replace `<!-- packages -->` with a `<Gooey.Packages>` block of their two `wasm` entries carrying the real digests, run `run_player` with `[player, "--snapshot", "80x8", "/parity-page.gooey"]` and stdout in a `MemoryOutputPipe`: exit 0 and stdout equals `parity-page.txt`); `a_check_of_a_page_with_a_wasm_package_exits_zero`; `a_digest_mismatch_fails_the_check_with_exit_one` (stderr names both digests); `a_native_id_fails_the_check_and_loads_nothing` (a `wasm` entry for `gooey.dev/handlers/str` → exit 1, stderr names it, and the pack file was never read: on unix give it mode 000); `a_non_text_result_renders_as_an_error_through_the_player`, since replaced by `typed_values_cross_through_the_player` (the fixture as `xmlns:fx`, a page with `{{fx:Number}}`, snapshot at `100x3` holds `ERROR: fx:Number: the pack returned int; markup takes text`); `a_panic_in_a_pack_renders_as_an_error_and_the_player_keeps_running` (a page with `{{fx:Panic}}` and ``{{fx:Echo `ok`}}``, snapshot at `100x3`: exit 0, one line starts `ERROR: fx:Panic: the pack trapped:`, another reads `ok`); and, from the Task 4 review (M4), `a_panic_message_with_controls_reaches_the_screen_escaped` (the fixture's `PanicControls` panics with ESC and CR; the rendered `ERROR` line holds them as `\x1b` and `\x0d`, and neither byte reaches the player's stdout or stderr raw).
  Run them: FAIL until the page and golden exist.
- [x] **Step 2: Write** the page and its golden (from `load.Snapshot(…)` once, read by eye against the native functions), and the docs: `hosts/README.md` (the pack module, `build.sh`, what a pack may import, the limits) and the CLAUDE.md Verify block (`(cd hosts/packs && OUT=$PWD/target ./build.sh)`, `git diff --exit-code hosts/packs/wit`, `export GOOEY_PACKS_DIR=$PWD/hosts/packs/target`).
- [x] **Step 3: Verify** everything in CLAUDE.md's Verify section, with both variables set and `CI=true` for the Rust tests; root `go test .` PASS; by hand in tmux, `gooey` on a copy of the parity page with its WASM `xmlns` values and block filled in draws the same screen as the native page.
- [x] **Step 4: Make this section's and its Review Focus rows' citations live** and **commit** `test(packs): str and sets give the same results natively and through WASM; docs`.
