# Packs as WASM packages, milestone 1: `str` and `sets`

Date: 2026-12-21. Status: contract, for the owner's approval. Epic: #633.
Stacked on the `gooey` runner (PR #659). The design it builds on is
`docs/specs/2026-12-21-packages-and-wasm-functions.md` (§3 the document,
§5–§6 packs are components and the host keeps every rule, §12 the
function contract). The plan is `docs/plans/2026-12-21-gooey-packs-wasm.md`.

This document is the contract: every surface between the parts is stated
here once, before any task starts, so that tasks that run in parallel
never need it patched.

## 1. Decisions

The owner's direction:

- 2026-12-21: "start building the packs as packages in wasm also"; earlier
  the same day, "we want packs via wasm is really what we want", and
  "allowlist and policy belong to the host".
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
- Stacked on PR #659. The Web engine branch (`feat/gooey-web`) adds
  `gooey:host/view` to `hosts/wit/world.wit`; this change is additive
  (a new file and one line in `world player`), so the two merge.

Calls made in this contract, each with what it costs if it is wrong:

| Call | Why | Cost if wrong |
|---|---|---|
| Lists and records cross as `json(string)`, not as a WIT tree | WIT has no recursive types (measured, §2); JSON is already Gooey's wire spelling of `any` (`control.v1` `TypedValue.any_json`) and what `http` mode will send | A pack that returns a record pays one JSON encode and decode; a later typed tree is a `gooey:pack@0.2.0` |
| In milestone 1 the player sends every argument as `text`, rendered by `markup.Arg.String` | That is the rendering every native pack sees, so parity holds by construction | A pack that wants a typed argument waits for a later contract version that declares parameter kinds |
| A value or event result reaching markup must be `text` | Markup's value providers return a `*prop.Property[string]` and `Target.Deliver` takes a string | A pack cannot yet feed a typed property; the other kinds are carried but rendered as an error (§4) |
| The host reads the pack file, not the player | The grant stays in the host: it decides which files a pack may come from, and the player cannot hand it bytes it built | The host must resolve `Source` against the document's directory itself (§7.2) |
| A `Mode="wasm"` package whose `Id` is a native pack's URI replaces the native provider for that document | "The body never changes when a package moves" (packages design §3): `xmlns:str="gooey.dev/handlers/str"` runs natively without the entry and as WASM with it. A pack imports nothing, so replacing a native capability gains it nothing | A document can shadow a native namespace on purpose; two entries with one `Id` are still a load error |
| Fuel, not epochs, bounds a call | Deterministic: a looping fixture fails the same way on every machine, so the tests need no timing. Fuel is enabled on a pack-only engine, so the player pays nothing | Fuel is wasm instructions, not wall time; §7.4 closes the one gap that measured (sleep) |
| A pack's clock never waits: `subscribe-duration` and `subscribe-instant` return a pollable that is ready at once | Measured: `time.Sleep` in a pack blocks the player for the whole sleep and uses almost no fuel (§2) | A pack that sleeps on purpose spins to its fuel limit instead; no pure pack needs to wait |
| After a trap the host discards the instance and starts a new one at the next call | Measured: a trapped component instance refuses every later call ("cannot enter component instance"); a new one from the pre-instantiated component took 0.2–1 ms | A pack that keeps trapping costs a fresh start per call; packs are pure, so no state is lost |
| WASM packages are allowed by default, with no imports | A pack can only compute inside its fuel and memory caps, as markup itself can | A host that wants none sets `PackPolicy.wasm` to `false` (§7.1) |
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
  enum (in an earlier draft), a flags type, records, `result<_, E>`, and a type-only
  interface `use`d from another interface. No feature was refused. WIT
  itself refuses a recursive type: wasm-tools says "type `value` depends
  on itself" for `variant value { text(string), items(list<value>) }`.
  An interface and a world may not share a name ("duplicate item named
  `pack`"), hence `interface functions` in `world pack`.
- **Sizes** (built with `GOFLAGS=-trimpath -buildvcs=false`): `str`
  2,797,920 bytes (797,584 with `gzip -9`); the `sets` slice 3,221,344
  bytes (915,770 gzipped). Importing the root `gooey` package costs a
  pack about 0.4 MB over one that imports only `render`. Two clean builds
  of `str` on one machine gave the same sha256. Without `-trimpath` the
  component holds absolute module-cache and toolchain paths; with it,
  the build info still names the replaced module's directory, so digests
  can differ between checkouts. Cross-machine reproducibility is not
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
  pages); 2 MiB refuses it at instantiation.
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
  player, 2026-12-21, `docs/specs/2026-12-21-gooey-runner-design.md`
  §4.3 on PR #651) proved the bridge itself: the player imports a
  function interface and the host serves it by calling the pack.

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

world pack {
  export functions;
}
```

Rules every pack keeps:

- `describe` names follow markup's function grammar,
  `[A-Za-z_][A-Za-z0-9_]*`, are unique, and each has at least one
  position.
- `check` is the whole of a site's load-time validation. A site whose
  `check` passed may still get `failed` from `call`, which renders as a
  value (§4), never as a load error.
- `call` gets exactly as many arguments as the site wrote. A pack does
  not keep state between calls that changes a result: the host may
  start a new instance at any call (§7.4).
- The export name carries the version (`gooey:pack/functions@0.1.0`). A
  pack built for another version fails to load with `invalid` (§6.2).

## 4. Surface 2: values and errors

**Into a pack (milestone 1).** At load, each argument becomes an
`arg-shape`: `literal(text)` for a backtick literal, `bound(path)` for a
`.Path`. At a call, each argument becomes `text(Arg.String())`, read on
the UI goroutine. Every argument is read before the call, so a pack
cannot drop a dependency by not reading one.

**Out of a pack.** A `text` result is the value (value position) or what
`Target.Deliver` sets (event position). Any other case is a failure in
milestone 1.

**Gooey value ↔ WIT case,** for the kinds `control.v1` names:

| Gooey (Go) | `value` case |
|---|---|
| `string` | `text` |
| `int` | `int` (s64; outside Go's `int` range is `bad-arguments`) |
| `bool` | `boolean` |
| `float64` | `float` |
| `time.Duration` | `duration` (nanoseconds) |
| `render.Color` | `color` (`set` false is the terminal default) |
| `any` (lists, records, maps) | `json` (UTF-8 JSON) |
| encoded image bytes | `image` |

**What a failure looks like.** A failure at load is a load error; a
failure at a call is a value, the text `ERROR: <prefix>:<Fn>: <message>`,
the same "ERROR: …" convention `handlers/net` and `handlers/fs` deliver.
The player's `<message>` for each failure:

| Failure | At load (`check`) | At a call (`call`) |
|---|---|---|
| `pack(unknown-function(m))`, `pack(bad-arguments(m))`, `pack(failed(m))` | `m`, exactly as the pack wrote it | `m` |
| `trapped(m)` | `package "<id>": the pack trapped: m` | `the pack trapped: m` |
| `out-of-fuel` | `package "<id>": the pack ran past its fuel limit` | `the pack ran past its fuel limit` |
| `out-of-memory` | `package "<id>": the pack ran past its memory limit` | `the pack ran past its memory limit` |
| `not-loaded(id)` | `package "<id>" is not loaded` | `package "<id>" is not loaded` |
| a result that is not `text` | | `the pack returned <case>; markup takes text` |

`<case>` is the WIT case name (`int`, `boolean`, `float`, `duration`,
`color`, `json`, `image`). Markup wraps a load error as it wraps any
provider's (`markup: {{str:Pad …}}: Pad width must be a backtick
literal, not .W — …`), so a pack's own message reads the same natively and
through WASM.

`trapped`'s message, from the host: wasmtime's trap text, then, when the
pack wrote to stderr during that call, `; stderr: ` and the first
non-empty line it wrote (a Go panic's `panic: …` line). A pack that calls
`exit` is `trapped("exited with code <n>")`.

## 5. Surface 3: the host interface the player calls

File `hosts/wit/packs.wit` (package `gooey:host@0.1.0`, beside
`world.wit`), exactly:

```wit
/// The WASM packages a document declares in <Gooey.Packages>
/// (docs/specs/2026-12-21-gooey-packs-wasm.md). The host reads, checks,
/// limits and runs each pack; the player only names them.
interface packs {
  use gooey:pack/types@0.1.0.{value, arg-shape, function-info, call-error};

  record digest-mismatch { declared: string, actual: string }

  /// Why `load` loaded nothing.
  variant load-error {
    /// The host's policy does not allow this package.
    refused(string),
    /// No file at Source in the document's directory.
    not-found(string),
    digest-mismatch(digest-mismatch),
    /// The component imports an interface the host does not grant a pack.
    forbidden-import(string),
    /// Too large, not a component, not a gooey:pack@0.1.0 pack, a bad
    /// describe, or an id already loaded.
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
  }

  /// Loads the pack at source (a path relative to the document's
  /// directory), checks its sha256 against digest ("sha256:" and 64
  /// lowercase hex digits), and returns what it defines.
  load: func(id: string, source: string, digest: string) -> result<list<function-info>, load-error>;
  check: func(id: string, name: string, args: list<arg-shape>) -> result<_, call-failure>;
  call: func(id: string, name: string, args: list<value>) -> result<value, call-failure>;
}
```

`hosts/wit/world.wit` gains one line, `import packs;`, as the first line
of `world player`, above `import process;`. A package is named by its
document `Id` in every call; the host keeps one loaded pack per `Id`.

The player's load error for a failed `load` is `package "<id>"
(<source>): <message>`, where `<message>` is the case's string, and for
`digest-mismatch` is `<source> has digest <actual>; the document says
<declared>`.

## 6. Surface 4: `<Gooey.Packages>` in the document

```xml
<Gooey xmlns:str="gooey.dev/handlers/str"
       xmlns:sets="gooey.dev/handlers/sets">
  <Gooey.Packages>
    <Package Id="gooey.dev/handlers/str" Mode="wasm"
             Source="packs/str.wasm" Digest="sha256:…"/>
    <Package Id="gooey.dev/handlers/sets" Mode="native"/>
  </Gooey.Packages>
  <Text>{{str:Upper .Who}}</Text>
</Gooey>
```

### 6.1 What markup accepts

- `<Gooey.Packages>` is a property element of the top-level page's root.
  It takes no attributes in milestone 1 and holds `<Package>` elements
  only.
- `<Package>` attributes: `Id` (required; the `xmlns` value that names
  the package), `Mode` (`native` or `wasm`; default `native`), `Source`
  and `Digest` (both required for `wasm`, refused for `native`). Each is
  a literal. No child elements.
- `Source` in milestone 1 is a path relative to the document's
  directory: `fs.ValidPath` holds, it is not `.`, and it names no
  scheme. `Digest` is `sha256:` and 64 lowercase hex digits.
- A `native` entry changes nothing: the prefix resolves to the host's
  registered provider, as with no entry.
- A document with no `<Gooey.Packages>` builds exactly as before.

The reader is `markup.Packages(src)`, returning one `PackageDecl{ID,
Mode, Source, Digest}` per entry in document order (no build, no
context, the same shape as `markup.Declarations`). The build validates
the block again and, for each `wasm` entry, requires its `Id` in the new
`Context.LoadedPackages` set, which a host that loaded the package fills
in.

### 6.2 What loads, and every load error

The player reads the block before it builds the page. For each `wasm`
entry it calls `packs.load(id, source, digest)`, then registers a markup
provider for `Id`: a value provider when any function lists `value`, a
handler provider when any lists `event`. It removes any native provider
for `Id` from both registries, so the pack owns the URI for this
process. A call site runs `packs.check` at load; a value site becomes a
`prop.NewComputed` that reads every argument and runs `packs.call`; an
event site becomes a command that does the same when the event fires and
delivers the text to its target.

Load errors from markup (each prefixed `markup: `):

| Input | Message |
|---|---|
| An attribute on `<Gooey.Packages>` (`Discovery`, `DefaultMode`, …) | `<Gooey.Packages> takes no attributes in this version, got <Name>; list each package in a <Package> element` |
| A child other than `<Package>` | `<Gooey.Packages> holds <Package> elements only, got <<Name>>` |
| `<Gooey.Packages>` in a control or include file | `<Gooey.Packages> belongs to the page; a control or include may not declare packages` |
| `<Package>` with no `Id` | `<Package> needs an Id` |
| Two entries with one `Id` | `<Package Id="<id>"> is declared twice` |
| An `Id` that no `xmlns:` in the document names | `<Package Id="<id>"> is declared, but no xmlns: in this document names it` |
| `Mode` of `http`, `serve` or `temporal` | `<Package Id="<id>" Mode="<mode>">: mode <mode> is not supported yet; this version runs native and wasm packages` |
| Any other `Mode` | `<Package Id="<id>" Mode="<mode>">: the modes are native and wasm` |
| An attribute other than the four (`Endpoint`, …) | `<Package Id="<id>"> does not accept the attribute <Name>` |
| A child element (`<Package.Configuration>`, …) | `<Package Id="<id>"> takes no child elements in this version, got <<Name>>` |
| A `{{…}}` in an attribute | `<Package Id="<id>"> <Name> is read once, at load, and must be a literal` |
| `wasm` without `Source` or `Digest` | `<Package Id="<id>" Mode="wasm"> needs Source and Digest` |
| `native` with `Source` or `Digest` | `<Package Id="<id>" Mode="native"> takes no Source or Digest: a native package is the host's own` |
| `Source` with `://` | `<Package Id="<id>">: Source "<s>": only a file beside the document is supported in this version` |
| Any other bad `Source` (absolute, `..`, empty, `.`) | `<Package Id="<id>">: Source "<s>" must be a path relative to the document's directory, with no ".."` |
| A bad `Digest` | `<Package Id="<id>">: Digest "<d>" must be sha256: and 64 lowercase hex digits` |
| A `wasm` entry the host did not load | `<Package Id="<id>" Mode="wasm">: this host does not load WASM packages` |

Load errors from the host (§5 `load-error`, with the player's wrapper):

| Input | Case and string |
|---|---|
| The host's policy refuses WASM packs | `refused("this host does not grant WASM packages")` |
| `Source` leads outside the document's directory (a `..` after normalising, or a symlink out) | `refused("<source>: a pack's Source must name a file inside the document's directory")` |
| No such file | `not-found("<source>: no such file in the document's directory")` |
| A directory, or unreadable | `invalid("<source>: <io error>")` |
| Larger than the limit | `invalid("<source> is <n> bytes; a pack may be at most <limit>")` |
| The sha256 differs | `digest-mismatch({declared, actual})` |
| Not a component | `invalid("<source> is not a WebAssembly component: <error>")` |
| Imports anything outside §7.3's set | `forbidden-import("<interface name with version>")`, the first in the component's import order |
| No `gooey:pack/functions@0.1.0` export | `invalid("<source> does not export gooey:pack/functions@0.1.0: <error>")` |
| Traps while starting or in `describe` | `trapped("<message>")`, as §4 |
| `describe` breaks a §3 rule | `invalid("<source>: describe: <rule>")` |
| An `Id` already loaded | `invalid("package <id> is already loaded")` |

Load errors from the player's provider:

| Input | Message |
|---|---|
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
    /// Fuel for each check or call, and for describe.
    pub call_fuel: u64,       // default 100_000_000
    /// Fuel for starting an instance.
    pub start_fuel: u64,      // default 100_000_000
    /// The most linear memory one instance may have.
    pub memory_bytes: usize,  // default 64 << 20
    /// The largest pack file the host reads.
    pub component_bytes: u64, // default 32 << 20
    /// How much of a pack's stderr the host keeps per instance.
    pub stderr_bytes: usize,  // default 4096
}
pub struct PackPolicy {
    /// `false` refuses every load with `load-error::refused`.
    pub wasm: bool,           // default true
    pub limits: PackLimits,
}
impl Default for PackLimits { /* the defaults above */ }
impl Default for PackPolicy { /* wasm: true, limits: default */ }

/// The WASI interfaces a pack may import, without their versions.
pub const RUNTIME_IMPORTS: &[&str];
/// The type-only interface every pack imports.
pub const TYPES_IMPORT: &str = "gooey:pack/types@0.1.0";
/// The first import a pack may not have, or None.
pub fn forbidden_import<'a>(imports: impl IntoIterator<Item = &'a str>) -> Option<&'a str>;

