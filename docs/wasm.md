# WASM in gooey: who calls whom, and who decides

A `.gooey` page can use code that did not come with gooey: a **pack**, a
WebAssembly component the page names and pins by digest. This page is the
map of how that works today: the WIT between the parts, what may call what,
which languages can write a pack, and where a permission is decided. The
details are in the specs, which it links. What is only an idea is under
[Later, not built](#later-not-built), and nothing above that heading is.

The short answer to "can any code call any other?" is **nearly, and only
where a grant says so**. A page can call any pack, in whatever language it is
written, as long as the pack keeps gooey's one contract. A pack can call
another pack through an interface of its own, once the person who runs the
page allows it. A page cannot yet call such an interface, and a pack that
reaches something cannot yet be called by another
([#792](https://github.com/WonderForgeLabs/gooey/issues/792)). Calling a pack
never gives the caller what that pack may reach.

That is normal mode. In **strict mode** no pack calls another. The person who
runs the page turns it on (`gooey --strict`), or the page does, and a page
cannot turn it off.

The program around the packs, its engines and its crates are on
[a page of their own](architecture/hosts.md).

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **hosts/packs** | Edges | `hosts/packs/...` | pack logic, `go.bytecodealliance.org/pkg` | programs |

<!-- /arch:card -->

## The parts

```mermaid
graph TD
    P[page.gooey] --> C[the player: gooey's Go core, a component]
    C -- "gooey:host/packs" --> H[gooey: the Rust host, on wasmtime]
    H -- "gooey:pack/functions" --> A[pack A]
    H -- "gooey:pack/functions" --> B[pack B]
    A -- "gooey:host/files, wasi:http, …" --> H
    H -- "may it?" --> O[the grant policy, OPA as WASM]
```

- **The player** (`hosts/player`) loads the page, keeps its state and draws
  it. It is gooey's Go core, built as a component with componentize-go. It
  is part of the program, so it is trusted.
- **The host** (`hosts/rust/gooey-host`, inside the `gooey` program) runs the
  player and every pack in wasmtime. It alone can reach the machine.
- **A pack** (`hosts/packs`, or anybody's) is a component the page declares
  in `<Gooey.Packages>`. It is not trusted. Each pack has its own memory,
  its own limits and its own grants.

Every call goes through the host. The player and a pack never touch, and
neither do two packs. Why it is built so is
[ADR-001](ADR/001-wasm-core-and-rust-host.md).

A namespace such as `str` can also be served by the native Go pack inside
the player. The page's text is the same either way: only the `xmlns` and
the `<Package>` entry say which one it is.

## The WIT

All of it is in [`hosts/wit`](../hosts/wit), and both sides' bindings are
generated from there: wasmtime's `bindgen!` for the host, componentize-go
for the player and for our packs.

| World | Who is built for it | Imports | Exports |
|---|---|---|---|
| `gooey:host/player` | the player | `packs`, `process`, `terminal`, `view` | `wasi:cli/run` |
| `gooey:pack/pack` | a pack that only computes | the types | `functions` |
| `gooey:host/capable-pack` | a pack that reaches something | `environment`, `files`, `commands`, `wasi:http/outgoing-handler` | `functions`, `signatures` |

The canonical ABI does the marshalling: strings, lists, records and variants
are copied from one component's memory to the host and on to the other's,
and no side sees another's memory. `gooey:pack/types` is one Rust type for
both of the host's sides, so a value crosses it unconverted.

### One contract for every pack

A pack does not publish a typed interface of its own, such as
`upper: func(s: string) -> string`. Every pack exports the same three
functions (`hosts/wit/deps/gooey-pack/pack.wit`):

- `describe` lists its functions by name, and where a page may use each: in
  a value, for an event, or both.
- `check` looks at one call in the page, once, when the page loads.
- `call` runs a function, **named by a string**, on a list of values.

A value is one of eight kinds: text, int, boolean, float, duration, color,
JSON and image. A list or a record crosses as JSON text. An optional fourth
export, `signatures`, says which kinds a function takes and gives.

So the types a page's author sees are data, read when the page loads, and
not WIT types. That buys one player that can call a pack it has never seen,
with no generated code. It costs WIT's own checking: a wrong name or kind is
a load error from gooey, not a build error. The contract, value by value, is
the [packs spec](specs/2026-12-21-gooey-packs-wasm.md) §3 and §4.

### Who may call whom

| From | To | Today |
|---|---|---|
| a page | a pack's function | yes: `{{p:Fn .Arg}}` in a value, `{{p:Fn .Arg \| into .Target}}` for an event |
| a Rust program that embeds `gooey-host` | a pack's function | yes, through `packs::PackHost`, the same way the player does, or `packs::node::Node`, which keeps instances warm |
| a program on this machine | a pack's function | yes, over HTTP: [`gooey serve`](functions.md) |
| a pack | the page | no: it answers, and never starts anything |
| a pack | the host | only the interfaces below, each one granted |
| a pack | another pack | yes, through the host, with a grant for that pair, when the other one reaches nothing; not in strict mode |
| a component | another, joined before gooey sees them | yes, see below |

**Joining components yourself.** A pack's file may hold several components.
Tools such as `wac plug` connect one component's import to another's export,
with any WIT types the two agree on, and in any two languages. To gooey the
result is one pack: one file, one digest, one set of limits, and one set of
grants that all its parts share. That suits a part nobody else uses; a pack
with an update or a grant of its own is better called through the host
([grants spec](specs/2026-12-24-gooey-pack-grants.md) §6). Tried on 2026-12-24: a Rust pack that
imports an interface of its own, `example:words/shout`, joined with a
JavaScript component that exports it, drew the JavaScript's answer on a page.

An existing component made for something else cannot be used as it is. It has
to export `gooey:pack/functions`, so somebody writes a small pack around it
and joins the two.

## Languages

A pack can be written in any language whose tools build a component that
exports the contract and imports only what gooey allows. That is the
principle. This is what has been built and run:

| Language | State |
|---|---|
| **Go**, with componentize-go | Every pack in the repo. `hosts/packs/packrt` is the shared part, and `math`, `chart`, `dates` and `cipher` are examples to copy |
| **Rust**, for `wasm32-wasip2` | [An example](../hosts/functions/rust/src/lib.rs), 56 KB |
| **TypeScript and JavaScript**, with componentize-qjs | [An example](../hosts/functions/typescript/pack.ts), 1.0 MB with its QuickJS engine. componentize-js's other engine, StarlingMonkey (11.4 MB), was tried by hand on 2026-12-24 |
| **Python**, with componentize-py | [An example](../hosts/functions/python/pack.py), 17.2 MB, and seconds to compile when it is not kept yet |
| **C#**, with .NET 10's experimental WASI workload | [An example](../hosts/functions/csharp/Hello.cs), 2.7 MB, and 50 of the 64 MiB of memory a pack may have |
| C, others | Not tried |

CI builds the five examples, which are [one pack in each
language](../hosts/functions/README.md), calls each over HTTP and draws them on
one page. How fast each answers is in [functions.md](functions.md#how-fast).

Strict mode keeps the short list of imports it had before, so there Python, C# and
a Rust pack that uses a `HashMap` do not load.

What a pack must be, whatever the language:

1. It exports `gooey:pack/functions@0.1.0`, with `utf8` strings.
2. It imports nothing but `gooey:pack/types`, the WASI interfaces a language
   runtime needs (`packs::RUNTIME_IMPORTS`, which reach nothing), the
   four capabilities below, and interfaces that other packs of the page
   export. A runtime may ask for more of WASI, such as sockets: the pack
   loads, and a call into it fails. Any other import is a load error that
   names it. In strict mode, so are more of WASI and other packs' interfaces.
3. It keeps nothing between calls. The host may start a new instance at any
   call, and gives each event call an instance of its own.
4. It fits the limits on fuel, time, memory and result size
   (`PackLimits::default`; [packs spec](specs/2026-12-21-gooey-packs-wasm.md)
   §7.4 and §7.5). An interpreter's start-up counts against them.

## Permissions

**WIT says what a pack asks for. The host decides what it gets.** A grant is
nowhere in the WIT, and a component cannot carry one.

| Step | Where | What happens |
|---|---|---|
| The page asks | a `<Want>` in its `<Package>` | what each pack wants, in `--allow`'s words. It gives nothing |
| The pack asks | its WIT imports | `environment`, `files`, `commands` or `wasi:http` each stand for one capability: `env`, `fs`, `exec`, `net`; another pack's interface stands for `pack` |
| A person allows | the command line, `gooey --allow PACKAGE=…`, or the question gooey shows before a page that has a `<Want>` runs | a scope, such as one variable or one folder. A page cannot grant itself anything |
| At load | the host, before any of the pack runs | it reads the imports, and refuses a pack that asks for a capability its package was not granted |
| At each use | the host's own code behind each import | it asks the policy about this one variable, folder, address or command |
| The decision | an Open Policy Agent policy, run as WASM in the host | allow or refuse. By default it allows exactly what was granted |

Two consequences are easy to miss:

- **WASI is not where the line is.** A pack may import WASI's file system and
  environment, because language runtimes do; the host links them empty. Only
  a pack granted `fs` finds a directory there, read-only.
- **A grant goes to a package**, by its `Id` or by the digest of its file
  (always the digest, for one given on the screen), not to a function. All the parts of a joined pack share it.

The flags, the policy's input and each capability's rules are the
[grants spec](specs/2026-12-24-gooey-pack-grants.md).

## In a browser

Everything above runs in `gooey`, on wasmtime. A browser runs no component,
so neither the player nor a pack runs there. What does run in a browser is
the engine of a served page: a Go program that calls `browser.Serve`
(`serve/browser`), compiled for `GOOS=js GOARCH=wasm`, whose page
`clients/web/gooey-react` draws with the browser's own controls. The markup
is what a host serves, and none of this page's packs, grants or WIT is part
of it. [The record](specs/2026-12-25-serve-in-the-page.md) says how, and
when a page is better served from a host.

## Where the rest is written

| Question | Document |
|---|---|
| Why WASM, why a Rust host, why OPA | [ADR-001](ADR/001-wasm-core-and-rust-host.md) |
| The pack contract, `<Gooey.Packages>`, loading, limits, errors | [packs spec](specs/2026-12-21-gooey-packs-wasm.md) |
| Packs that answer web requests | [functions](functions.md) |
| What a pack may reach | [grants spec](specs/2026-12-24-gooey-pack-grants.md) |
| Fetching packs from a server, packs that ship with a machine, the cache, offline | [registry spec](specs/2026-12-22-gooey-pack-registry.md) |
| How big a pack is, and what makes it smaller | [pack sizes](specs/2026-12-24-pack-sizes.md) |
| A served page that runs in the browser itself | [serve in the page](specs/2026-12-25-serve-in-the-page.md) |
| The runner and its engines | [the host program](architecture/hosts.md), [runner design](specs/2026-12-21-gooey-runner-design.md), [Web engine](specs/2026-12-21-gooey-web-engine.md) |
| Building and running all of it | [hosts/README.md](../hosts/README.md) |

## Later, not built

None of this works today. Each line is an idea or an open decision, kept here
so that it is not mistaken for the parts above.

- **A pack that reaches something, called by another pack**, and a pack that
  loads another while the page runs, each with a grant
  ([#792](https://github.com/WonderForgeLabs/gooey/issues/792)).
- **A pack with a typed WIT interface of its own** that a page can call, with
  its records mapped to a page's values (the same issue).
- **Functions with a key and state, and functions called through a bus and
  wherever they run**: the rest of the
  [functions design](specs/2026-12-24-functions-runtime.md)
  ([#788](https://github.com/WonderForgeLabs/gooey/issues/788)). Its first
  step, one machine that answers HTTP, is [built](functions.md).
- **Sending a call elsewhere** in place of allow or refuse
  ([#637](https://github.com/WonderForgeLabs/gooey/issues/637)): to a remote
  host ([#638](https://github.com/WonderForgeLabs/gooey/issues/638)) or a
  small virtual machine
  ([#639](https://github.com/WonderForgeLabs/gooey/issues/639)). Asking a
  person in the middle of a call, and named environment profiles, are in the
  [packages design](specs/2026-12-21-packages-and-wasm-functions.md) §6 and §7
  only.
- **Signed packs**, plain `https://` sources and wasm-pkg names, and finding
  packs by discovery ([#640](https://github.com/WonderForgeLabs/gooey/issues/640)).
  Today a pack is a file beside the page or comes from a registry, and its
  digest is what vouches for it.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-24 | [What fills a pack, measured. Nothing was changed for it](specs/2026-12-24-pack-sizes.md) | Kept |  |
| 2026-12-24 | [A pack reaches nothing until the person who starts the host allows it](specs/2026-12-24-gooey-pack-grants.md) | Built |  |
| 2026-12-24 | [A function starts on a request and stays warm](specs/2026-12-24-functions-runtime.md) | Partly built | Not built: all but the first step, which runs on one machine ([#785](https://github.com/WonderForgeLabs/gooey/issues/785)). |
| 2026-12-21 | [The document is the app, and it names the packs that it needs](specs/2026-12-21-packages-and-wasm-functions.md) | Partly built | Not built: discovery, signatures, and calls to other places ([#637](https://github.com/WonderForgeLabs/gooey/issues/637)). [Changed later](specs/2026-12-21-gooey-packs-wasm.md). [Changed later](specs/2026-12-24-gooey-pack-grants.md). |
| 2026-12-21 | [The contract between a page, its packs and the host](specs/2026-12-21-gooey-packs-wasm.md) | Built | [Changed later](specs/2026-12-24-gooey-pack-grants.md). |
| 2026-12-21 | [The steps to the first packs, str and sets](plans/2026-12-21-gooey-packs-wasm.md) | Built |  |

<!-- /arch:records -->
