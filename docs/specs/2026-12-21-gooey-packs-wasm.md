# Packs as WASM packages

Date: 2026-12-21. Status: built, in PRs #668, #669, #670, #671, #675
and #680, from the contract of round 3 (after contract reviews 1 and
2), and extended in milestone 2 (#754, #755, #756, #757) with grants, event
calls and typed values. Epic: #633.
[docs/wasm.md](../wasm.md) is the short map of what this contract is part
of.
The design it builds on is
`docs/specs/2026-12-21-packages-and-wasm-functions.md` (§3 the document,
§5–§6 packs are components and the host keeps every rule, §7 policy, §12
the function contract). The plan is
`docs/plans/2026-12-21-gooey-packs-wasm.md`.

This document is the contract: every surface between the parts is stated
here once, before any task starts, so that tasks that run in parallel
never need it patched.

## 1. Decisions

The owner's direction:

- 2026-12-21: "start building the packs as packages in wasm also"; earlier
  the same day, "we want packs via wasm is really what we want", and
  "allowlist and policy belong to the host"; on policy, "for the
  policies, we should use OPA" (packages design §7).
- 2026-12-21, on the method: "why not do it properly?" The answer is this
  contract: all surfaces first, then tasks with disjoint files.

The controller's calls, on that direction (not reopened here):

- **One source per pack, in Go.** A pack's logic becomes pure functions on
  values, with no property handles. The native provider wraps them in
  `prop.NewComputed`, so native behaviour does not change. A WASM
  component is built from the same Go code with componentize-go. No Rust
  rewrite.
- **Milestone 1 is `str` and `sets`**, which import no capability, with
  parity tests: the same cases give the same results natively and
  through WASM. `env`, `fs`, `net` and `exec` are milestone 2 (§11).
- **The pieces:** a `gooey:pack` WIT package (§3); a host interface the
  player calls to reach packs, `gooey:host/packs` (§5); `<Gooey.Packages>`
  in the document (§6); the Rust host loads, limits and calls each pack
  (§7); CI builds the packs and runs the parity tests (§9).

The rulings on the drafts (2026-12-21):

1. **Pure WASM packs load by default.** A pack whose imports are only the
   WASI runtime set, under fuel, the memory cap and a clock that never
   waits, loads with no flag; any other import is a load error until the
   host grants it. Such a pack can reach nothing. Cost if wrong: an
   opt-in flag later.
2. **A `wasm` `<Package>` whose `Id` is a native pack's URI is a load
   error**, not a shadow: a document must not swap a trusted pack for a
   lookalike (§6.2). Cost if wrong: authors rename an `Id`.
3. **100,000,000 fuel per call**, about 10 ms of a tight loop (§2). That
   bound holds for wasm code; host work inside a call is bounded by §7.4's
   other limits instead. Cost if wrong: one constant.
4. **Milestone 2 grants go through OPA from the start** (Rego compiled to
   WASM, run in the host's wasmtime). Milestone 1's `PackPolicy` is the v0
   grant only. Cost if wrong: a milestone 2 design change.
5. **Round 2 choices:** `describe` is read through a raw list type with
   its count and lengths checked before anything is copied, and the WIT
   stays typed (§7.4); every gap, contradiction and safety finding of
   review 1 is fixed as the reviewer worded it; the plan's cross-task
   test moves to the integration task; each task owns its own plan
   section and Review Focus rows; and `feat/gooey-packs` rebases onto
   `feat/gooey-web` (below). Cost if wrong: a rebase the other way.
6. **A loaded package is fixed for a run.** A reload may add or drop
   packages within a run (Ruling 16, §8.4). A reload that gives an `Id`
   this run already loaded another `Source` or `Digest` is a load error
   saying that the packages changed and `gooey` must be restarted (§6.1).
   Each pack gets a wall-time budget of 10 s of total call time per run,
   after which it is disabled like the failure count (§7.4). Cost if
   wrong: a restart where a hot swap would have done.

**Merge order with the Web engine (Ruling 5).** `feat/gooey-web` also
changes the host. After the Web engine integrates, `feat/gooey-packs`
rebases onto it and re-applies its own linker line and fields. Measured
in review 1 (`git merge-file` of the two branches): these merge cleanly:
`hosts/wit/world.wit` (the result is `import packs; import process;
import view;`) and `hosts/player/wit/**` (re-run `hosts/player/build.sh`
after the rebase; CI's bindings check catches drift). These conflict,
and the rebase re-applies this branch's part by hand:
`hosts/rust/gooey-host/src/player.rs` (both replace the world's
`add_to_linker` with per-interface linking and both add `PlayerOptions`
and `PlayerState` fields), `hosts/rust/gooey-host/src/lib.rs`,
`hosts/rust/gooey-host/Cargo.toml`, `hosts/rust/Cargo.toml`,
`hosts/rust/Cargo.lock`, `hosts/rust/gooey/src/main.rs`,
`hosts/rust/gooey-host/tests/player.rs` (every `PlayerOptions` literal),
`hosts/README.md`, and
`hosts/player/wit/exports/export_wasi_cli_run/run.go` (`--snapshot`
beside the Web branch's `--view`, one usage string, and `--view` passes
the new host argument to `load.Document`).

The drafter's calls, each with what it costs if it is wrong:

| Call | Why | Cost if wrong |
|---|---|---|
| Lists and records cross as `json(string)`, not as a WIT tree | WIT has no recursive types (measured, §2); JSON is already Gooey's wire spelling of `any` (`control.v1` `TypedValue.any_json`) and what `http` mode will send | A pack that returns a record pays one JSON encode and decode; a typed tree later is a `gooey:pack@0.2.0` |
| In milestone 1 the player sends every argument as `text`, from `Arg.String` | The rendering every native pack sees, so parity holds by construction (with one exception, §4) | A pack that wants a typed argument waits for a contract version that declares parameter kinds (since done: §4, "Typed functions") |
| A value or event result reaching markup must be `text` | Markup's value providers return a `*prop.Property[string]` and `Target.Deliver` takes a string | A pack cannot yet feed a typed property; the other kinds are carried but rendered as an error (since done for events: §4) |
| The pack contract is `describe`, `check` and `call` | `check` runs a site's load-time validation inside the pack, so a load error reads the same natively and through WASM | One export beyond §12's `call` |
| The host reads the pack file, not the player | The grant stays in the host: it decides which files a pack may come from, and the player cannot hand it bytes it built | The host resolves `Source` itself (§7.2) |
| Fuel, not epochs, is the main bound of a call | Deterministic: a looping fixture fails the same way on every machine, so the tests need no timing. An epoch deadline is only the wall-clock backstop (§7.4) | Fuel counts wasm instructions only; §7.4 bounds host work separately |
| A pack's clock never waits | Measured: `time.Sleep` in a pack blocks the player for the whole sleep on almost no fuel (§2) | A pack that sleeps on purpose spins to its fuel limit instead; no pure pack needs to wait |
| After a trap the host starts a new instance at the next call, up to `failures` times | Measured: a trapped instance refuses every later call; a new one took 0.2–1 ms | A pack that keeps failing is disabled for the run (§7.4) |
| Pack WIT lives in `hosts/wit/deps/gooey-pack/` | wit-parser resolves another package only from `deps/`; one file serves the player's `use`, the pack build and both `bindgen!` calls (measured, §2) | The directory holds first-party WIT beside copied WASI WIT; its header says which it is |

## 2. Measured facts

Measured 2026-12-21 on linux/arm64 (the Spark), Go 1.27.5,
componentize-go 0.5.4, wasm-tools 1.264.0, wasmtime 52 (release build),
in a throwaway spike in the session scratchpad, not in the repo. The spike
built `str`'s logic as pure Go functions, a slice of `sets` (`Concat`,
which imports the root `gooey` package for `AllowGroups`) and a
misbehaving fixture, each as a componentize-go component exporting the
world in §3, and called them from a wasmtime 52 Rust host.

- **componentize-go accepts the §3 WIT whole:** a variant of eight cases
  with a record and a `list<u8>` payload, a variant inside a variant, an
  enum (in an earlier draft), a flags type, records, `result<_, E>`, and a
  type-only interface `use`d from another package. No feature was
  refused. WIT itself refuses a recursive type: wasm-tools says "type
  `value` depends on itself" for `variant value { text(string),
  items(list<value>) }`. An interface and a world may not share a name
  ("duplicate item named `pack`"), hence `interface functions` in `world
  pack`.
- **Sizes** (built with `GOFLAGS=-trimpath -buildvcs=false`): `str`
  2,797,920 bytes (797,584 with `gzip -9`); the `sets` slice 3,221,344
  bytes (915,770 gzipped). Importing the root `gooey` package costs a
  pack about 0.4 MB over one that imports only `render`. Two clean builds
  of `str` on one machine gave the same sha256. Without `-trimpath` the
  component holds absolute module-cache and toolchain paths; with it, the
  build info still names the replaced module's directory, so digests can
  differ between checkouts. Cross-machine reproducibility is not
  measured.
- **What a Go pack imports:** `gooey:pack/types@0.1.0` (type-only) and,
  from the Go runtime, `wasi:cli/{environment, exit, stdin, stdout,
  stderr, terminal-input, terminal-output, terminal-stdin,
  terminal-stdout, terminal-stderr}`, `wasi:io/{error, poll, streams}`,
  `wasi:clocks/{monotonic-clock, wall-clock}`,
  `wasi:filesystem/{types, preopens}` and `wasi:random/random`, all
  `@0.2.12`. No sockets. A wasmtime linker with only WASI defined
  instantiates it: the type-only import needs no definition.
- **Cost:** compiling a pack 184–229 ms; instantiating it 1.3–3 ms and
  0.65–1.14 million fuel; a call 2–50 µs and 8,000–162,000 fuel
  (`Upper` about 25,000, the `sets` `Concat` 162,000); 1,000 `Upper` calls
  3.8 ms. A pack starts under a 4 MiB memory cap (its minimum is 42
  pages); 2 MiB refuses it at instantiation ("memory minimum size of 42
  pages exceeds memory limits").
- **Misbehaviour:** a loop with 100,000,000 fuel stops with
  `Trap::OutOfFuel` after 10.4 ms. A Go panic prints `panic: …` on the
  pack's stderr and ends in `Trap::UnreachableCodeReached`, not an exit.
  Growing past a 64 MiB `StoreLimits` cap makes Go print `fatal error:
  out of memory` and trap the same way, after 35 ms. `time.Sleep(2s)`
  with wasmtime-wasi's clocks blocked the call for 2.0 s and used 65,583
  fuel; with subscribe functions that return a ready pollable, the same
  call made 10,523 subscribes and stopped at its fuel limit in 13.5 ms.
  Ordinary calls subscribe 0 times. After any trap the instance answers
  every later call with "cannot enter component instance".
- **One type in the host:** `bindgen!` for `world player` and for
  `gooey:pack/pack@0.1.0` from one WIT directory, the second with
  `with: { "gooey:pack/types": crate::player::gooey::pack::types }`,
  shares one Rust `Value`: the player's arguments go to the pack's export
  with no conversion. componentize-go selects the qualified world
  (`-w gooey:pack/pack@0.1.0`) from `hosts/wit`'s layout, and generates
  the player's `gooey:host/packs` bindings (`Load`, `Check`, `Call`).
- The runner design's earlier measurement (a Rust pack behind a Go
  player, `docs/specs/2026-12-21-gooey-runner-design.md` §4.3 on PR #651)
  proved the bridge itself: the player imports a function interface and
  the host serves it by calling the pack. A trap in a pack inside the
  player's host call is not measured; the plan's integration task tests
  it.

Facts read from source in review 1 (wasmtime 52 and wasmtime-wasi 52),
which §4 and §7 rely on: wasmtime decodes every lifted string with
`str::from_utf8` (`runtime/component/func/typed.rs`, `decode_utf8`), and
the Go bindings lower strings unchecked; lifting a `list` or `string` into
a Rust `Vec`/`String` copies every element, with no aggregate limit; the
default `ResourceLimiter`/`StoreLimits` allow 10,000 instances, memories
and tables per store and cap each memory separately
(`runtime/limits.rs`); wasmtime-wasi's random source returns up to 64 MiB
per call unless `WasiCtxBuilder::max_random_size` lowers it (`ctx.rs`);
`MemoryOutputPipe` traps a write past its capacity and reports `Closed`
when full (`p2/pipe.rs`); the guest's bulk-memory instructions are
charged fuel per byte but host functions are not charged
(wasmtime-environ 52 `tunables.rs`); the default `max_wasm_stack` is
512 KiB (`config.rs`); the default features include GC, threads and stack
switching. Read in review 2: wasmtime-wasi's `p2/host/random.rs` refuses a
length over `max_random_size` (its error says "exceeds limit"), and Go's
`crypto/rand` reads the whole buffer in one `random_get`.

## 3. Surface 1: the `gooey:pack` WIT package

File `hosts/wit/deps/gooey-pack/pack.wit`, exactly:

```wit
// First-party: Gooey's pack contract. The other directories under deps/
// are copies of wasmtime-wasi's WIT; this one is not a copy.
package gooey:pack@0.1.0;

/// The values that cross between a document and a pack: the WIT image of
/// Gooey's typed values (gooey.control.v1 TypedValue).
interface types {
  /// A terminal colour: an RGB, or unset (the terminal's default).
  record color { set: bool, red: u8, green: u8, blue: u8 }

  variant value {
    text(string),
    int(s64),
    boolean(bool),
    float(f64),
    /// Nanoseconds.
    duration(s64),
    color(color),
    /// A UTF-8 JSON document: how lists, records and maps cross.
    json(string),
    /// An encoded image file's bytes (PNG, JPEG, GIF, BMP, ICO).
    image(list<u8>),
  }

  /// One argument as the document wrote it, before anything runs.
  variant arg-shape {
    /// A backtick literal: its text.
    literal(string),
    /// A bound .Path: the path, without the dot.
    bound(string),
  }

  /// Where markup may call a function.
  flags positions { value, event }

  record function-info { name: string, positions: positions }

  /// The cases of `value`, in its order.
  enum kind { text, int, boolean, float, duration, color, json, image }

  /// What a function takes and gives.
  record signature {
    name: string,
    /// The kind of each argument. The last is also the kind of every
    /// argument after it.
    parameters: list<kind>,
    /// The kind of a result.
    returns: kind,
  }

  /// Why a pack produced no value. The message is shown as written.
  variant call-error {
    unknown-function(string),
    bad-arguments(string),
    failed(string),
  }
}

/// What every pack exports.
interface functions {
  use types.{value, arg-shape, function-info, call-error};

  /// The functions this pack defines, in its inventory order.
  describe: func() -> list<function-info>;
  /// The load-time checks for one call site: arity, literal-only
  /// arguments, literal values. Runs once per site, when the page loads.
  check: func(name: string, args: list<arg-shape>) -> result<_, call-error>;
  /// Runs a function on its arguments' current values.
  call: func(name: string, args: list<value>) -> result<value, call-error>;
}

/// What a pack may export beside `functions`: the types its functions
/// take and give. A function it does not name takes text, and may give any
/// value.
interface signatures {
  use types.{signature};

  /// Each entry names a function `describe` lists, once.
  signatures: func() -> list<signature>;
}

world pack {
  export functions;
}
```

Rules every pack keeps (the host checks the first four, §7.4):

- `describe` lists at least one function and at most `functions`
  (§7.1).
- Each name follows markup's function grammar, `[A-Za-z_][A-Za-z0-9_]*`,
  is at most `name_bytes` long, and is unique.
- Each function has at least one position.
- Every string a pack returns is valid UTF-8.
- `check` is the whole of a site's load-time validation. A site whose
  `check` passed may still get `failed` from `call`, which renders as a
  value (§4), never as a load error.
- `call` gets exactly as many arguments as the site wrote. A pack keeps no
  state between calls that changes a result: the host may start a new
  instance at any call (§7.4).

## 4. Surface 2: values and errors

**Into a pack.** At load, each argument becomes an
`arg-shape`: `literal(text)` for a backtick literal, `bound(path)` for a
`.Path`. At a call, each argument of a function whose types the pack does
not say (below) becomes `text(strings.ToValidUTF8(Arg.String(), "\uFFFD"))`, read on the UI
goroutine before the call, so a pack cannot drop a dependency by not
reading one. The `ToValidUTF8` is the one difference from native: a
lifted string that is not UTF-8 is an error in wasmtime, and a bound
value can hold anything (an `fs:Read` of a binary file). No parity case
holds invalid UTF-8.

**Out of a pack.** In text (a value position, or an event's string
target), a result shows as `{{.Path}}` over its Go type does: `7`,
`1m30s`, `#ff0000`; `json` shows as the document itself. An `image` has no
text and is a failure there. It goes in `<Image Src="{{p:Draw .Rows}}">`,
which takes nothing else. That site has no place for an error's text: a
call that fails, and bytes that are no picture, draw a red cross. A
function whose types say it gives something else is a load error.

**Typed functions.** A pack may also export
`gooey:pack/signatures@0.1.0`, which says for each function it names the
kinds of its arguments and of its result. (It is an interface of its own,
and not a `gooey:pack@0.2.0` as §2 expected: a pack without it still
loads, and the host keeps one contract.) The host refuses a load whose list
names a function `describe` does not, names one twice, or gives one more
than 32 parameters. Then:

- An argument crosses as its parameter's kind. A literal is spelled as an
  `<x:Property>`'s `Default` of that type is (`json` as JSON), and a bound
  value must be of the kind's Go type, except that an `int` also goes
  where a `float` is wanted and that anything but an image goes where
  `json` is. What can never fit is a load error. No page can give a pack
  an `image` yet.
- An event's result may go into a property of its type:

| Result | `<x:Property>` types it can go into, beside `string` |
|---|---|
| `text` | `any` |
| `int` | `int`, `float`, `any` |
| `boolean`, `float`, `duration`, `color` | the type of that name, `any` |
| `json` | `records` (a list of objects), `series` (a list of numbers), `any` |
| `image` | `image`, `any`; not `string` |

- Such a property cannot show a failure, so the page must have a string
  property beside it, named like it with `Error` at the end (`Rows` and
  `RowsError`), or it does not load. A failure is written there and leaves
  the target as it was; the next success clears it.
- A result of another kind than the pack said is a failure.
- A target of another type than the result is a load error, and so is a
  target that is not a string for a function whose types the pack does not
  say.
- Any other value position is still text: `{{p:Count .Rows}}` shows a
  number and cannot set an attribute that wants one.

**Gooey value ↔ WIT case,** for the kinds `control.v1` names:

| Gooey (Go) | `value` case |
|---|---|
| `string` | `text` |
| `int` | `int` (s64; Go's `int` is 64 bits on wasm) |
| `bool` | `boolean` |
| `float64` | `float` |
| `time.Duration` | `duration` (nanoseconds) |
| `render.Color` | `color` (`set` false is the terminal default) |
| `any` (lists, records, maps) | `json` (UTF-8 JSON) |
| encoded image bytes | `image` |

The host does not parse `json`. The player does for a typed target, with
`UseNumber`: a whole number that fits is an `int` and any other a
`float64`, and in `records` a `null` is `""`, since a template cannot show
a field with no type. It has `control.v1` `any_json`'s fidelity: nested
values lose their Gooey kinds (a duration is a number of nanoseconds, a
color its `#rrggbb`, or `#aarrggbb` with an alpha), and NaN and the infinities do not cross; an argument
that holds one is a failure at the call. So is a see-through color for a
`color` parameter, whose record has no alpha.

**What a failure looks like.** A failure at load is a load error; a
failure at a call is a value, the text `ERROR: <prefix>:<Fn>: <message>`,
the same "ERROR: …" convention `handlers/net` and `handlers/fs` deliver.
A failed value is cached like any computed: it is evaluated again when an
argument changes, so a site with no bound argument does not retry. That
is intended; a reload retries. The player's `<message>` for each failure:

| Failure | At load (`check`) | At a call (`call`) |
|---|---|---|
| `pack(unknown-function(m))`, `pack(bad-arguments(m))`, `pack(failed(m))` | `m`, exactly as the pack wrote it | `m` |
| `trapped(m)` | `package "<id>": the pack trapped: m` | `the pack trapped: m` |
| `out-of-fuel` | `package "<id>": the pack ran past its fuel limit` | `the pack ran past its fuel limit` |
| `out-of-memory` | `package "<id>": the pack ran past its memory limit` | `the pack ran past its memory limit` |
| `timed-out` | `package "<id>": the pack ran past its time limit` | `the pack ran past its time limit` |
| `result-too-large(m)` | | `m` |
| `disabled(m)` | `m` | `m` |
| `not-loaded(id)` | `package "<id>" is not loaded` | `package "<id>" is not loaded` |
| an `image` where text goes | `<Fn> gives image, which text cannot show; …`, when the pack says so | `the pack returned image, which text cannot show` |
| a result of another kind than the pack said | | `the pack returned <case>; it says <case>` |

`<case>` is the WIT case name (`text`, `int`, `boolean`, `float`,
`duration`, `color`, `json`, `image`). Markup wraps a load error as it wraps any
provider's (`markup: {{str:Pad …}}: Pad width must be a backtick
literal, not .W — …`), so a pack's own message reads the same natively and
through WASM.

**The host's strings.** A trap message is the `Display` of the `Trap`
that `downcast_ref::<Trap>()` finds in wasmtime's error, or else the
error's top-level message (an invalid UTF-8 string from the pack is such
an error); the pack engine has `wasm_backtrace_max_frames(None)`, so
neither holds a backtrace. When the pack wrote to stderr during that
call, `; stderr: ` and the first non-empty line it wrote follow (a Go
panic's `panic: …` line). A pack that calls `exit` is
`trapped("exited with code <n>")`, where `<n>` is the code that reaches
the host: `wasi:cli/exit@0.2` has only `exit(result)`, so a Go
`os.Exit(3)` arrives as code 1 (measured on wasmtime-wasi 52 by Task 4).
Every message the host passes on (a pack's `call-error` text, a trap
message, a stderr line) is cut to at most `message_bytes` bytes at a
UTF-8 boundary, with `…` appended when cut.

## 5. Surface 3: the host interface the player calls

File `hosts/wit/packs.wit` (package `gooey:host@0.1.0`, beside
`world.wit`), exactly:

```wit
/// The WASM packages a document declares in <Gooey.Packages>
/// (docs/specs/2026-12-21-gooey-packs-wasm.md). The host reads, checks,
/// limits and runs each pack; the player only names them.
interface packs {
  use gooey:pack/types@0.1.0.{value, arg-shape, function-info, signature, call-error};

  record digest-mismatch { declared: string, actual: string }

  /// Why `load` loaded nothing.
  variant load-error {
    /// The host's policy does not allow this package, or its source.
    refused(string),
    /// No file at source, or, offline, no cached copy of a gooey:// source.
    not-found(string),
    digest-mismatch(digest-mismatch),
    /// The component imports an interface the host does not grant a
    /// pack: its name, with its version.
    forbidden-import(string),
    /// A bad digest, too many packages, not a regular file, too large,
    /// not a component, a feature the host turns off, another contract
    /// version, a link error, no gooey:pack/functions@0.1.0 export, too
    /// little memory or too few instances, memories or tables to start,
    /// a bad describe, an id already loaded, or a fetch that failed.
    invalid(string),
    /// It trapped while starting or in describe.
    trapped(string),
  }

  /// Why `check` or `call` produced no value.
  variant call-failure {
    /// The pack answered with an error.
    pack(call-error),
    /// The pack trapped; the host discarded the instance.
    trapped(string),
    out-of-fuel,
    out-of-memory,
    not-loaded(string),
    /// The call ran past the host's wall-clock deadline.
    timed-out,
    /// The result is larger than the host takes.
    result-too-large(string),
    /// The pack failed too often; the host no longer runs it.
    disabled(string),
    /// Too many of the pack's event calls are still running.
    busy(string),
  }

  /// An event call that ended: the number `start` gave it, and its
  /// answer.
  record finished-call { call: u64, answer: result<value, call-failure> }

  /// Holds the packs loaded from now on to strict mode: none calls another
  /// (docs/specs/2026-12-24-gooey-pack-grants.md §6). Nothing ends it. An
  /// error if a pack loaded before is one that strict mode refuses.
  strict: func() -> result<_, string>;
  /// The ids of the page's WASM packages as the page is now, in its order: a
  /// pack may call only those above it. The player says so before it loads
  /// any, and again when the page changes. An error if a pack that stays
  /// calls one that is no longer above it.
  declare: func(ids: list<string>) -> result<_, string>;
  /// Loads the pack at source, a slash-separated path relative to the
  /// player's root (its `/`), or a `gooey://` URL the host fetches
  /// (docs/specs/2026-12-22-gooey-pack-registry.md), checks its sha256
  /// against digest ("sha256:" and 64 lowercase hex digits), and returns
  /// what it defines.
  load: func(id: string, source: string, digest: string) -> result<list<function-info>, load-error>;
  /// What a loaded pack says its functions take and give: empty for one
  /// that says nothing, or is not loaded.
  signatures: func(id: string) -> list<signature>;
  check: func(id: string, name: string, args: list<arg-shape>) -> result<_, call-failure>;
  /// Runs a function and waits for it: for a value, which the page is
  /// being drawn with.
  call: func(id: string, name: string, args: list<value>) -> result<value, call-failure>;
  /// Starts a function for an event, off the player's thread, and returns
  /// the call's number. The function may wait: for a file, a server, a
  /// program.
  start: func(id: string, name: string, args: list<value>) -> result<u64, call-failure>;
  /// The event calls that ended since the player last asked. Never
  /// blocks.
  finished: func() -> list<finished-call>;
}
```

`hosts/wit/world.wit` gains one line, `import packs;`, as the first line
of `world player`, above `import process;` (§1's merge order). A package
is named by its document `Id` in every call; the host keeps one loaded
pack per `Id`.

The player's load error for a failed `load` is `package "<id>"
(<Source>): <message>`, where `<Source>` is the document's attribute and
`<message>` is:

| Case | `<message>` |
|---|---|
| `refused(m)`, `not-found(m)`, `invalid(m)` | `m` |
| `digest-mismatch` | `<source> has digest <actual>; the document says <declared>` |
| `forbidden-import(name)` | `<source> imports <name>, which this host does not grant a pack` |
| `trapped(m)` | `the pack trapped while starting: m` |

Here `<source>` is the `source` the player passed to `load`: the joined
path, or the `gooey://` URL as written.

## 6. Surface 4: `<Gooey.Packages>` in the document

```xml
<Gooey xmlns:str="gooey.dev/packs/str"
       xmlns:sets="gooey.dev/handlers/sets">
  <Gooey.Packages>
    <Package Id="gooey.dev/packs/str" Mode="wasm"
             Source="packs/str.wasm" Digest="sha256:…"/>
    <Package Id="gooey.dev/handlers/sets" Mode="native"/>
  </Gooey.Packages>
  <Text>{{str:Upper .Who}}</Text>
</Gooey>
```

The body is unchanged when a package moves from native to WASM; the
`xmlns` value and the entry change (Ruling 2). `gooey.dev/packs/str` and
`gooey.dev/packs/sets` are the Ids this repo's tests and samples give the
WASM builds of `str` and `sets`; a document may choose any Id outside the
reserved prefixes.

### 6.1 What markup accepts

- `<Gooey.Packages>` is a property element of the top-level page's root.
  It takes no attributes in milestone 1 and holds `<Package>` elements
  only; whitespace between them is ignored, other text is an error.
- `<Package>` attributes: `Id` (required; the `xmlns` value that names
  the package), `Mode` (`native` or `wasm`; default `native`), `Source`
  and `Digest` (both required for `wasm`, refused for `native`). Each is
  a literal. No text.
- A `wasm` `<Package>` holds `<Want Access="…"/>` elements only: what the
  page asks that the package be allowed
  (docs/specs/2026-12-24-gooey-pack-grants.md §5). `Access` is a literal,
  and what it may say is the host's to judge. `markup.PackageWants` reads
  them.
- `Source` is a path as before, or `gooey://<host>[:<port>]/<name>` as
  the registry spec's "The document" says
  (docs/specs/2026-12-22-gooey-pack-registry.md). A path is relative to
  the document's directory: `fs.ValidPath` holds, it is not `.`, and it
  does not start with a scheme (`^[a-z][a-z0-9+.-]*:`). `Digest` is
  `sha256:` and 64 lowercase hex digits.
- A `wasm` entry's `Id` may not start with a reserved prefix,
  `gooey.dev/handlers/` or `wonderforge.io/gooey/` (Ruling 2's static
  half; the dynamic half is in §6.2). An `Id` is refused when, folded
  with `strings.ToLower`, it contains a reserved prefix anywhere, so no
  lookalike that would read as a trusted pack is accepted, whatever
  precedes the prefix: a case change, one or more schemes, userinfo, or
  any other text (`Gooey.dev/handlers/str`,
  `https://u@gooey.dev/handlers/str`; Rulings 8 and 9).
- When one `<Package>` (or the block) has several faults, the error
  reported is the first in §6.2's row order (Ruling 7).
- A `native` entry names a package the host registered as a native
  provider, in either registry; with one, it changes nothing. A provider
  for an `Id` in `Context.LoadedPackages` is a WASM package's, not a
  native one, so a `native` entry with that `Id` is refused as one the
  host has no native provider for.
- The check that an `Id` is named by an `xmlns:` reads the page only.
  An include or a control reaches a page-declared WASM package through
  its own `xmlns:` declaration: the registries are process-wide.
- A `wasm` entry whose `Id` the run already loaded must name the same
  `Source` and `Digest` as that first load (Ruling 6).
- `<Gooey>`'s property elements are `<Gooey.Resources>` and
  `<Gooey.Packages>`; any other is a load error (the existing rule,
  reworded).
- A document with no `<Gooey.Packages>` builds exactly as before.

The reader is `markup.Packages(src)`, returning one `PackageDecl{ID,
Mode, Source, Digest}` per entry in document order (no build, no
context, the same shape as `markup.Declarations`). It applies every rule
above that needs no registry. The build applies them again, checks each
`native` entry against the registries, and requires each `wasm` entry's
`Id` in `Context.LoadedPackages` with the same `Source` and `Digest`.
`Context.LoadedPackages` is a `map[string]PackageDecl`: each package the
host loaded this run, as its first load declared it.

### 6.2 What loads, and every load error

The player reads the block before it builds the page (§8.4 gives the
order). Before any `load`, it refuses a `wasm` entry whose `Id` has a
provider in either registry (Ruling 2's dynamic half: the player does not
register every native pack, so the static prefixes in §6.1 cover the
rest). For each `wasm` entry it then calls `packs.load(id, source,
digest)` (or, for an `Id` this run already loaded with the same `Source` and
`Digest`, reuses its functions without a `load`) and registers a markup
provider for `Id`: always both a value provider and a handler provider,
so a site in either position reaches the pack's own rules (a function
that lists only the other position gets §6.2's player message; an
unlisted function goes to `check` and gets `unknown-function`), never
markup's host-facing "no registered provider" error (Ruling 10). A
call site runs `packs.check` at load; a value site becomes a
`prop.NewComputed` that reads every argument and runs `packs.call`; an
event site becomes a command that reads the arguments and runs
`packs.start` when the event fires, and delivers the text to its target
when the call ends (§7.5). An event site with no `| into` target is a load
error.

Load errors from markup (each prefixed `markup: `):

| Input | Message |
|---|---|
| An attribute on `<Gooey.Packages>` other than `Strict` (`Discovery`, `DefaultMode`, …) | `<Gooey.Packages> takes no attribute but Strict in this version, got <Name>; list each package in a <Package> element` |
| `Strict` with a value other than `true` | `<Gooey.Packages Strict="<value>">: a page can only turn strict mode on, with Strict="true"` |
| A child other than `<Package>` | `<Gooey.Packages> holds <Package> elements only, got <<Name>>` |
| Text other than whitespace in `<Gooey.Packages>` | `<Gooey.Packages> holds <Package> elements only, got text "<text>"` |
| `<Gooey.Packages>` in a control or include file | `<Gooey.Packages> belongs to the page; a control or include may not declare packages` |
| `<Package>` with no `Id` | `<Package> needs an Id` |
| Two entries with one `Id` | `<Package Id="<id>"> is declared twice` |
| An `Id` that no `xmlns:` in the page names | `<Package Id="<id>"> is declared, but no xmlns: in this document names it` |
| `Mode` of `http`, `serve` or `temporal` | `<Package Id="<id>" Mode="<mode>">: mode <mode> is not supported yet; this version runs native and wasm packages` |
| Any other `Mode` | `<Package Id="<id>" Mode="<mode>">: the modes are native and wasm` |
| An attribute other than the four (`Endpoint`, …) | `<Package Id="<id>"> does not accept the attribute <Name>` |
| A child element other than `<Want>` (`<Package.Configuration>`, …) | `<Package Id="<id>"> holds <Want> elements only, got <<Name>>` |
| Text other than whitespace in `<Package>` | `<Package Id="<id>"> takes no text` |
| A `{{…}}` in an attribute | `<Package Id="<id>"> <Name> is read once, at load, and must be a literal` |
| A `<Want>` with another attribute than `Access` | `<Package Id="<id>">: <Want> takes Access only, got <Name>` |
| A `<Want>` without an `Access` | `<Package Id="<id>">: <Want> needs an Access, as in Access="fs:docs"` |
| A `{{…}}` in an `Access` | `<Package Id="<id>">: a <Want>'s Access is read once, before the page opens, and must be a literal` |
| Anything in a `<Want>` | `<Package Id="<id>">: <Want> takes no content` |
| A `<Want>` in a `native` entry | `<Package Id="<id>" Mode="native"> takes no <Want>: a native package is the host's own` |
| `wasm` without `Source` or `Digest` | `<Package Id="<id>" Mode="wasm"> needs Source and Digest` |
| `native` with `Source` or `Digest` | `<Package Id="<id>" Mode="native"> takes no Source or Digest: a native package is the host's own` |
| A `native` entry the host has no native provider for | `<Package Id="<id>" Mode="native">: this host has no native package "<id>"` |
| A `wasm` `Id` under a reserved prefix | `<Package Id="<id>" Mode="wasm">: "<id>" is a native package of this host; a WASM package needs an Id of its own` |
| A `gooey://` `Source` not of the form | `<Package Id="<id>">: Source "<s>": a gooey:// Source is gooey://<host>[:<port>]/<name>: <reason>` |
| `Source` starting with another scheme | `<Package Id="<id>">: Source "<s>": only a file beside the document or a gooey:// URL is supported in this version` |
| Any other bad `Source` (absolute, `..`, empty, `.`) | `<Package Id="<id>">: Source "<s>" must be a path relative to the document's directory, with no ".."` |
| A bad `Digest` | `<Package Id="<id>">: Digest "<d>" must be sha256: and 64 lowercase hex digits` |
| A `wasm` entry the host did not load | `<Package Id="<id>" Mode="wasm">: this host does not load WASM packages` |
| A `wasm` entry whose `Source` or `Digest` differs from the run's first load of its `Id` | `<Package Id="<id>" Mode="wasm">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them` |
| A root property element other than the two (`<Gooey.Nope>`) | `<Gooey> does not accept the property element <Gooey.<Name>>; the root's slots are <Gooey.Resources> and <Gooey.Packages>` (replaces today's "the root's only slot is <Gooey.Resources>") |

In the `gooey://` row, `<reason>` is the first that applies, checked in
this order on the text after `gooey://` (the authority is the text up to
the first `/`, the path the rest):

1. A `?` or `#` anywhere, or an `@` in the authority:
   `it takes no user, query or fragment`.
2. The host (inside `[…]` when the authority starts with `[`, the whole
   authority when no `]` follows; else up to the first `:`) is not a DNS
   name (labels `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?` joined by `.`, at
   most 253 bytes) or, bracketed, an IPv6 address with no zone:
   `host "<host>" is not a lowercase DNS name or an IP address`, quoting
   the host as written, brackets included. Two more hosts are bad, with
   the same reason (rulings of 2026-12-22,
   docs/specs/2026-12-22-gooey-pack-registry.md):
   - A bracketed host followed by anything but nothing or a `:`
     (`gooey://[::1]x/a`, `gooey://[::1]]/a`); the quoted host is then
     the whole authority (Ruling 5).
   - A host a URL parser reads as IPv4, its last label all digits or
     `0x` and hex digits, that is not a canonical dotted quad: four
     labels, each `0` or a number from 1 to 255 with no leading zero.
     So `127.1`, `0x7f.1`, `2130706433`, `127.0.0.01` and `h.0x1` are
     bad, and `127.0.0.1` is good (Ruling 6).
3. A `:` after the host whose port is not `[1-9][0-9]{0,4}` up to 65535:
   `port "<port>" is not a number from 1 to 65535`.
4. An `@` or `:` in the path:
   `it takes no tag or digest; the Digest attribute pins the pack`.
5. The path does not match
   `^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`:
   `repository "<name>" is not lowercase segments of letters and digits joined by "/", with ".", "_" or "-" inside a segment`.
6. The path is longer than 255 bytes or has more than 16 segments (the
   limits `gooey-registry` serves; Ruling 9):
   `repository "<name>" is longer than 255 bytes or 16 segments`.

`markup/testdata/gooey-sources.json` holds the cases, good and bad, each
bad one with its reason.

Load errors from the host (§5 `load-error`, in §7.2's order; the player
wraps each as §5 says):

| Input | Case and string |
|---|---|
| The host's policy refuses WASM packs | `refused("this host does not grant WASM packages")` |
| More than `packages` loads in one run, or a digest not yet compiled once `packages` digests were compiled in it (Ruling 17) | `invalid("a document may load at most <n> WASM packages")` |
| `digest` is not `sha256:` and 64 lowercase hex digits | `invalid("digest <d> must be sha256: and 64 lowercase hex digits")` |
| A gooey:// source and policy.remote is false | `refused("<source>: this host does not fetch packs from a server")` |
| A gooey:// source that SourceUrl::parse refuses | `refused("<source>: a pack's gooey:// Source must be gooey://<host>[:<port>]/<name>")` |
| A gooey:// source whose reference.resolve_registry() differs from SourceUrl::registry() | `invalid("<source>: <registry> is not a Gooey server's address; gooey://<registry> is sent to <resolved>")` |
| No cache root (cache_dir is None and dirs::cache_dir has none), unless policy.offline with `policy.stores` | `invalid("<source>: there is no user cache directory to keep packs in")` |
| policy.offline and no good cache entry | `not-found("<source>: <digest> is not in the pack cache, and gooey is offline")`; with `policy.stores`, `is not in a pack store or the pack cache` (`is not in a pack store` with no cache root), and at the end `; in <store>, <reason>` for each store whose entry was passed over: `sha256/<hex> has digest <actual>`, or why it could not be read |
| Connect or TLS; `<registry>` is `host[:port]`, an IPv6 host in brackets | `invalid("<source>: cannot reach <registry>: <error>. Check that its server is running, or put the package's file beside the page and name that file in Source")`; `gooey pull` leaves out the last sentence |
| A redirect to another origin | `refused("<source>: the server redirected to <url>; gooey follows a redirect only to <origin>, the Source's own origin")` |
| A redirect whose `Location` carries a user name or a password | `refused("<source>: the server redirected to a URL with credentials; gooey sends none")` |
| The same, for a public registry (`PackPolicy::public_registries`) | the row above, ending `, the Source's own origin, and for a pack's bytes to <download origin>` |
| A public registry that answers a guest's token request with another status than success, 401 or 403 | `invalid("<source>: the server answered <code> <reason> to a guest's token request")` |
| One whose answer to it is over 64 KiB | `invalid("<source>: the server's answer to a guest's token request is more than 65536 bytes")` |
| A `PackPolicy::public_registries` entry that is not of hosts | the cannot-start row, with `the registry of a public registry is "<value>", not host or host:port` (or `the downloads of …`) as its error |
| A public registry whose answer to a guest's token request holds no token | `invalid("<source>: the server answered a guest's token request without a token")` |
| A sixth redirect | `invalid("<source>: the server redirected more than 5 times")` |
| 401 or 403 | `refused("<source>: the server asks for credentials; gooey sends none")` |
| Any other status that is not success | `invalid("<source>: the server answered <code> <reason> for <digest>")` |
| Streamed past `component_bytes` | `invalid("<source> is more than <limit> bytes; a pack may be at most <limit>")` |
| The body ends early | `invalid("<source>: the download broke off: <error>")` |
| The fetch passes fetch_time | `invalid("<source>: the fetch took more than <fetch_time>")` |
| The cache directory, the part file or the rename fails | `invalid("<source>: cannot write the pack cache: <io error>")` |
| `Remote::new` cannot build its runtime, or a fetch or pull cannot build its `reqwest::Client` | `invalid("<source>: cannot start a fetch: <error>")` |
| A status with no canonical reason | `invalid("<source>: the server answered <code> for <digest>")` |
| The cache's `sha256` directory resolves outside the cache root (checked before any read, removal, request or write) | `invalid("<source>: cannot read the pack cache: it leads outside the cache root")` |
| Step (g): a read of the new entry that fails other than by digest; `<error>` names the entry `sha256/<hex>` and "the cache root", e.g. `sha256/<hex>: no such file in the cache root` | `invalid("<source>: cannot read the pack cache: <error>")` |
| `source` is not a slash-separated relative path with no empty, `.` or `..` element (a leading `/` included) | `refused("<source>: a pack's Source must be a path relative to the document's root")` |
| `source` leads outside the root after canonicalising (a symlink out) | `refused("<source>: a pack's Source must name a file inside the document's root")` |
| No such file | `not-found("<source>: no such file in the document's root")` |
| Not a regular file (a directory, a FIFO, a device) after canonicalising | `invalid("<source> is not a regular file")` |
| Unreadable | `invalid("<source>: <io error>")` |
| Larger than `component_bytes` (a file, or a fetch's `Content-Length`) | `invalid("<source> is <n> bytes; a pack may be at most <limit>")` |
| The sha256 differs (a file, a cache entry or fetched bytes) | `digest-mismatch({declared, actual})` |
| Not a component | `invalid("<source> is not a WebAssembly component: <error>")` |
| Needs a feature the pack engine turns off (§7.4) | `invalid("<source> is not a WebAssembly component: <error>")` (wasmtime's error names the feature) |
| A `canon lift` or `canon lower` uses a string encoding other than `utf8` | `invalid("<source> uses <encoding> strings; a pack must use utf8")` |
| Imports a `gooey:pack/…` interface at a version other than 0.1.0 | `invalid("<source> is built for gooey:pack@<v>; this host runs gooey:pack@0.1.0")` |
| Imports a capability its package was not granted (docs/specs/2026-12-24-gooey-pack-grants.md) | `refused("<source> <what it does>, which this package is not allowed to do; to allow it, start gooey with --allow …")` |
| Imports another namespace's interface, and the package that offers it may not be called, is missing, or offers something else (docs/specs/2026-12-24-gooey-pack-grants.md §6); not in strict mode | `refused("<source> calls the package "<id>", <why>")` or `invalid("<source> uses <interface><rule>")` |
| Imports anything else outside §7.3's set (a `gooey:pack/…@0.1.0` interface other than `types` included) | `forbidden-import("<interface name with version>")`, the first in the component's import order |
| Linking fails (an import whose type does not match the host's) | `invalid("<source> cannot be linked: <error>")` |
| No `gooey:pack/functions@0.1.0` export | `invalid("<source> does not export gooey:pack/functions@0.1.0: <error>")` |
| The limiter refuses a memory growth while it starts, whether the start fails at once or traps after | `invalid("<source> needs more memory than <limit> bytes to start")` |
| The limiter refuses an instance, memory or table while it starts | `invalid("<source> needs more than <limit> <instances, memories or tables> to start")` |
| Traps or runs out of fuel or time while starting or in `describe` (other than the two limiter rows above) | `trapped("<message>")`, as §4 |
| `describe` breaks a §3 rule | `invalid("<source>: describe: <rule>")`, `<rule>` one of: `lists no function`; `lists <n> functions; a pack may list at most <limit>`; `a name is <n> bytes; a name may be at most <limit>`; `<name> is not a markup function name`; `<name> is listed twice`; `<name> has no position`; `a string is not UTF-8` (a name, or a string `describe` handed a host import); `lists more than <fuel> bytes; a pack may list at most <limit> functions, and a name may be at most <limit> bytes` (§7.4) |
| `signatures` breaks a rule | `invalid("<source>: signatures: <rule>")`, `<rule>` one of: `entry <n> names no function it describes`; `<name> is listed twice`; `<name> has <n> parameters; a function may have at most 32`; `a string is not UTF-8`, as for `describe`; `lists more than <fuel> bytes; a pack may list at most <limit> functions, and a name may be at most <limit> bytes, and a function may have at most 32 parameters` (§7.4) |
| An `Id` already loaded | `invalid("package \"<id>\" is already loaded")` |

In the `gooey://` rows (docs/specs/2026-12-22-gooey-pack-registry.md),
`<origin>` is `https://<registry>`, or `http://<registry>` when
`allows_http` holds (that milestone's Ruling 3); `<resolved>` is
`reference.resolve_registry()`, which differs from
`SourceUrl::registry()` as `docker.io` becomes `index.docker.io` (its
Ruling 4); and `<fetch_time>` is the limit as `Duration`'s `Debug`
writes it (`60s`). A transport refusal
of a `NoRedirect` request or of another origin is the credentials row
(only a token request does either); any reqwest error before a status
line that is not a timeout (connect, TLS, a malformed response) is the
`cannot reach <registry>` row. The digest-mismatch row covers fetched
bytes too, and then nothing is cached.

Load errors from the player:

| Input | Message |
|---|---|
| A `wasm` `Id` with a provider in either registry (before any `load`) | `<Package Id="<id>" Mode="wasm">: "<id>" is a native package of this host; a WASM package needs an Id of its own` |
| A `wasm` `Id` this run loaded with another `Source` or `Digest` (before any `load`) | `<Package Id="<id>" Mode="wasm">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them` |
| A value site of a function that lists only `event` | `{{<p>:<Fn> …}} is in a value position, but <Fn> is an event function of package "<id>": invoke it from an event attribute` |
| An event site of a function that lists only `value` | `<Fn> is a value function of package "<id>": write {{<p>:<Fn> …}} where a binding goes` |

A call site naming a function the pack does not list goes to `check`,
so the pack's own `unknown-function` message is the error, as natively.
The player's `--check` exits 1 with the error on stderr, as for any load
error.

## 7. Surface 5: the Rust host

### 7.1 How `gooey-host` learns of packs

```rust
// hosts/rust/gooey-host/src/packs.rs
pub struct PackLimits {
    /// Fuel for each describe, check or call (Ruling 3).
    pub call_fuel: u64,        // default 100_000_000
    /// Fuel for starting an instance.
    pub start_fuel: u64,       // default 100_000_000
    /// Wall-clock backstop for a start, describe, check or call.
    pub event_fuel: u64,         // §7.5, default 2,000,000,000
    pub event_time: Duration,    // §7.5, default 60 s
    pub events: usize,           // §7.5, default 8
    pub call_deadline: Duration, // default 2 s
    /// Total wall time one pack may spend in starts, describes, checks
    /// and calls in a run, event calls aside (Ruling 6).
    pub call_time: Duration,     // default 10 s
    /// The total of all linear memories in one instance's store.
    pub memory_bytes: usize,   // default 64 << 20
    /// Per store: core instances, memories, tables, and elements per table.
    pub instances: usize,      // default 64
    pub memories: usize,       // default 8
    pub tables: usize,         // default 16
    pub table_elements: usize, // default 1 << 20
    /// The largest pack file the host reads.
    pub component_bytes: u64,  // default 32 << 20
    /// WASM packages one run may load.
    pub packages: usize,       // default 16
    /// How many packages deep a call may go, the first one included, when
    /// packages call each other.
    pub chain: usize,          // default 8
    /// Functions one describe may list, and the longest name.
    pub functions: usize,      // default 256
    pub name_bytes: usize,     // default 64
    /// The largest text, json or image result.
    pub result_bytes: usize,   // default 1 << 20
    /// The longest message passed on (cut, not refused, §4).
    pub message_bytes: usize,  // default 1024
    /// The most bytes one get-random-bytes call returns.
    pub random_bytes: u64,     // default 4096
    /// The stderr kept per call, for trap messages.
    pub stderr_bytes: usize,   // default 4096
    /// Failing calls (trapped, out of fuel, out of memory, timed out)
    /// after which the host disables a pack for the run.
    pub failures: u32,         // default 3
    /// The time to connect to a pack server
    /// (docs/specs/2026-12-22-gooey-pack-registry.md).
    pub fetch_connect: Duration, // default 10 s
    /// The time one whole fetch of a pack may take.
    pub fetch_time: Duration,    // default 60 s
}
/// Whether WASM packs load at all, their limits, and what the person who
/// started the host lets each package reach.
pub struct PackPolicy {
    /// `false` refuses every load with `load-error::refused`.
    pub wasm: bool,            // default true (Ruling 1)
    /// Strict mode: a pack calls no other pack
    /// (docs/specs/2026-12-24-gooey-pack-grants.md §6).
    pub strict: bool,          // default false
    pub limits: PackLimits,
    /// What each package may reach, and the policy that decides it
    /// (docs/specs/2026-12-24-gooey-pack-grants.md).
    pub grants: Vec<Grant>,    // default empty
    pub decider: Arc<[u8]>,    // default DEFAULT_POLICY
    /// `false` refuses every `gooey://` source with `load-error::refused`
    /// (docs/specs/2026-12-22-gooey-pack-registry.md).
    pub remote: bool,          // default false
    /// Read `stores` and the pack cache only: a miss is `load-error::not-found`.
    pub offline: bool,         // default false
    /// The registries fetched over http: `host` or `host:port`, as
    /// `SourceUrl::registry` writes them; one without a port matches any.
    pub insecure_registries: Vec<String>, // default empty
    /// Read-only directories laid out as the cache is, looked in before it.
    pub stores: Vec<PathBuf>,  // default empty
    /// The pack cache's root; `None` asks `remote::default_cache_dir()`.
    pub cache_dir: Option<PathBuf>, // default None
    /// The packs' compiled code, kept between runs; `None` compiles them in
    /// each run. `gooey` opens `remote::default_compiled_dir()`.
    pub compiled: Option<CompiledPacks>, // default None
}
impl Default for PackLimits { /* the defaults above */ }
impl Default for PackPolicy { /* the defaults above, limits: default */ }

/// The WASI interfaces a pack may import, without their versions.
pub const RUNTIME_IMPORTS: &[&str];
/// What a pack may import as well outside strict mode: they reach nothing.
pub const HARMLESS_IMPORTS: &[&str];
/// The type-only interface every pack imports.
pub const TYPES_IMPORT: &str = "gooey:pack/types@0.1.0";
/// What an import list needs, or why it fails §7.2 step 9.
pub struct Needs<'a> { pub capabilities: Vec<Capability>, pub packs: Vec<&'a str /* the interface */>, pub absent: Vec<&'a str> }
pub enum ImportProblem<'a> { OtherContract(&'a str /* the version */), Forbidden(&'a str /* the name */) }
pub fn check_imports<'a>(imports: impl IntoIterator<Item = &'a str>, strict: bool) -> Result<Needs<'a>, ImportProblem<'a>>;

pub struct PackHost { /* the pack engine, its epoch ticker (started at the first load), the root, the policy, the loaded packs */ }
impl PackHost {
    /// `root` is the host directory that is the player's `/`.
    pub fn new(root: PathBuf, policy: PackPolicy) -> wasmtime::Result<PackHost>;
}
impl crate::player::gooey::host::packs::Host for PackHost {
    fn load(&mut self, id: String, source: String, digest: String)
        -> Result<Vec<FunctionInfo>, LoadError>;
    fn check(&mut self, id: String, name: String, args: Vec<ArgShape>)
        -> Result<(), CallFailure>;
    fn call(&mut self, id: String, name: String, args: Vec<Value>)
        -> Result<Value, CallFailure>;
}
```

The `instances`, `memories`, `tables` and `table_elements` defaults are
not measured; the plan's Task 4 checks that every built pack loads under
them and records what each needed.

`PlayerOptions` gains `pub packs: PackPolicy`; `run_player` builds a
`PackHost` from `opts.dir` and it, keeps it in the player's store data,
and links `gooey:host/packs` and `gooey:host/process` with their
per-interface `add_to_linker`. `gooey` passes `remote: true` and its
`--offline`, `GOOEY_OFFLINE`, `GOOEY_PACK_STORES` and `GOOEY_INSECURE_REGISTRIES` settings for
a run, `--check` and `gooey pull`
(docs/specs/2026-12-22-gooey-pack-registry.md). The pack bindings come from
`bindgen!({ path: "../../wit", world: "gooey:pack/pack@0.1.0", with: {
"gooey:pack/types": crate::player::gooey::pack::types } })`, so one
`Value` type serves both sides (§2). `lib.rs` re-exports `PackPolicy`
and `PackLimits`. The workspace gains three dependencies in
`hosts/rust/Cargo.toml`'s `[workspace.dependencies]`, each already in
`Cargo.lock`: `sha2 = "0.10"` (through wasmtime) and
`wasmtime-wasi-io = "52"` (through wasmtime-wasi; the pack linker links
`wasi:io/error` through `wasmtime_wasi_io::bindings`, which
wasmtime-wasi does not re-export), used by `gooey-host` as
`sha2.workspace = true` and `wasmtime-wasi-io.workspace = true`; and
`serde_json = "1"`, a `gooey-host` dependency
(`serde_json.workspace = true`), for the tests that read the parity
cases (§9) and for `gooey pull`'s manifests.

### 7.2 Loading

In order, each step's failure being the §6.2 host row:

1. `policy.wasm`, else `refused`.
2. Fewer than `packages` loads so far this run and, for a digest this
   run has not compiled, fewer than `packages` digests compiled this
   run, whether their loads succeeded or not (Ruling 17: reloads cannot
   compile and cache an unbounded number of components).
3. `digest` is `sha256:` and 64 lowercase hex digits.
4. For a `source` starting `gooey://`
   (docs/specs/2026-12-22-gooey-pack-registry.md), in order: (a)
   `policy.remote`; (b) `SourceUrl::parse`, then the rewrite check: a
   `Reference::with_digest(url.registry(), url.name, digest)` whose
   `resolve_registry()` differs from `url.registry()` is the rewrite
   row, before any read or request; then, for each of `policy.stores` in
   order, read `<store>/sha256/<hex>` through steps 5–7 against the store,
   and a match goes on to step 8 with those bytes, while any other outcome
   goes on to the next store and changes nothing; (c) the cache root, refused with the cache-escape row when its
   `sha256` directory resolves outside it; (d) read
   `<root>/sha256/<hex>` through steps 5–7 against the cache root, and a
   match goes on to step 8 with those bytes; a missing entry stays
   missing and any other outcome removes the entry; (e) `policy.offline` → the offline row; (f) fetch into the
   cache; (g) read the new entry through steps 5–7, a mismatch being
   `digest-mismatch` and any other failure the cache-read row, and go on
   to step 8 with its bytes. Any other `source` is slash-separated,
   relative, and has no empty, `.` or `..` element; then
   `process::host_dir(root, "/" + source)` maps it.
5. Canonicalise it and require it under the canonical root (a symlink
   out is refused here, as the read-only preopen refuses it for the
   player's own reads); then require a regular file, before opening it.
6. Open it. On unix the open walks from the canonical root one
   component at a time with `openat` and `O_NOFOLLOW` (`O_DIRECTORY` for
   each directory, `O_NONBLOCK` for the file), so a directory or the
   file swapped for a symlink after step 5 is refused, not followed
   (§6.2's unreadable row). Then it requires the opened file to be a
   regular file and, on unix, the one step 5 checked (the same device
   and inode; else `invalid("<source>: the file changed between its
   check and its open")`, the same row). A cache entry that changed is
   looked at again from step 5, up to 8 times in all: two hosts that
   fetch one digest at once each rename their copy over it. On Windows the file is opened
   by its canonical path: a link swapped in between step 5 and the open
   is followed, and neither the walk nor the same-file check runs; the
   digest pin still bounds what such a swap can load. Then it reads the
   file once, through `take(component_bytes + 1)`, refusing more than
   `component_bytes`. The bytes hashed are the bytes compiled.
7. Take its sha256 and compare it with `digest`.
8. Compile it with the pack engine. One compile per digest per run: a
   second package with the same digest reuses the `Component`. With
   `policy.compiled` set, `src/compiled.rs` keeps the compiled code there
   between runs, in a file for each digest, wasmtime version and set of
   engine settings (#799). The steps above still run at every load: the
   bytes are read and their digest checked first. Each file starts with a
   sha256 of its name and code, which wasmtime's own cache does not have:
   one that does not match is compiled again and replaced (#803). That
   finds damage, not malice, so the directory is the user's own, as the pack
   cache is, and no pack can write to it (`fs` is read-only). A directory
   that cannot be used is a note on `gooey`'s stderr and a compile in each
   run, not an error.
9. `check_imports` over `component_type().imports()`: a name matches when
   it is `TYPES_IMPORT` exactly, or a `RUNTIME_IMPORTS` entry followed by
   `@0.2.` and digits. An interface of a namespace other than `gooey` and
   `wasi` is for another package to offer, but not in strict mode
   (docs/specs/2026-12-24-gooey-pack-grants.md §6). Not in strict mode
   either, `HARMLESS_IMPORTS` pass, and so does any other `wasi` interface,
   with nothing behind it (§7.3). A `gooey:pack/…` import
   at a version other than
   `0.1.0` is `OtherContract`; anything else (any other
   `gooey:pack/…@0.1.0` interface included) is `Forbidden`, the first in
   import order.
10. Link and pre-instantiate (`PackPre`); a link error and a missing
    export are `invalid` (§6.2's two rows).
11. Start an instance (§7.4) and read `describe`, applying §3's rules to
    what it gave (§7.4).
12. Keep it under `id`, and return the functions.

### 7.3 What a pack is linked with

The pack's linker holds the capability interfaces, each of whose calls
asks the grants (docs/specs/2026-12-24-gooey-pack-grants.md §4), and
otherwise only the `RUNTIME_IMPORTS` interfaces, linked one
by one with wasmtime-wasi's per-interface p2 `add_to_linker` functions
(the body of `p2::add_to_linker_with_options_sync` without its
`wasi:sockets` lines; the plan's Task 4 names the public pieces it uses),
over a context that grants nothing: no arguments,
no environment, no preopened directory, an empty stdin, stdout to a sink
the host discards, the real wall clock and random source with
`max_random_size(random_bytes)`, and no network. `RUNTIME_IMPORTS` is
exactly the measured set (§2):

```
wasi:cli/environment, wasi:cli/exit, wasi:cli/stdin, wasi:cli/stdout,
wasi:cli/stderr, wasi:cli/terminal-input, wasi:cli/terminal-output,
wasi:cli/terminal-stdin, wasi:cli/terminal-stdout,
wasi:cli/terminal-stderr, wasi:io/error, wasi:io/poll, wasi:io/streams,
wasi:clocks/monotonic-clock, wasi:clocks/wall-clock,
wasi:filesystem/types, wasi:filesystem/preopens, wasi:random/random
```

- **Asked for and not given** (#791; not in strict mode). A language's runtime
  imports all it could ever use: Python and .NET ask for `wasi:sockets`,
  whatever the pack does. A `wasi` interface that is not a capability's and not
  in the list above is linked to functions that end the call, `it called
  <interface>#<function>, which this host gives no pack`. None of the host's
  own code stands behind them, so there is nothing to grant. An interface of
  types alone, in any namespace, asks for nothing. `HARMLESS_IMPORTS`,
  `wasi:random/insecure` and `insecure-seed`, are linked to the host's: they
  give random numbers, as `wasi:random/random` does.
- **The clock never waits**, but in an event call (§7.5). The host links its own
  `wasi:clocks/monotonic-clock`: `now` and `resolution` are WASI's, and
  `subscribe-duration` and `subscribe-instant` return a pollable that is
  ready at once (§1).
- **stderr** goes to a sink of the host's own (not `MemoryOutputPipe`):
  it keeps the first `stderr_bytes` written since the current call began,
  accepts and drops the rest, never reports `Closed` and never traps. The
  host empties it when each start, describe, check or call begins.

### 7.4 Limits, instances, and reading results

- **The engine.** A dedicated `Engine` for packs: `consume_fuel(true)`,
  `epoch_interruption(true)`, `wasm_backtrace_max_frames(None)` (the
  setting the deprecated `wasm_backtrace(false)` names), and
  `wasm_gc`, `wasm_function_references`, `wasm_threads`,
  `wasm_stack_switching`, `wasm_component_model_async` and
  `wasm_memory64` off (a component that needs one fails to compile,
  §6.2). Its `max_wasm_stack` is wasmtime's default, 512 KiB; with the
  player's 8 MiB it fits the player's 16 MiB thread. The player's engine
  does not change.
- **Strings and lists the host lifts.** Each store's hostcall fuel
  (`set_hostcall_fuel`) is `4 * result_bytes`, so no string or list a pack
  hands the host (a result, a describe name, a call-error message, an
  import's argument) is decoded or copied past that bound. A result whose
  lift runs out of it is `result-too-large`, with the message of a result
  over `result_bytes` but `more than <fuel>` in place of its length, which
  the lift never reached; a describe list past it, with its names, is the
  `invalid` row "lists more than <fuel> bytes", and so is a signatures list. A
  pack argument to a host import that
  runs out of it is reported the same way; `call_time` bounds a pack that
  repeats it (Ruling 13). Only `utf8` strings are loaded
  (§6.2). The load
  scan reads the string options of `canon lift` and `canon lower` only;
  the other intrinsics that take them (`task.return`, `stream.*`,
  `future.*`, `error-context.*`) fail to compile while the engine keeps
  component-model async and error-context off, so turning either on also
  extends the scan.
- **The deadline.** One ticker thread per `PackHost`, started at its first
  `load` (a run with no pack starts none), calls `increment_epoch` every
  10 ms and stops when the `PackHost` drops; each
  start, describe, check and call sets `set_epoch_deadline` to
  `call_deadline` in ticks. Its trap is `timed-out`. Fuel stays the main
  limit; no test reaches the deadline.
- **The store.** Each instance has its own `Store` with a
  `ResourceLimiter` that allows linear memory up to `memory_bytes` in
  total across the store's memories, at most `instances`, `memories` and
  `tables`, at most `table_elements` per table, and records whether it
  refused a growth.
- **Fuel.** Starting an instance sets `start_fuel`; each `describe`,
  `check` and `call` first sets the fuel to `call_fuel`.
- **Reading results.** The host reads `describe`, `signatures`, `check` and
  `call` through typed functions that give it values of its own
  (`Vec<FunctionInfo>`, `result<value, call-error>`), copied while wasmtime
  lifts them. It must be then: the canonical ABI lets a pack free a result
  in its export's `post-return`, and wasmtime's `TypedFunc::call` runs that
  before it returns. (Until 2026-12-24 the host read raw pointers
  (`WasmStr`, `WasmList`) after the call. A Go pack hid that; a Rust or a
  JavaScript pack was refused or gave garbage,
  [#790](https://github.com/WonderForgeLabs/gooey/issues/790).) The hostcall
  fuel above bounds every copy, `4 * result_bytes` for one answer. The
  smaller limits are checked on the copy: `functions` and `name_bytes`,
  `result_bytes`, and `message_bytes`, to which a message is cut. A result
  over `result_bytes` is `result-too-large("the pack returned <n> bytes; a
  result may be at most <limit>")`.
- **Failures.** A call that fails with a wasmtime error drops the
  instance, and the next call starts a new one from the `PackPre`; a
  failure starting that instance is the call's failure, classified the
  same way (at `load` the start's failures are §6.2's rows instead): `Trap::OutOfFuel` → `out-of-fuel`; `Trap::Interrupt` →
  `timed-out`; any trap after the limiter refused a growth, or a start the
  limiter refused → `out-of-memory`; an `I32Exit(n)` → `trapped("exited
  with code <n>")`; anything else → `trapped` with §4's message.
- **Disabling.** After `failures` failing calls of one pack in a run, the
  host stops running it: later checks and calls get `disabled("package
  \"<id>\" failed <n> times and is disabled for this run")` without
  running. That bounds a page with many failing sites (each costs up to
  10 ms of fuel and a 1–3 ms restart) to `failures` such calls per pack.
  The host also sums the wall time of each pack's starts, describes,
  checks and calls; once the total passes `call_time`, later checks and
  calls get `disabled("package \"<id>\" used more than <limit> of call
  time and is disabled for this run")` (Ruling 6).
- Checks and value calls run on the player's thread, inside its `packs`
  import, one at a time.

### 7.5 Event calls

An event function may wait: for a file, a server, a program. So `start`
runs it off the player's thread and returns a number, and `finished`
returns the calls that ended since it was last asked.

- **Each runs on an instance and a thread of its own.** Nothing a pack
  keeps in memory passes from one event call to the next, or between them
  and the value calls. Calls end in their own order. When two of them have
  one target, it keeps the answer to the one that was started last, one
  that was `busy` included (`markup.Target.ForCall`).
- **It has limits of its own:** `event_fuel`, `event_time` with waiting
  included, and at most `events` running for one pack; one more is `busy`.
  Memory is each instance's. The time does not count toward `call_time`,
  which is there because the page waits for those calls.
- **The clock waits**, up to the end of `event_time`, unlike §7.3's.
- **A call stuck where neither fuel nor the deadline reaches it** (a host
  call that does not return) is answered `timed-out` 2 seconds after its
  time. Its thread counts as running until it ends.
- Failures count toward `failures` with every other call's. A disabled pack
  starts nothing.
- **The player asks** for `finished` every 20 ms while a call runs, and not
  otherwise: the host cannot call into a component that is running.
- A call from a page that has since been loaded again still ends, into the
  old page.

## 8. Surface 6: the Go side

### 8.1 The pure core each pack follows

Root module, no `markup` or `prop` import:

```go
// handlers/pure: the shape of a pack's logic as pure functions.
package pure

// Arg is one argument as the document wrote it.
type Arg struct {
    Literal bool   // a backtick literal
    Text    string // the literal's text; "" for a bound argument
    Path    string // the bound path, without its dot; "" for a literal
}

// Pack is a pack's logic.
type Pack struct {
    // Names is the inventory, in AllNames' order.
    Names []string
    // Check is every load-time check for one call site: arity,
    // literal-only arguments, literal values, unknown functions.
    Check func(fn string, args []Arg) error
    // Eval runs fn on its arguments' current text. Total for any
    // arguments whose site passed Check.
    Eval func(fn string, args []string) (string, error)
}
```

- `handlers/str/strcore` (package `strcore`) holds `var Pack pure.Pack`
  and the function names, `Ellipsis`, `Check` and `Eval`, moved out of
  `handlers/str` with their error texts unchanged. It imports `render`.
- `handlers/sets/setscore` (package `setscore`) does the same for sets,
  with `Split`, `Canonical`, `GroupNames` and the falsey table. It
  imports the root `gooey` package for `AllowGroups` and
  `SortAllowNames`, which costs the WASM pack about 0.4 MB (§2) and keeps
  one statement of the groups.
- `handlers/str` and `handlers/sets` keep every exported name they have
  (`URI`, `New`, `Provider`, the `Name…` constants, `AllNames`, and
  `Ellipsis`, `Split`, `Canonical`, `GroupNames`), each now a thin
  forward to the core.

### 8.2 The native adapter

`handlers/pure/purenative` (package `purenative`):
`func Values(p pure.Pack) markup.ValueProvider`. `NewValue` builds the
`pure.Arg` list from `Call.Args` (`IsLiteral`, the literal's `String`,
`Path`), returns `p.Check`'s error as the load error, and otherwise
returns `prop.NewComputed` over a function that reads every argument's
`String()` first, then runs `p.Eval`. An `Eval` error renders as
`ERROR: <prefix>:<Fn>: <error>` (no native `str` or `sets` function
returns one after `Check`). `strhandlers.Provider.NewValue` and
`sethandlers.Provider.NewValue` call it.

### 8.3 The WASM build of a pack

Module `hosts/packs` (`github.com/WonderForgeLabs/gooey/hosts/packs`,
`go 1.27.1`, `replace github.com/WonderForgeLabs/gooey => ../..`,
requiring `go.bytecodealliance.org/pkg` as the player does), in
`go.work` and vendored:

```
hosts/packs/build.sh       regenerates wit/ from ../wit; builds $OUT/<pack>.wasm, $OUT/digests.txt and the sample pages
hosts/packs/wit/           generated bindings (committed, wasip1-tagged), and
hosts/packs/wit/exports/export_gooey_pack_functions/functions.go   the export body (wasip1): forwards to packrt
hosts/packs/wit/exports/export_gooey_pack_signatures/signatures.go the same for signatures
hosts/packs/packrt/        native-testable: describe/check/call over a registered implementation
hosts/packs/str/main.go    wasip1: registers packrt.FromPure(strcore.Pack)
hosts/packs/sets/main.go   wasip1: registers packrt.FromPure(setscore.Pack)
hosts/packs/fixture/main.go  wasip1: the misbehaving test pack (§10)
```

```go
// hosts/packs/packrt
type Function struct{ Name string; Value, Event bool; Types *Types }
type Types struct{ Parameters []Kind; Returns Kind } // the pack's signature; nil says nothing
type Shape struct{ Literal bool; Text string } // the literal's text, or the bound path
type Kind uint8 // KindText, KindInt, KindBoolean, KindFloat, KindDuration, KindColor, KindJSON, KindImage: the WIT order
type Value struct{ Kind Kind; Text string; Int int64; Bool bool; Float float64; Color Color }
type ErrorKind uint8 // UnknownFunction, BadArguments, Failed
type Error struct{ Kind ErrorKind; Message string }
type Impl struct {
    Functions []Function // at least one
    Check     func(fn string, args []pure.Arg) error
    Call      func(fn string, args []Value) (Value, error) // each of the kind fn's Types say
}
func FromPure(p pure.Pack) Impl // every name a value function; Call wraps Eval's text
func Register(i Impl)           // panics on an Impl with no function
func Describe() []Function
func Check(fn string, args []Shape) *Error // Impl.Check; for an unlisted fn, UnknownFunction with its message, or `unknown function "<fn>"` when it returns nil; else BadArguments
func Call(fn string, args []Value) (Value, *Error) // an unlisted fn is UnknownFunction, with Check's message for it; an argument of another kind than fn takes is BadArguments("argument <n> is <case>; <fn> takes <case>"); Impl.Call's error is Failed
```

`build.sh` regenerates the bindings with componentize-go 0.5.4,
`--ignore-toml-files -d ../wit -w gooey:host/capable-pack bindings
--pkg-name github.com/WonderForgeLabs/gooey/hosts/packs/wit`, tags and
formats them as `hosts/player/build.sh` does, and builds each pack from
its own directory (`hosts/packs/<pack>`), so there with `-d ../../wit`,
and with `GOFLAGS` extended by `-trimpath -buildvcs=false`.
`digests.txt` has one line per pack a document declares (every pack but
the tests' `fixture.wasm`, whose digest the tests compute),
`sha256:<hex>  <file>`. Each page of `hosts/player/samples/modules` is
copied beside the packs with its `Digest="@<pack>@"` filled in.

### 8.4 The player's side

`hosts/player/packs` (native-testable) is the player's view of §5:

```go
type Position uint8 // ValuePosition = 1 << 0, EventPosition = 1 << 1
type Function struct{ Name string; Positions Position }
type Shape struct{ Literal bool; Text string }
type Kind uint8 // as packrt's
type Value struct{ Kind Kind; Text string } // Text for KindText only
type FailureKind uint8 // FailPack, FailTrapped, FailOutOfFuel, FailOutOfMemory, FailNotLoaded, FailTimedOut, FailResultTooLarge, FailDisabled
type Failure struct{ Kind FailureKind; Message string } // Error() is §4's call-time message
type LoadErrorKind uint8 // LoadRefused, LoadNotFound, LoadDigestMismatch, LoadForbiddenImport, LoadInvalid, LoadTrapped
type LoadError struct{ Kind LoadErrorKind; Message, Declared, Actual string }
type Host interface {
    Load(id, source, digest string) ([]Function, error) // *LoadError
    Check(id, fn string, args []Shape) error            // *Failure
    Call(id, fn string, args []Value) (Value, error)    // *Failure
}
// Register refuses, before any Load, a wasm entry whose Id has a
// provider in either registry (Ruling 2) or that this run loaded with
// another Source or Digest (Ruling 6). It then loads each wasm entry
// through h with source path.Join(dir, Source), or Source unchanged when
// it starts gooey://, reusing the functions of an Id this run already
// loaded, and registers its providers. dir is
// path.Dir of the document's name. It returns every package loaded this
// run, as first declared, for Context.LoadedPackages. A nil h loads
// nothing.
func Register(h Host, dir string, decls []markup.PackageDecl) (map[string]markup.PackageDecl, error)

// Forget revokes every provider Register registered, so the next
// document starts with only the natives (load.Document's step (a));
// Register calls it first too.
func Forget()
```

- **Source.** `Source` is relative to the document's directory; the
  player passes `path.Join(path.Dir(name), Source)` and the host resolves
  that against `/`. They differ for a document below the root
  (`/sub/page.gooey`). A `gooey://` `Source` is passed unchanged
  (docs/specs/2026-12-22-gooey-pack-registry.md).
- **Text that reaches a terminal.** Pack results drawn into cells are
  made safe by the renderer (gooey#672). Every message built from pack or
  host text that the player writes outside the renderer (load errors,
  call failures, its stderr, `--snapshot`'s rows) escapes C0 controls,
  DEL and C1 controls as `\xNN` / `\u00NN` first.
- **Arguments.** Each argument is sent as §4 says,
  `strings.ToValidUTF8(Arg.String(), "\uFFFD")`.
- **The wasip1 `Host`** over the generated `gooey_host_packs` binding is
  `hosts/player/wit/exports/export_wasi_cli_run/packs.go`, `witHost{}`.
  Every mode that loads a document passes it: a run, `--check`,
  `--snapshot`, and the Web branch's `--view`.
- **`load.Document` and `load.Check`** take a `packs.Host` as their last
  argument. `load.Document`, in order: (a) removes the providers the
  previous call registered for WASM packages (the registries are
  process-wide; the player runs one document, the tests run several);
  (b) registers the natives; (c) reads `markup.Packages` and runs
  `packs.Register`, whose Ruling 2 check runs before any `Load`; (d) sets
  `Context.LoadedPackages` and builds. Every build of the content it
  returns, a hot reload's included, reads the page once and runs (c) and
  (d) on those bytes, so a reload treats `<Gooey.Packages>` as a fresh
  load does (Ruling 16): a reload may add or drop packages within a run,
  an entry it drops loses its providers, an entry it adds loads through
  the host, and a changed `Source` or `Digest` of an `Id` this run
  already loaded stays refused (Ruling 6). The page's `<x:Property>`
  declarations are read again with it: one declared with the same `Type`
  keeps its value. When a build fails, in
  `packs.Register` or after it, the content registers the packages of the
  last page that built again, and keeps its properties: the App keeps that page on screen, and a
  row an `ItemsView` realizes later resolves its providers then. Each of
  those packages is one the host loaded this run, as declared, so this
  loads nothing and is refused nothing.
- **`load.Snapshot(fsys, name, host, cols, rows)`** builds the page,
  composes one frame and returns its rows, each right-trimmed and with
  its controls escaped as above, joined by newlines with a final
  newline. `load.ParseSize(s)` reads `COLSxROWS`, each from 1 to 1000, else the error `--snapshot "<s>": want COLSxROWS,
  each from 1 to 1000`. The player's argv grammar is `[player, "/<file>"]`,
  `[player, "--check", "/<file>"]` or `[player, "--snapshot",
  "<COLS>x<ROWS>", "/<file>"]`; anything else is the error `usage: player
  [--check | --view [--render=cells|desktop] | --snapshot COLSxROWS |
  --wants | --packages] /<file>` (`--wants` prints what the page's packages
  ask for, docs/specs/2026-12-24-gooey-pack-grants.md §5, and `--packages`
  which WASM packages it declares, `load.Packages`, docs/functions.md), and a file argument that is
  not a path under `/` is the error `"<arg>" is not a file path under /;
  usage: player [--check | --snapshot COLSxROWS] /<file>` (run.go's `%q
  is not a file path under /; %s`, with the new usage). `--snapshot` prints the
  snapshot on stdout and exits 0. It exists so the host's tests can
  compare a page through WASM with the same page natively; `gooey` does
  not expose it.

## 9. Surface 7: builds, CI and artifacts

- `hosts/packs/build.sh` (§8.3) beside `hosts/player/build.sh`; both
  regenerate committed bindings from `hosts/wit`.
- `ci.yml`'s `rust` job, after "Build the player": build the packs into
  `$RUNNER_TEMP/packs` and export `GOOEY_PACKS_DIR`; extend "Check the
  generated bindings" to `hosts/packs/wit`; extend the wasip1 vet to
  `hosts/packs/...`, excluding the generated imports and the generated
  `wit/exports/wit_exports`, which trips vet's `unsafeptr` check as the
  imports do (the hand-written `export_gooey_pack_functions` is still
  vetted); upload
  `gooey-packs` (the packs but the fixture, `digests.txt` and the sample
  pages).
- The Rust pack tests read `GOOEY_PACKS_DIR`. Unset, they skip with a
  printed note; with `CI` set, an unset `GOOEY_PACKS_DIR` fails them.
- The discovery matrix vets and tests `hosts/packs` natively like any
  nested module (its wasip1 files carry the tag).
- Shared fixtures: `handlers/str/testdata/parity.json` and
  `handlers/sets/testdata/parity.json`, read by a Go test natively and
  by a Rust test through the WASM pack; `hosts/packs/testdata/parity-page.gooey`
  and its expected screen `parity-page.txt`, compared natively by the
  player's Go test (with `xmlns:str="gooey.dev/handlers/str"` and
  `xmlns:sets="gooey.dev/handlers/sets"`) and through WASM by the Rust
  test, which rewrites those two `xmlns` values to `gooey.dev/packs/str`
  and `gooey.dev/packs/sets` and adds their `wasm` entries.

Case file schema:

```json
{"cases": [
  {"name": "Pad counts cells", "fn": "Pad",
   "args": [{"bound": "A", "text": "日本"}, {"literal": "6"}],
   "want": "日本  "},
  {"name": "Pad width is a literal", "fn": "Pad",
   "args": [{"bound": "A", "text": "x"}, {"bound": "W", "text": "6"}],
   "load_error": "Pad width must be a backtick literal, not .W — a width is load-time configuration, resolved when the page loads"}
]}
```

An argument is `{"literal": text}` or `{"bound": path, "text": current
value}`; a case has exactly one of `want` and `load_error`. A literal
holds no backtick, and no case holds invalid UTF-8 (§4). Natively the
case runs as `<Text>[{{ns:Fn …}}]</Text>` and the screen must read
`[want]`, or the build error must contain `load_error`; through WASM,
`check` must fail with `load_error` exactly, or `call` must return
`text(want)`.

## 10. Review Focus inputs

Each is pinned to a test in the plan's tasks. The fixture pack's
functions are listed in the plan's Task 0; the tests name its prefix
`fx`.

- **A pack that loops** (`Loop`): `out-of-fuel`; the value reads `ERROR:
  fx:Loop: the pack ran past its fuel limit`; the next call works on a
  new instance. A pack that sleeps (`Sleep`) ends the same way, without
  waiting. After `failures` failing calls, or `call_time` of total call
  time, the pack is `disabled`.
- **A pack that traps** (`Panic`, a nil-map write): `trapped`, with
  `; stderr: panic: assignment to entry in nil map`, through the host and
  through the player, which keeps running. `Exit` is `trapped("exited
  with code 1")`; `Hungry` is `out-of-memory`; `Mojibake` (invalid
  UTF-8) is `trapped`; `Big` is `result-too-large`.
- **Every kind of value** (`SameInt` and the others) crosses to a pack and
  back as it was, through the host and through the player.
- **A pack that returns another kind than it said:** the failure names
  both, and a target that is not text keeps its value.
- **A digest mismatch:** `digest-mismatch` naming both digests; the
  player's `--check` exits 1.
- **A missing or unsafe file:** `not-found`; a `Source` with `..`, a
  leading `/` or a symlink out of the directory: `refused`; a FIFO:
  `invalid`, without blocking.
- **A name collision with a native pack:** a `wasm` entry whose `Id` is
  `gooey.dev/handlers/str` is a load error (markup's reserved prefix, and
  the player's registry check for an `Id` outside it); `--check` exits 1
  and the host sees no `load`. Two entries with one `Id` are a load
  error.
- **A pack that imports a capability:** `forbidden-import` naming the
  interface. The test uses the player component, which imports
  `gooey:host/packs` and `gooey:host/process`; `check_imports` is
  unit-tested with `wasi:sockets/tcp@0.2.12`.

## 11. After milestone 1

What milestone 1 left, and where each part stands on 2026-12-24.

- **Capability imports:** done for `env`, `fs`, `net` and `exec`
  (docs/specs/2026-12-24-gooey-pack-grants.md §4). `RUNTIME_IMPORTS` stays the
  runtime set; a grant adds named interfaces per package. The interceptor
  that would also see each call to a function (#637) is not built.
- **Grants are OPA decisions** (Ruling 4): done, as
  docs/specs/2026-12-24-gooey-pack-grants.md. Environment profiles are
  not: a program that embeds the host can put its own policy in.
  `<Package.Configuration>` with host-supplied secrets comes with them.
- **Event functions that wait:** done (§7.5).
- **Typed arguments and results:** done (§4, "Typed functions"). A value
  position other than text and `<Image Src>`, and an image from a page to a
  pack, are not.
- **Packs from a registry:** done, as `gooey://` sources
  (docs/specs/2026-12-22-gooey-pack-registry.md).
- Not built: `https://` and wasm-pkg sources, discovery, signatures, a
  compiled-component cache across runs, an import check with wasmparser
  before compiling, and `http`, `serve` and `temporal` modes.