pub struct PackHost { /* the pack engine, the root, the policy, the loaded packs */ }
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

`PlayerOptions` gains `pub packs: PackPolicy`; `run_player` builds a
`PackHost` from `opts.dir` and it, keeps it in the player's store data,
and links `gooey:host/packs` and `gooey:host/process` with their
per-interface `add_to_linker`. `gooey` passes `PackPolicy::default()`
for both a run and `--check`. The pack bindings come from
`bindgen!({ path: "../../wit", world: "gooey:pack/pack@0.1.0", with: {
"gooey:pack/types": crate::player::gooey::pack::types } })`, so one
`Value` type serves both sides (§2). `lib.rs` re-exports `PackPolicy`
and `PackLimits`. The crate gains one dependency, `sha2` 0.10 (already in
`Cargo.lock` through wasmtime).

### 7.2 Loading

In order, each step's failure being the §6.2 row:

1. `policy.wasm`, else `refused`.
2. Resolve `source`: `process::host_dir(root, "/" + source)` (which
   refuses `..`, a root and a drive), then canonicalise it and require
   it under the canonical root (a symlink out is refused here, as the
   read-only preopen refuses it for the player's own reads).
3. Read it, refusing a file over `component_bytes`; take its sha256 and
   compare it with `digest`.
4. Compile it with the pack engine. One compile per digest per run: a
   second package with the same digest reuses the `Component`.
5. Walk `component_type().imports()`; `forbidden_import` refuses the
   first name outside `RUNTIME_IMPORTS` (compared without the version,
   so any `wasi:…@0.2.x`) and `TYPES_IMPORT` (compared exactly).
6. Link and pre-instantiate (`PackPre`); a missing export is `invalid`.
7. Start an instance (§7.4), call `describe`, check §3's rules.
8. Keep it under `id`, and return the functions.

### 7.3 What a pack is linked with

The pack's linker holds wasmtime-wasi's p2 synchronous implementation,
over a context that grants nothing: no arguments, no environment, no
preopened directory, an empty stdin, stdout to a pipe the host discards,
stderr to a pipe of `stderr_bytes` the host reads for trap messages
(§4), the real wall clock and random source, and no network.
`RUNTIME_IMPORTS` is exactly the measured set (§2):

```
wasi:cli/environment, wasi:cli/exit, wasi:cli/stdin, wasi:cli/stdout,
wasi:cli/stderr, wasi:cli/terminal-input, wasi:cli/terminal-output,
wasi:cli/terminal-stdin, wasi:cli/terminal-stdout,
wasi:cli/terminal-stderr, wasi:io/error, wasi:io/poll, wasi:io/streams,
wasi:clocks/monotonic-clock, wasi:clocks/wall-clock,
wasi:filesystem/types, wasi:filesystem/preopens, wasi:random/random
```

The linker shadows `wasi:clocks/monotonic-clock`'s `subscribe-duration`
and `subscribe-instant` with functions that return a pollable that is
ready at once (§1). With that, no import a pack may have can wait, so
fuel bounds a call's wall time too.

### 7.4 Limits and instances

- A dedicated `Engine` for packs, `consume_fuel(true)`, otherwise
  wasmtime's defaults (its default `max_wasm_stack`; a pack runs inside a
  player host call, on the player's 16 MiB thread). The player's engine
  does not change.
- Each instance has its own `Store` with a `ResourceLimiter` that allows
  linear memory up to `memory_bytes` and records whether it refused a
  growth.
- Starting an instance sets `start_fuel`. Each `describe`, `check` and
  `call` first sets the fuel to `call_fuel`.
- A call that fails with a wasmtime error drops the instance. The next
  call starts a new one from the `PackPre`. The failure is classified:
  `Trap::OutOfFuel` → `out-of-fuel`; any trap after the limiter refused a
  growth → `out-of-memory`; an `I32Exit(n)` → `trapped("exited with code
  <n>")`; anything else → `trapped` with §4's message.
- Calls run on the player's thread, inside its `packs` import, one at a
  time. There is no wall-clock timer: §7.3 makes fuel enough.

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
hosts/packs/build.sh       regenerates wit/ from ../wit; builds $OUT/{str,sets,fixture}.wasm and $OUT/digests.txt
hosts/packs/wit/           generated bindings (committed, wasip1-tagged), and
hosts/packs/wit/exports/export_gooey_pack_functions/functions.go   the export body (wasip1): forwards to packrt
hosts/packs/packrt/        native-testable: describe/check/call over a registered implementation
hosts/packs/str/main.go    wasip1: registers packrt.FromPure(strcore.Pack)
hosts/packs/sets/main.go   wasip1: registers packrt.FromPure(setscore.Pack)
hosts/packs/fixture/main.go  wasip1: the misbehaving test pack (§10)
```

```go
// hosts/packs/packrt
type Function struct{ Name string; Value, Event bool }
type Shape struct{ Literal bool; Text string } // the literal's text, or the bound path
type Kind uint8 // KindText, KindInt, KindBoolean, KindFloat, KindDuration, KindColor, KindJSON, KindImage: the WIT order
type Value struct{ Kind Kind; Text string; Int int64 } // milestone 1 carries text and int
type ErrorKind uint8 // UnknownFunction, BadArguments, Failed
type Error struct{ Kind ErrorKind; Message string }
type Impl struct {
    Functions []Function
    Check     func(fn string, args []pure.Arg) error
    Call      func(fn string, args []string) (Value, error)
}
func FromPure(p pure.Pack) Impl // every name a value function; Call wraps Eval's text
func Register(i Impl)
func Describe() []Function
func Check(fn string, args []Shape) *Error // Impl.Check; UnknownFunction when fn is not listed, else BadArguments
func Call(fn string, args []Value) (Value, *Error) // a non-text argument is BadArguments("argument <n> is <case>; this pack takes text"); Impl.Call's error is Failed
```

`build.sh` runs componentize-go 0.5.4 with `--ignore-toml-files -d
../wit -w gooey:pack/pack@0.1.0`, `--pkg-name
github.com/WonderForgeLabs/gooey/hosts/packs/wit`, tags and formats the
bindings as `hosts/player/build.sh` does, and builds each pack from its
own directory with `GOFLAGS` extended by `-trimpath -buildvcs=false`.
`digests.txt` has one line per file, `sha256:<hex>  <file>`.

### 8.4 The player's side

`hosts/player/packs` (native-testable) is the player's view of §5:

```go
type Position uint8 // ValuePosition = 1 << 0, EventPosition = 1 << 1
type Function struct{ Name string; Positions Position }
type Shape struct{ Literal bool; Text string }
type Kind uint8 // as packrt's
type Value struct{ Kind Kind; Text string } // Text for KindText only
type FailureKind uint8 // FailPack, FailTrapped, FailOutOfFuel, FailOutOfMemory, FailNotLoaded
type Failure struct{ Kind FailureKind; Message string } // Error() is §4's call-time message
type LoadErrorKind uint8 // LoadRefused, LoadNotFound, LoadDigestMismatch, LoadForbiddenImport, LoadInvalid, LoadTrapped
type LoadError struct{ Kind LoadErrorKind; Message, Declared, Actual string }
type Host interface {
    Load(id, source, digest string) ([]Function, error) // *LoadError
    Check(id, fn string, args []Shape) error            // *Failure
    Call(id, fn string, args []Value) (Value, error)    // *Failure
}
// Register loads each wasm entry through h and registers its providers;
// it returns the Ids it loaded, for Context.LoadedPackages. A nil h
// loads nothing.
func Register(h Host, decls []markup.PackageDecl) (map[string]bool, error)
```

The wasip1 implementation of `Host` over the generated `gooey_host_packs`
binding is `hosts/player/wit/exports/export_wasi_cli_run/packs.go`.
`load.Document` and `load.Check` take a `packs.Host` as their last
argument; `load.Document` calls `markup.Packages`, `packs.Register`, and
sets `Context.LoadedPackages`, and, before registering, removes the
providers the previous call registered for wasm packages (the
registries are process-wide; the player runs one document, the tests
run several). A new `load.Snapshot(fsys, name, host, cols, rows)`
builds the page, composes one frame and returns its rows, each
right-trimmed, joined by newlines with a final newline; the player's
argv `[player, "--snapshot", "<cols>x<rows>", "/<file>"]` prints it on
stdout. It exists so the host's tests can compare a page through WASM
with the same page natively; `gooey` does not expose it.

## 9. Surface 7: builds, CI and artifacts

- `hosts/packs/build.sh` (§8.3) beside `hosts/player/build.sh`; both
  regenerate committed bindings from `hosts/wit`.
- `ci.yml`'s `rust` job, after "Build the player": build the packs into
  `$RUNNER_TEMP/packs` and export `GOOEY_PACKS_DIR`; extend "Check the
  generated bindings" to `hosts/packs/wit`; extend the wasip1 vet to
  `hosts/packs/...` (generated imports excluded); upload
  `gooey-packs` (`str.wasm`, `sets.wasm`, `digests.txt`).
- The Rust tests read `GOOEY_PACKS_DIR` and skip with a printed note
  when it is unset, as the player tests do with `GOOEY_PLAYER_WASM`.
- The discovery matrix vets and tests `hosts/packs` natively like any
  nested module (its wasip1 files carry the tag).
- Shared fixtures: `handlers/str/testdata/parity.json` and
  `handlers/sets/testdata/parity.json`, read by a Go test natively and
  by a Rust test through the WASM pack; `hosts/packs/testdata/parity-page.gooey`
  and its expected screen `parity-page.txt`, compared natively by the
  player's Go test and through WASM by the Rust test.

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
holds no backtick. Natively the case runs as `<Text>[{{ns:Fn …}}]</Text>`
and the screen must read `[want]`, or the build error must contain
`load_error`; through WASM, `check` must fail with `load_error` exactly,
or `call` must return `text(want)`.

## 10. Review Focus inputs

Each is pinned to a test in the plan's tasks.

- **A pack that loops** (`fixture` `Loop`): `out-of-fuel`; the value
  reads `ERROR: fx:Loop: the pack ran past its fuel limit`; the next call
  works on a new instance. A pack that sleeps (`Sleep`) ends the same
  way, without waiting.
- **A pack that traps** (`Panic`, a nil-map write): `trapped`, with
  `; stderr: panic: assignment to entry in nil map`; `Exit` is `trapped("exited
  with code 3")`; `Hungry` is `out-of-memory`.
- **A pack that returns the wrong type** (`Number` returns `int(7)` in a
  value position): `ERROR: fx:Number: the pack returned int; markup takes
  text`.
- **A digest mismatch:** `digest-mismatch` naming both digests; the
  player's `--check` exits 1.
- **A missing file:** `not-found`; a `Source` with `..` or a symlink out
  of the directory: `refused`.
- **A name collision with a native pack:** a `wasm` entry for
  `gooey.dev/handlers/str` replaces native `str` for the document; two
  entries with one `Id` are a load error.
- **A pack that imports a capability:** `forbidden-import` naming the
  interface. The test uses the player component, which imports
  `gooey:host/packs` and `gooey:host/process`; `forbidden_import` is
  unit-tested with `wasi:sockets/tcp@0.2.12`.

## 11. Left to milestone 2

- **Capability imports, behind the interceptor (#637).** `env` needs a
  `gooey:host/environment` import (`get: func(name: string) ->
  option<string>`), `fs` `wasi:filesystem` with the host's roots as
  preopens, `net` `wasi:http/outgoing-handler` with the host's origin
  rules, `exec` `gooey:host/process`. `RUNTIME_IMPORTS` stays the
  runtime set; a grant adds named interfaces per package.
- **Grants per package** in `PackPolicy` (a map from `Id` to granted
  interfaces and an environment profile), and `<Package.Configuration>`
  with host-supplied secrets.
- **Event functions that wait** (`net`, `exec`): a call that does I/O
  cannot run on the UI goroutine under fuel alone; it needs an async
  call and a wall-clock deadline.
- **Typed arguments and results:** parameter kinds in `describe` and
  typed targets, as `gooey:pack@0.2.0`.
- `oci://`, `https://` and wasm-pkg sources, discovery, signatures,
  a compiled-component cache across runs, and `http`, `serve` and
  `temporal` modes.
