# Packs as WASM packages, milestone 1 (`str` and `sets`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A document declares `<Package Id="gooey.dev/handlers/str" Mode="wasm" Source=… Digest=…>` and the `gooey` runner runs `str` (and `sets`) as a WASM component built from the same Go code as the native pack, with identical results.

**Architecture:** Each pack's logic moves into pure Go functions on text (`handlers/pure`, `strcore`, `setscore`). The native provider wraps them in computeds; a componentize-go component (`hosts/packs`) exports them as the `gooey:pack` world. The player reads `<Gooey.Packages>`, asks the host to load each pack through a new `gooey:host/packs` import, and registers a markup provider backed by it. The Rust host reads and digests the file, refuses any import beyond the Go runtime's WASI set, and runs the pack in its own fuel- and memory-limited store.

**Tech Stack:** Go 1.27.1 or later (measured with 1.27.5), componentize-go v0.5.4, Rust 1.100.1, wasmtime 52 and wasmtime-wasi 52 (WASI 0.2.12), sha2 0.10.

**Spec:** `docs/specs/2026-12-21-gooey-packs-wasm.md` (the contract: every surface below is stated there once; this plan cites its sections and does not restate them). Design: `docs/specs/2026-12-21-packages-and-wasm-functions.md` §3, §5, §6, §12.

## Global Constraints

