# The host program and its engines

`gooey page.gooey` opens a page with no Go program of its own: in the
terminal, or in a desktop window. The framework runs inside it as a
WebAssembly component. This page is about the programs around that
component. What a page's WebAssembly *packs* are, and who allows them what,
is on [WASM in gooey](../wasm.md).

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **host** | Foundations | `host` | only the standard library | hosts/player, programs |
| **hosts/player** | Edges | `hosts/player/...` | components, control, core, graphics, handlers, host, imaging, input, markup, prop, render, term, `go.bytecodealliance.org/pkg` | programs |
| **hosts/registry** | Edges | `hosts/registry` | `github.com/opencontainers`, `oras.land/oras-go` | programs |

<!-- /arch:card -->

<!-- c4:nav -->
**C4 level 3, components**: [Architecture](../architecture.md) › [What runs](containers.md) › The host program and its engines
<!-- /c4:nav -->

```mermaid
%% c4: component
flowchart TB
  user(["User<br/>[Person]"]):::person

  subgraph program["Host program, gooey [Container: Rust, wasmtime]"]
    gooey["gooey<br/>[Component: Rust]<br/>The command line, and the questions to the person"]:::component
    web["gooey-web<br/>[Component: Rust]<br/>A window with a web view"]:::component
    page["hosts/web<br/>[Component: TypeScript]<br/>Draws the cells in that window"]:::component
    host["gooey-host<br/>[Component: Rust, wasmtime]<br/>Runs WebAssembly, and holds every grant"]:::component
    player["The player<br/>[Component: Go, as WebAssembly]<br/>gooey's core with a small main"]:::component
  end

  packs["Packs<br/>[Container: WebAssembly]"]:::container
  registry["Pack registry<br/>[Software System]"]:::external
  machine["This machine<br/>[Software System]<br/>Files, network, programs, the terminal"]:::external

  user -->|"gooey page.gooey"| gooey
  gooey -->|"Runs the page in a terminal with"| host
  gooey -->|"Opens a window with"| web
  web -->|"Runs the page with"| host
  web -->|"Cells, pictures and the tree [JSON]"| page
  page -->|"Keys and mouse"| web
  host -->|"Runs"| player
  host -->|"Runs, each apart"| packs
  host -->|"Fetches packs from [OCI]"| registry
  host -->|"Reaches only what was granted"| machine

  click gooey "https://github.com/WonderForgeLabs/gooey/tree/main/hosts/rust/gooey"
  click web "https://github.com/WonderForgeLabs/gooey/tree/main/hosts/rust/gooey-web"
  click page "https://github.com/WonderForgeLabs/gooey/tree/main/hosts/web"
  click host "https://github.com/WonderForgeLabs/gooey/tree/main/hosts/rust/gooey-host"
  click player "https://github.com/WonderForgeLabs/gooey/tree/main/hosts/player"
  click packs "https://github.com/WonderForgeLabs/gooey/blob/main/docs/wasm.md"
  %% c4:doc player "framework.md"
  class program boundary
  classDef person fill:#08427b,stroke:#052e56,color:#ffffff
  classDef external fill:#6b7280,stroke:#4b5563,color:#ffffff
  classDef container fill:#2f7bbf,stroke:#1f5a8f,color:#ffffff
  classDef component fill:#85bbf0,stroke:#4a8fd0,color:#000000
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [gooey](../../hosts/rust/gooey) · [gooey-web](../../hosts/rust/gooey-web) · [hosts/web](../../hosts/web) · [gooey-host](../../hosts/rust/gooey-host) · [The player](../../hosts/player) · [Packs](../wasm.md)

Docs: [The player](framework.md)
<!-- /c4:links -->

## The player

`hosts/player` is gooey's Go core with a small `main`, built for WASI with
componentize-go. It loads the page with the built-in namespaces granted, and
the page's own `<x:Property>` declarations are its state.

It can reach very little: the page's folder, to read, and four interfaces
(`hosts/wit`), which are packs, the terminal's size, a view, and starting a
program. The last one is off unless the person asks for it.

The parts that hold no WebAssembly (`load`, `packs`, `view`) are packages of
their own, so ordinary Go tests run them.

## Two engines, one app

**The console engine** is the terminal. WASI can't put a terminal in raw
mode, ask what it can draw or hear about a new size, so the host does the
first two before it starts the player, and the player asks for the size ten
times a second.

**The Web engine** is a window with a web view. The app in it is the same
one. The player sends what it drew, cells and pictures, together with the
semantic tree, as JSON. The page in `hosts/web` draws the cells, so a page
looks as it does in a terminal, and lays the tree over them, unseen, for a
screen reader. It keeps no state: each key goes to the player and the next
message shows what it did.

In both, the page follows its file. After an edit that does not load, the page
stays as it was and says why at its foot, until an edit loads
(`hosts/player/view`).

This is not a [served page](serving.md). There a browser draws the roles
with its own controls and never sees a cell.

## The crates

<!-- arch:crates -->

| Crate | What it is | May depend on |
|---|---|---|
| `gooey-host` | Runs the player and the packs in wasmtime, and is the only one that reaches the machine: files, the network, programs, the terminal |  |
| `gooey-web` | The Web engine: a desktop window, its page, and the question of which engine to use | `gooey-host` |
| `gooey` | The program a person runs: the command line, the questions about grants, `serve`, and opening `.gooey` files by a double click | `gooey-host`, `gooey-web` |
| `gooey-demo` | The WebAssembly demo as one file, with its pages and packs inside | `gooey-host` |

| Only here | In | Why |
|---|---|---|
| `wry` | `gooey-web` | A program without a window needs no web view, and builds without one |
| `tao` | `gooey-web` | The window's event loop goes with it |
| `reqwest` | `gooey-host` | What goes out to the network is decided in one place |
| `oci-client` | `gooey-host` | Packs come from a registry through that same place |
| `wasmtime-wasi` | `gooey-host` | What a guest finds of WASI is linked in one place |
| `hyper` | `gooey-host` | The one server, which listens on this machine only |
| `opentelemetry_sdk` | `gooey-host` | What is measured is decided in one place, and no argument or result is in it |

<!-- /arch:crates -->

`gooey-host` is also a library: another Rust program can run a page or call
a pack with it. It has a second way in besides the player: `gooey-host
APP.wasm` runs a Go program built for WASI, such as a demo from `cmd`.
`hosts/dotnet` does that in C#, as a trial of another host.

**The window is optional.** `gooey` builds without `gooey-web`, for a
machine with no desktop. The window's logic is a machine that takes events
and gives effects (`gooey-web/src/machine.rs`), so tests run it with no
window.

**Compiled code is checked before it runs.** Compiling a pack takes seconds,
so the result is kept. Each file starts with a hash of its own content, and
one that does not match is compiled again (`gooey-host/src/compiled.rs`).

**Text from outside is made safe** before it reaches a terminal: an error
could hold control codes. Go and Rust each do it, and both are tested with
the same file of cases, `hosts/testdata/escape-vectors.txt`.

## Beside them

- **`hosts/registry`** serves packs to other machines over the protocol that
  container registries use. It only reads.
- **`gooey serve`** draws nothing. It answers web requests of this machine
  with a page's packs: [Packs that answer web requests](../functions.md). It
  sends traces and metrics of those calls when OpenTelemetry's standard
  variables name a collector, and nothing otherwise
  (`gooey-host/src/telemetry.rs`).
- **`hosts/functions`** is one small pack in Go, Rust, TypeScript, Python and
  C#, to copy from. CI calls each over HTTP.
- **`hosts/demo`** is a page whose results all come from packs, and a script
  that proves it.
- **Package `host`** is how gooey's core starts a program: natively by the
  operating system, and under WASI through what the host supplies.

[hosts/README.md](../../hosts/README.md) says how to build and run all of
this, and which demos run under WASI.

## Changing it

- **An interface** in `hosts/wit`: both sides' bindings are generated from
  it. The build scripts write the Go ones again, and CI fails if they
  differ from what is committed.
- **What a pack may reach**: only `gooey-host` can give it, behind a grant.
  Read [Permissions](../wasm.md#permissions) first.
- **A dependency between crates**: `internal/arch/crates.go` says which are
  allowed.
- No `go test` at the root runs the Rust code.
  [CLAUDE.md](../../CLAUDE.md#verify) has the commands.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-22 | [A page can name a pack on a server, and its digest is what vouches for it](../specs/2026-12-22-gooey-pack-registry.md) | Built |  |
| 2026-12-22 | [The steps to packs from a registry](../plans/2026-12-22-gooey-pack-registry.md) | Built |  |
| 2026-12-21 | [The same page in a desktop window, and the picker between the two](../specs/2026-12-21-gooey-web-engine.md) | Built |  |
| 2026-12-21 | [One program opens a .gooey file and runs it](../specs/2026-12-21-gooey-runner-design.md) | Partly built | Not built: a page served to a client far away, and the .NET MAUI window. [Changed later](../specs/2026-12-21-gooey-web-engine.md). |
| 2026-12-21 | [The steps to a page in a desktop window](../plans/2026-12-21-gooey-web-engine.md) | Built |  |
| 2026-12-21 | [The steps to `gooey app.gooey`](../plans/2026-12-21-gooey-runner-m1.md) | Built |  |
| ADR-001 | [Code from outside runs as WebAssembly, under a Rust host that keeps every rule](../ADR/001-wasm-core-and-rust-host.md) | Partly built | Not built: signatures, a policy for each call, sending a call elsewhere ([#637](https://github.com/WonderForgeLabs/gooey/issues/637)). |

<!-- /arch:records -->