- The contract is the spec. A task that finds a surface wrong stops and reports; it does not change a surface another task consumes.
- File ownership is exclusive: only the task whose **Files** list names a file edits it. Task 0 owns every shared file: the WIT, every generated binding, `go.work`, `vendor/`, every `go.mod`/`go.sum`, `hosts/rust/Cargo.lock` and both `Cargo.toml` files that change.
- WIT: `gooey:pack@0.1.0` and `gooey:host@0.1.0`; WASI `@0.2.12` (wasmtime-wasi 52's). The change to `hosts/wit/world.wit` is one line, `import packs;`, first in `world player`, so it merges with the Web engine branch's `import view;`.
- Generated bindings are never edited by hand; `hosts/player/build.sh` and `hosts/packs/build.sh` regenerate them, and CI fails on a difference.
- Tools: `export PATH=$HOME/.cache/componentize-go/bin:$HOME/.local/go/bin:$HOME/go/bin:$HOME/.cargo/bin:$PATH GOTOOLCHAIN=go1.27.5`.
- Native behaviour of `str` and `sets` does not change: their existing test files are not edited, and they pass after every task.
- Gooey's CLAUDE.md rules hold: `go vet ./...` and `go test ./...` at the root, the nested-module discovery loop, the Rust Verify block, no line-number citations, cite a file and a symbol.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never amend.

## Review Focus

<!-- spec-tests: planned -->

The spec's §10 inputs, each pinned:

1. A pack that loops or sleeps: `out-of-fuel`, the value reads `ERROR: fx:Loop: the pack ran past its fuel limit`, and the next call works. Task 4 `a_looping_call_runs_out_of_fuel_and_the_next_call_works`, `a_sleeping_call_does_not_wait`; Task 3 `TestAFailedCallRendersAsAnError`.
2. A pack that traps, exits or grows past its memory: `trapped` with the stderr panic line, `trapped("exited with code 3")`, `out-of-memory`. Task 4 `a_panic_is_trapped_with_its_stderr_line`, `an_exit_is_trapped_with_its_code`, `a_hungry_call_is_out_of_memory`.
3. A pack that returns the wrong type in a value position: `ERROR: fx:Number: the pack returned int; markup takes text`. Task 3 `TestANonTextResultRendersAsAnError`; Task 6 `a_non_text_result_renders_as_an_error_through_the_player`.
4. A digest mismatch and a missing or escaping file: `digest-mismatch` naming both, `not-found`, `refused`; `--check` exits 1. Task 4 `a_wrong_digest_is_a_digest_mismatch_naming_both`, `a_missing_file_is_not_found`, `a_source_outside_the_directory_is_refused`; Task 6 `a_digest_mismatch_fails_the_check_with_exit_one`.
5. A name collision with a native pack: a wasm entry replaces native `str`; a second entry with one `Id` is a load error. Task 3 `TestAWasmPackageReplacesTheNativeProvider`; Task 2 `TestADuplicatePackageIdIsALoadError`.
6. A pack that imports a capability: `forbidden-import` naming it. Task 4 `a_component_that_imports_a_host_interface_is_refused`, `forbidden_import_names_the_first_ungranted_interface`.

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
markup/packages.go                    PackageDecl, Packages (Task 0 stub, Task 2)
hosts/player/packs/                   the player's packs provider (Task 0 types, Task 3)
hosts/player/load/load.go             Document/Check/Snapshot (Task 0 signatures, Task 3)
hosts/rust/gooey-host/src/packs.rs    PackHost (Task 0 types, Task 4)
.github/workflows/ci.yml              (Task 5)
hosts/rust/gooey-host/tests/parity.rs, hosts/packs/testdata/, docs   (Task 6)
```

Order: Task 0 first; Tasks 1–5 in parallel (disjoint files); Task 6 last.

### Task 0: The surfaces as code, the pack runtime and the shared fixtures

<!-- spec-tests: planned -->

**Files:**
- Create: `hosts/wit/deps/gooey-pack/pack.wit`, `hosts/wit/packs.wit` (spec §3, §5, verbatim)
- Modify: `hosts/wit/world.wit` (`import packs;`)
- Regenerate: `hosts/player/wit/**` (run `hosts/player/build.sh`)
- Create: `hosts/packs/go.mod`, `hosts/packs/go.sum`, `hosts/packs/build.sh`, `hosts/packs/wit/**` (generated), `hosts/packs/wit/exports/export_gooey_pack_functions/functions.go`, `hosts/packs/packrt/packrt.go`, `hosts/packs/packrt/packrt_test.go`, `hosts/packs/str/main.go`, `hosts/packs/sets/main.go`, `hosts/packs/fixture/main.go`
- Modify: `go.work` (`./hosts/packs`), `vendor/` (`go work vendor`)
- Create: `handlers/pure/pure.go`, `handlers/str/strcore/strcore.go` (stub), `handlers/sets/setscore/setscore.go` (stub)
- Create: `handlers/str/testdata/parity.json`, `handlers/str/parity_test.go`, `handlers/sets/testdata/parity.json`, `handlers/sets/parity_test.go`
- Create: `markup/packages.go` (stub); Modify: `markup/markup.go` (the Context field)
- Create: `hosts/player/packs/packs.go` (types, stub `Register`)
- Modify: `hosts/player/load/load.go`, `hosts/player/load/load_test.go`, `hosts/player/wit/exports/export_wasi_cli_run/run.go` (the new `host` argument, passed `nil`)
- Modify: `hosts/rust/gooey-host/Cargo.toml` (`sha2 = "0.10"`), `hosts/rust/Cargo.lock`
- Create: `hosts/rust/gooey-host/src/packs.rs` (types and stub bodies); Modify: `hosts/rust/gooey-host/src/lib.rs`, `hosts/rust/gooey-host/src/player.rs`, `hosts/rust/gooey/src/main.rs`, every `PlayerOptions { … }` literal under `hosts/rust/*/tests/`

**Interfaces:**
- Produces the WIT of spec §3 and §5, exactly.
- Produces, Go, root module:
  - `handlers/pure`: `type Arg struct { Literal bool; Text, Path string }`, `type Pack struct { Names []string; Check func(fn string, args []Arg) error; Eval func(fn string, args []string) (string, error) }` (spec §8.1).
  - `handlers/str/strcore` and `handlers/sets/setscore`: `var Pack pure.Pack`, a stub whose `Check` and `Eval` return the error `strcore: not built (plan Task 1)` (setscore likewise). Task 1 replaces both files.
  - `markup/packages.go`: `type PackageDecl struct { ID, Mode, Source, Digest string }`; `func Packages(src []byte) ([]PackageDecl, error)` returning `nil, nil` until Task 2. `markup/markup.go`: `Context` gains `LoadedPackages map[string]bool` (the `Id`s the host loaded; spec §6.1), unread until Task 2.
- Produces, Go, `hosts/player/packs`: the types and `Host` of spec §8.4, final; `Register(h Host, decls []PackageDecl) (map[string]bool, error)` stubbed to return an empty map when no decl is `wasm`, and the error `packs: not built (plan Task 3)` otherwise.
- Produces, Go, `hosts/player/load`: `Document(fsys fs.FS, name string, disp *gooey.Dispatcher, host packs.Host)` and `Check(fsys fs.FS, name string, host packs.Host) error` (the new last argument unused until Task 3); callers pass `nil`.
- Produces, Go, `hosts/packs` (module `github.com/WonderForgeLabs/gooey/hosts/packs`, `go 1.27.1`, requiring `github.com/WonderForgeLabs/gooey` at the same pinned pseudo-version `hosts/player/go.mod` requires, and `go.bytecodealliance.org/pkg v0.4.1`, with `replace … => ../..`): `packrt` exactly as spec §8.3, implemented; the export body forwarding `Describe`, `Check`, `Call` to it with generated-type conversion; the mains; `build.sh` as spec §8.3.
- Produces, the fixture pack (`hosts/packs/fixture/main.go`, registered with `packrt.Register`), functions and behaviour (the tests call its prefix `fx`):
  - `Echo` (value): the argument texts joined with `,`.
  - `Picky` (value): `Check` fails for any bound argument with `Picky takes literals only, got .<path>`; `Call` returns `picky`.
  - `Number` (value): returns `Value{Kind: KindInt, Int: 7}`.
  - `Shout` (event): `strings.ToUpper` of its first argument.
  - `Loop` (value): `for {}`. `Sleep` (value): `time.Sleep(time.Hour)`, then `slept`. `Panic` (value): writes to a nil map. `Hungry` (value): appends 1 MiB slices to a package-level slice forever. `Exit` (value): `os.Exit(3)`.
- Produces, Rust (`hosts/rust/gooey-host/src/packs.rs`): every public item of spec §7.1, with `PackLimits`/`PackPolicy` defaults, `RUNTIME_IMPORTS` (spec §7.3's list) and `TYPES_IMPORT` final; `forbidden_import` implemented; `PackHost::new` storing its arguments; the three `Host` methods returning `LoadError::Refused("not built (plan Task 4)")` and `CallFailure::NotLoaded(id)`. The pack-world `bindgen!` of spec §7.1 lives in this file as `mod pack`. `PlayerOptions` gains `pub packs: PackPolicy`; `run_player` builds the `PackHost` and links `gooey::host::packs` and `gooey::host::process` with their per-interface `add_to_linker`; `lib.rs` exports `pub mod packs` and re-exports `PackPolicy`, `PackLimits`. Every `PlayerOptions` literal passes `packs: PackPolicy::default()`.
- Produces the shared case files, schema spec §9, with these cases (`B(path, text)` bound, `L(text)` literal; values measured 2026-12-21 from today's native providers):
  - `handlers/str/testdata/parity.json`: Upper `B(A,héllo)` → `HÉLLO`; Lower `B(A,ÀB)` → `àb`; Trim `B(A,␠␠a b␠␠)` → `a b`; Replace `B(A,a-b-a) L(a) L(x)` → `x-b-x`; Join `L(/) L(x) B(A,)` → `x/`; Default `B(A,) L(none)` → `none`; Default `B(A,set) L(none)` → `set`; Pad `B(A,日本) L(6)` → `日本␠␠`; Pad `B(A,abcdefgh) L(4)` → `abcdefgh`; Truncate `B(A,hello world) L(6)` → `hello…`; Truncate `B(A,日本語) L(4)` → `日…`; Truncate `B(A,abc) L(1)` → `…`; load errors: Pad `B(A,x) B(W,6)` → `Pad width must be a backtick literal, not .W — a width is load-time configuration, resolved when the page loads`; Pad `B(A,x) L(x)` → ``Pad width `x` is not an integer``; Truncate `B(A,x) L(0)` → `Truncate width must be at least 1, got 0`; Upper `B(A,x) L(y)` → `Upper takes 1 argument, got 2`; Replace `B(A,x)` → `Replace takes 3 arguments (the text, the old substring, the new one), got 1`; Join `L(/)` → `Join takes a separator and at least one value, got 1 argument(s)`; Nope `()` → `unknown function "Nope"; str provides: Upper, Lower, Trim, Replace, Join, Default, Pad, Truncate`.
  - `handlers/sets/testdata/parity.json`: Concat `L(Hover Nav) B(A,Nav,Text)` → `Focus Alpha Numeric Punct Space Nav Hover`; Concat `B(A,)` → empty; Without `L(All) L(Start)` → `Focus Alpha Numeric Punct Space Nav Edit Escape Chords Bindings Mnemonics Pointer Hover`; When `B(C,false) L(Pointer)` → empty; When `B(C,true) L(Pointer) L(Hover)` → `Pointer Hover`; Group `L(Text)` → `Focus Alpha Numeric Punct Space`; Group `B(G,Nope)` → empty; Has `B(A,Hover Nav) L(Nav)` → `true`; Has `L(Text) L(Nope)` → `false`; load errors: Group `L(Nope)` → `unknown group "Nope"; the groups are: All, Keys, Mouse, None, Text`; Concat `()` → `Concat takes at least one set, got 0`; Without `L(All)` → `Without takes a set and at least one set to remove, got 1 argument(s)`; When `B(C,true)` → `When takes a condition and at least one set, got 1 argument(s)`; Has `L(Nav)` → `Has takes 2 arguments (the set and a name), got 1`; Nope `()` → `unknown function "Nope"; sets provides: Concat, Without, When, Group, Has`.

- [ ] **Step 1: The WIT.** Write both files and the world line. Check: `wasm-tools component wit hosts/wit` prints `world player` with `import gooey:pack/types@0.1.0;`, `import packs;`, `import process;`.
- [ ] **Step 2: The native legs first.** Write `TestParityCasesNative` in `handlers/str/parity_test.go` (package `strhandlers_test`) and in `handlers/sets/parity_test.go` (package `sethandlers_test`): read `testdata/parity.json`; per case (a subtest named by the case), register the pack's provider, build `<Gooey xmlns:ns="URI"><Text>[{{ns:Fn args}}]</Text></Gooey>` with each bound argument as `prop.NewSource(text)` in `Context.Values`, compose 120×1 with `gooey.NewComposer`, and assert `strings.TrimRight(render.RowText(cells, 0), " ")` equals `"[" + want + "]"`; for a `load_error` case assert `markup.Build`'s error contains it. Also assert the file holds at least one case of each kind. The packages' existing test files already declare helpers (`grant`, `load`, `paint` in str's), so the new file's helpers are named `parity…`. Run `go test ./handlers/str ./handlers/sets -run TestParityCasesNative`: PASS against today's providers (that is what makes the cases the native truth).
- [ ] **Step 3: The Go stubs and signatures** listed above; `go vet ./...` at the root and in `hosts/player` clean; `go test ./hosts/player/...` (in its module) PASS.
- [ ] **Step 4: packrt, test first.** `hosts/packs/packrt/packrt_test.go` with a fake `Impl`: `TestDescribeListsEveryFunction` (`FromPure` of a two-name `pure.Pack` describes both with `Value` true, `Event` false); `TestCheckClassifiesAnUnlistedFunctionAsUnknown` (an `Impl.Check` error for an unlisted name is `UnknownFunction` with the same message; for a listed name `BadArguments`); `TestCheckPassesShapesAsArgs` (`Shape{Literal: false, Text: "W"}` reaches `Impl.Check` as `pure.Arg{Path: "W"}`, a literal as `pure.Arg{Literal: true, Text: …}`); `TestCallRefusesANonTextArgument` (an int argument → `BadArguments` `argument 2 is int; this pack takes text`); `TestCallWrapsAnErrorAsFailed`. Run `cd hosts/packs && go test ./packrt`: FAIL, then implement, then PASS.
- [ ] **Step 5: The module and its build.** `go.work` entry, `go work vendor`, `hosts/packs/build.sh`, the export body, the mains, the fixture. Check: `OUT=$PWD/target hosts/packs/build.sh` writes `str.wasm`, `sets.wasm`, `fixture.wasm` and `digests.txt`; `wasm-tools component wit target/fixture.wasm` shows `export gooey:pack/functions@0.1.0` and only spec §2's imports; a second run leaves `git status hosts/packs/wit` clean; `GOOS=wasip1 GOARCH=wasm go vet $(go list ./hosts/packs/... | grep -v /wit/imports/)` clean.
- [ ] **Step 6: The player's bindings.** `OUT=$PWD/target hosts/player/build.sh`; commit the regenerated `hosts/player/wit` (new `imports/gooey_host_packs`, `imports/gooey_pack_types`).
- [ ] **Step 7: Rust.** The `packs.rs` surface, the `player.rs` wiring, the literal sites, and `Cargo.toml`; one `cargo build --offline` adds `sha2` to gooey-host's entry in `Cargo.lock`, and every later command takes `--locked`. Check from `hosts/rust`: `cargo fmt --all --check`, `cargo clippy --workspace --all-targets --locked -- -D warnings`, `GOOEY_PLAYER_WASM=… cargo test --workspace --locked` PASS (the player tests still pass: `--check` of the sample loads no package).
- [ ] **Step 8: Verify the tree.** Root `go vet ./...`, `go test ./...`; the CLAUDE.md nested-module loop prints `all nested modules green`; `go list -f '{{.Dir}}' go.bytecodealliance.org/pkg/wit/types` prints a path under `vendor/`.
- [ ] **Step 9: Commit** `feat(packs): the gooey:pack and gooey:host/packs contract as code, the pack runtime, and the parity cases`.

### Task 1: The pure cores of `str` and `sets`, and the native adapter

<!-- spec-tests: planned -->

**Files:**
- Create: `handlers/pure/purenative/purenative.go`, `handlers/pure/purenative/purenative_test.go`, `handlers/str/strcore/strcore_test.go`, `handlers/sets/setscore/setscore_test.go`
- Modify (replace the stubs): `handlers/str/strcore/strcore.go`, `handlers/sets/setscore/setscore.go`
- Modify: `handlers/str/str.go`, `handlers/sets/sets.go` (become forwards)

**Interfaces:**
- Consumes: Task 0's `pure.Arg`, `pure.Pack`; the parity cases and native legs.
- Produces: `strcore.Pack`, `setscore.Pack` (spec §8.1); `func Values(p pure.Pack) markup.ValueProvider` in `purenative` (spec §8.2). `strcore` exports the `Name…` constants, `AllNames()`, `Ellipsis`, `Check`, `Eval`; `setscore` the `Name…` constants, `AllNames()`, `Split`, `Canonical`, `GroupNames`, `Check`, `Eval`. `handlers/str` and `handlers/sets` keep every exported name they have today, forwarding to these.

- [ ] **Step 1: Write the failing tests.**
  - `purenative_test.go`: `TestValuesReturnsCheckErrorsAtLoad` (a `Pack` whose `Check` fails → `markup.Build` fails with that text); `TestValuesReadsEveryArgumentBeforeEval` (an `Eval` that returns `args[0]` only; set the SECOND argument's source, and the computed re-evaluates — count `Eval` calls, want 2 after one `Set`); `TestValuesRendersAnEvalErrorAsText` (an `Eval` error `boom` under prefix `x`, function `F` → the text `ERROR: x:F: boom`); `TestValuesPassesLiteralsAndPaths` (`Check` sees `pure.Arg{Literal: true, Text: "6"}` and `pure.Arg{Path: "Name"}`).
  - `strcore_test.go`: `TestStrcoreNamesAreTheInventory` (`Pack.Names` equals `AllNames()` and `strhandlers.AllNames()`); `TestStrcoreEvalIsTotalAfterCheck` (for every parity case with `want`, `Check` passes and `Eval` of the argument texts gives `want`).
  - `setscore_test.go`: `TestSetscoreNamesAreTheInventory`, `TestSetscoreEvalIsTotalAfterCheck`, same shape.
  Run `go test ./handlers/...`: FAIL (stub errors, missing `Values`).
- [ ] **Step 2: Implement.** Move each function's logic and its error text unchanged into `Check` (arity, literal-only width, the width parse, a literal group name, unknown functions with the inventory list) and `Eval` (the body that ran inside the computed; `Pad`/`Truncate` re-parse the width). `strcore` imports `render`; `setscore` imports the root `gooey` package. Then `strhandlers.Provider.NewValue` and `sethandlers.Provider.NewValue` return `purenative.Values(…Pack).NewValue(c)`.
- [ ] **Step 3: Verify.** `go test ./handlers/... ./markup/...` PASS, the existing str and sets suites and both `TestParityCasesNative` among them; `go vet ./...` clean; `cd hosts/packs && OUT=$PWD/target ./build.sh` still builds.
- [ ] **Step 4: Commit** `refactor(handlers): str and sets as pure cores; the native providers wrap them`.

### Task 2: `<Gooey.Packages>` in markup

<!-- spec-tests: planned -->

**Files:**
- Modify (replace the stub): `markup/packages.go`
- Modify: `markup/resources.go` (`rootResources` accepts `Packages` on the page's root and leaves it to `packages.go`)
- Create: `markup/packages_test.go`

**Interfaces:**
- Consumes: Task 0's `PackageDecl`, `Context.LoadedPackages`.
- Produces: `markup.Packages(src)` parsing the block (spec §6.1), and the build validating it and refusing a `wasm` entry whose `Id` is not in `Context.LoadedPackages`. Every message is spec §6.2's markup table, verbatim.

- [ ] **Step 1: Write the failing tests** (package `markup_test`):
  - `TestPackagesReadsEachPackage`: two entries (wasm with Source/Digest, native) → two decls in order, `Mode` `native` when absent.
  - `TestPackagesRefusesEachBadEntry`: a table with one row per markup row of spec §6.2 except the duplicate and host rows; each asserts `markup.Packages(src)` and `markup.Build` fail with an error containing that row's message.
  - `TestADuplicatePackageIdIsALoadError`.
  - `TestAPackageNoNamespaceNamesIsALoadError`.
  - `TestAWasmPackageTheHostDidNotLoadIsALoadError`: no `LoadedPackages` → the message; with the `Id` in it and a value provider registered for it → the page builds.
  - `TestANativePackageBuildsAsWithoutTheBlock`: `Mode="native"` for a registered native provider builds and paints the same text as the page without the block.
  - `TestAControlFileMayNotDeclarePackages`: an include or UserControl file with the block fails with its message.
  - `TestAnotherRootPropertyElementIsStillRefused`: `<Gooey.Nope>` keeps today's error.
  Run `go test ./markup -run 'Package|RootProperty|ControlFile'`: FAIL.
- [ ] **Step 2: Implement** with the parse `markup.Declarations` uses (`parseDocument`), reading the root's `Packages` slot.
- [ ] **Step 3: Verify** `go test ./markup/...` and root `go test ./...` PASS; `go vet ./...` clean.
- [ ] **Step 4: Commit** `feat(markup): <Gooey.Packages> declares native and wasm packages`.

### Task 3: The player's packs provider, the wasip1 import, and `--snapshot`

<!-- spec-tests: planned -->

**Files:**
- Modify (replace the stub): `hosts/player/packs/packs.go`
- Create: `hosts/player/packs/provider.go`, `hosts/player/packs/packs_test.go`, `hosts/player/wit/exports/export_wasi_cli_run/packs.go` (wasip1)
- Modify: `hosts/player/load/load.go`, `hosts/player/load/load_test.go`, `hosts/player/wit/exports/export_wasi_cli_run/run.go`

**Interfaces:**
- Consumes: Task 0's `packs` types and `Host`, `PackageDecl`, `Context.LoadedPackages`, the generated `gooey_host_packs` binding; `markup.Packages(src)` (a stub returning nothing until Task 2 lands; the tests here build decls by hand).
- Produces: `packs.Register` (spec §8.4); the value and handler providers of spec §6.2 (messages from spec §4 and §6.2's provider table); `type witHost struct{}` implementing `packs.Host` over the binding; `load.Document`/`load.Check` that read the block, register, and set `LoadedPackages`, removing the last call's wasm registrations first; `load.Snapshot(fsys fs.FS, name string, host packs.Host, cols, rows int) (string, error)`; argv `[player, "--snapshot", "<cols>x<rows>", "/<file>"]` printing it to stdout and returning `Ok`.

- [ ] **Step 1: Write the failing tests** (`packs_test.go`, a fake `Host` in the test file whose functions are Go closures and which records every call):
  - `TestRegisterLoadsEachWasmPackage`: decls wasm `acme:a`, native `acme:b` → one `Load("acme:a", source, digest)`, the returned set is `{acme:a: true}`.
  - `TestALoadErrorNamesThePackage`: a `*LoadError{Kind: LoadDigestMismatch, Declared: "sha256:aa…", Actual: "sha256:bb…"}` → `package "acme:a" (a.wasm): a.wasm has digest sha256:bb…; the document says sha256:aa…`; a `LoadNotFound` → `package "acme:a" (a.wasm): <its message>`.
  - `TestCheckRunsAtLoad`: the fake's `Check` returns `*Failure{Kind: FailPack, Message: "Picky takes literals only, got .X"}` → `markup.Build` fails containing `markup: {{fx:Picky …}}: Picky takes literals only, got .X`; `Check` received `[]Shape{{Literal: false, Text: "X"}}`.
  - `TestValueCallsAreComputedOverEveryArgument`: `{{fx:Echo .A .B}}` paints `1,2`; after `B.Set("3")` and a frame, `1,3`; the fake's `Call` got `[]Value{{KindText,"1"},{KindText,"3"}}`.
  - `TestAFailedCallRendersAsAnError`: one subtest per spec §4 call-time row (fake `Call` returns each `*Failure` kind) → the painted text is `ERROR: fx:Loop: <message>` with §4's message.
  - `TestANonTextResultRendersAsAnError`: `Call` returns `Value{Kind: KindInt}` → `ERROR: fx:Number: the pack returned int; markup takes text`.
  - `TestAnEventFunctionDeliversItsResult`: `Click="{{fx:Shout .A | into .Out}}"`, invoke the Button's command, drain the dispatcher → `Out` is the fake's result.
  - `TestAValueSiteOfAnEventFunctionIsALoadError` and `TestAnEventSiteOfAValueFunctionIsALoadError`: spec §6.2's provider messages.
  - `TestAWasmPackageReplacesTheNativeProvider`: with native `str` registered, a wasm decl for `gooey.dev/handlers/str` routes `{{str:Upper .A}}` to the fake (it returns `fake`), and `markup.RegisteredHandlers` no longer lists the URI if it did.
  In `load_test.go`: `TestDocumentForgetsTheLastDocumentsPackages` (a fake-loaded `acme:a`, then a second Document without it: `acme:a` is no longer registered); `TestSnapshotRendersTheFirstFrame` (the sample `hello.gooey` at 40×6: the snapshot's first line equals `render.RowText` of the composed frame, right-trimmed, and it ends in one newline).
  Run `cd hosts/player && go test ./...`: FAIL.
- [ ] **Step 2: Implement** `Register`, the providers (each argument read with `Arg.String()` before `Host.Call`; an event site calls on the UI goroutine and `Target.Deliver`s), the load changes, `Snapshot`, the wasip1 `witHost` (generated type ↔ `packs` type, nothing else), and `--snapshot` in `run.go`, which passes `witHost{}` to `load`.
- [ ] **Step 3: Verify** `cd hosts/player && go vet ./... && go test ./...` PASS; `OUT=$PWD/target ./build.sh` builds; `GOOS=wasip1 GOARCH=wasm go vet $(go list ./... | grep -v /wit/imports/)` clean.
- [ ] **Step 4: Commit** `feat(player): wasm packages through gooey:host/packs, as markup providers; --snapshot`.

### Task 4: The Rust host loads, limits and calls packs

<!-- spec-tests: planned -->

**Files:**
- Modify (replace the stub bodies): `hosts/rust/gooey-host/src/packs.rs`
- Create: `hosts/rust/gooey-host/tests/packs.rs`

**Interfaces:**
- Consumes: Task 0's surface in `packs.rs`; `GOOEY_PACKS_DIR` (`fixture.wasm`, from `hosts/packs/build.sh`) and `GOOEY_PLAYER_WASM`; each test skips with a printed note when its file's variable is unset.
- Produces: spec §7.2–§7.4, every `load-error` string of spec §6.2's host table and every `call-failure` of spec §5.

- [ ] **Step 1: Write the failing tests.** A helper copies a component into a fresh temp directory as `p.wasm`, computes its `sha256:<hex>` with `sha2`, and builds `PackHost::new(dir, PackPolicy::default())`.
  - Unit, in `packs.rs`: `forbidden_import_names_the_first_ungranted_interface` (`["wasi:cli/stdout@0.2.12", "wasi:sockets/tcp@0.2.12", "gooey:host/process@0.1.0"]` → `Some("wasi:sockets/tcp@0.2.12")`; `gooey:pack/types@0.1.0` and every `RUNTIME_IMPORTS` name at `@0.2.3` → `None`; `gooey:pack/types@0.2.0` → itself).
  - `loads_the_fixture_and_describes_it`: `load` → the fixture's nine functions, `Shout` with `EVENT` only, the rest `VALUE` only; `call("fx", "Echo", [text a, text b])` → `text("a,b")`.
  - `check_errors_come_back_as_the_packs_own`: `check("fx", "Picky", [bound("X")])` → `Pack(BadArguments("Picky takes literals only, got .X"))`.
  - `a_wrong_digest_is_a_digest_mismatch_naming_both`: `DigestMismatch { declared, actual }` with the real digest as `actual`.
  - `a_missing_file_is_not_found`; `a_non_component_file_is_invalid` (a file of `not wasm`); `a_too_large_file_is_invalid` (`component_bytes: 8`).
  - `a_source_outside_the_directory_is_refused`: `../p.wasm`, `/p.wasm`, and (unix) a symlink in the directory to a pack outside it → `Refused`.
  - `a_refused_policy_loads_nothing`: `wasm: false` → `Refused("this host does not grant WASM packages")`.
  - `a_component_that_imports_a_host_interface_is_refused`: the player component as the pack → `ForbiddenImport(name)` with `name` starting `gooey:host/`.
  - `loading_the_same_id_twice_is_invalid`; `a_call_to_an_unloaded_id_is_not_loaded`.
  - `a_looping_call_runs_out_of_fuel_and_the_next_call_works`: `Loop` → `OutOfFuel`; then `Echo` → `text`.
  - `a_sleeping_call_does_not_wait`: `Sleep` → `OutOfFuel` in under 2 s of wall time.
  - `a_panic_is_trapped_with_its_stderr_line`: `Panic` → `Trapped(m)` with `m` containing `; stderr: panic: assignment to entry in nil map`.
  - `an_exit_is_trapped_with_its_code`: `Exit` → `Trapped("exited with code 3")`.
  - `a_hungry_call_is_out_of_memory`: `Hungry` with `memory_bytes: 16 << 20` → `OutOfMemory`; then `Echo` works.
  Run `GOOEY_PACKS_DIR=… GOOEY_PLAYER_WASM=… cargo test -p gooey-host --test packs`: FAIL.
- [ ] **Step 2: Implement** spec §7.2's steps in order, §7.3's linker (wasmtime-wasi `p2::add_to_linker_sync`, then `allow_shadowing(true)` and the two `subscribe-*` functions returning `wasmtime_wasi::p2::subscribe` of a `Pollable` whose `ready` returns at once), and §7.4's engine, limiter, fuel and instance replacement.
- [ ] **Step 3: Verify** from `hosts/rust`: `cargo fmt --all --check`; `cargo clippy --workspace --all-targets --locked -- -D warnings`; `GOOEY_PACKS_DIR=… GOOEY_PLAYER_WASM=… CI=true cargo test --workspace --locked` PASS.
- [ ] **Step 4: Commit** `feat(hosts): load WASM packs by digest, with no imports, under fuel and memory limits`.

### Task 5: CI builds the packs

**Files:**
- Modify: `.github/workflows/ci.yml` (the `rust` job)

**Interfaces:**
- Consumes: `hosts/packs/build.sh` (Task 0).
- Produces: in the `rust` job, spec §9: a "Build the packs" step after "Build the player" (`OUT="$RUNNER_TEMP/packs" hosts/packs/build.sh`, then `GOOEY_PACKS_DIR=$RUNNER_TEMP/packs` into `$GITHUB_ENV`); "Check the generated bindings" covering `hosts/packs/wit` as it covers `hosts/player/wit` (diff and untracked); the wasip1 vet step adding `$(go list ./hosts/packs/... | grep -v '/wit/imports/')`; an `actions/upload-artifact@v4` step named `gooey-packs` with `str.wasm`, `sets.wasm` and `digests.txt`, `if-no-files-found: error`.

- [ ] **Step 1: Edit** the job; keep its timeout unless a measured run needs more (record the run's step times in the commit message if it changes).
- [ ] **Step 2: Verify** `actionlint .github/workflows/ci.yml` clean; root `go test .` PASS (the workflow guards); on the PR, the `rust` job is green with the `gooey-packs` artifact present.
- [ ] **Step 3: Commit** `ci: build the WASM packs, check their bindings, and run the host's pack tests`.

### Task 6: Integration: parity through WASM, the page through the player, and the docs

<!-- spec-tests: planned -->

**Files:**
- Create: `hosts/rust/gooey-host/tests/parity.rs`, `hosts/packs/testdata/parity-page.gooey`, `hosts/packs/testdata/parity-page.txt`, `hosts/player/load/parity_test.go`
- Modify: `hosts/README.md`, `CLAUDE.md` (Verify: build the packs, `GOOEY_PACKS_DIR`), `docs/specs/2026-12-21-gooey-packs-wasm.md` (Status: built, with the PRs)

**Interfaces:**
- Consumes: everything above; `str.wasm`, `sets.wasm`, `fixture.wasm` from `GOOEY_PACKS_DIR`; `GOOEY_PLAYER_WASM`.
- Produces: the parity page: an `<x:Property>` `Who` (string, `wörld`), `Mode` (bool), `Allow` (string, `Hover Nav`); a `<!-- packages -->` line directly after the root's opening tag; Texts using `str:Upper`, `str:Pad` with brackets around it, `str:Truncate`, `str:Default`, `sets:Concat`, `sets:When .Mode`, `sets:Has`; `parity-page.txt` is its 40×8 native snapshot.

- [ ] **Step 1: Write the failing tests.**
  - `hosts/player/load/parity_test.go`: `TestTheParityPageRendersNatively`: `load.Snapshot(os.DirFS("../../packs/testdata"), "parity-page.gooey", nil, 40, 8)` equals `parity-page.txt`.
  - `hosts/player/load/parity_test.go`: `TestWithoutAHostAWasmPackageIsALoadError`: `load.Check(…)` of a page with a `wasm` entry and a `nil` host fails with `this host does not load WASM packages`; `TestAPageWithPackagesLoadsThemThroughTheHost`: with a fake `packs.Host` serving `acme:a`, `load.Check(…)` of a page declaring it passes and the fake saw one `Load` with the page's Source and Digest.
  - `parity.rs`: `str_parity_cases` and `sets_parity_cases` (each case of the shared file through `PackHost`: a `load_error` case → `check` gives `Pack(e)` whose message equals it; otherwise `check` passes and `call` with the argument texts gives `Value::Text(want)`); `the_parity_page_renders_the_same_through_wasm` (copy the page, `str.wasm` and `sets.wasm` into a temp directory, replace `<!-- packages -->` with a `<Gooey.Packages>` block of two `wasm` entries carrying the real digests, run `run_player` with `[player, "--snapshot", "40x8", "/parity-page.gooey"]` and stdout in a `MemoryOutputPipe`: exit 0 and stdout equals `parity-page.txt`); `a_check_of_a_page_with_a_wasm_package_exits_zero`; `a_digest_mismatch_fails_the_check_with_exit_one` (stderr names both digests); `a_non_text_result_renders_as_an_error_through_the_player` (the fixture as `xmlns:fx`, a page with `{{fx:Number}}`, snapshot holds `ERROR: fx:Number: the pack returned int; markup takes text`).
  Run them: FAIL until the page and golden exist.
- [ ] **Step 2: Write** the page and its golden (from `load.Snapshot(…)` once, read by eye against the native functions), and the docs: `hosts/README.md` (the pack module, `build.sh`, what a pack may import, the limits) and the CLAUDE.md Verify block (`(cd hosts/packs && OUT=$PWD/target ./build.sh)`, `git diff --exit-code hosts/packs/wit`, `export GOOEY_PACKS_DIR=$PWD/hosts/packs/target`).
- [ ] **Step 3: Verify** everything in CLAUDE.md's Verify section, with both variables set and `CI=true` for the Rust tests; by hand in tmux, `gooey` on a copy of the parity page with its block filled in draws the same screen as without the block.
- [ ] **Step 4: Commit** `test(packs): str and sets give the same results natively and through WASM; docs`.
