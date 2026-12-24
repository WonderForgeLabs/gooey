# ADR-001: Gooey runs as WASM under a Rust host

## Status

Accepted (the owner, 2026-12-20 and 2026-12-21). The decision is unchanged;
"As built" below says how much of it exists on 2026-12-24.

## Context

A Gooey document is the app: shipping the document is distribution, and
clients can change a running app over the control plane (`gooey.control.v1`). Packages
(`<Gooey.Packages>`, epic #633) bring code into an app from outside, and
some of that code is untrusted. Gooey needs one way to run that code that
works the same everywhere, keeps the host in charge of what it may touch,
and does not make Gooey own a runtime.

### Problem Statement

Where does a package's code run, what gives it its capabilities, and who
decides what it may do?

### Constraints

- Do not reinvent: adopt a runtime, a package format and a policy engine.
- Gooey's core stays standard Go (no TinyGo, no second Go dialect).
- Packages are untrusted. The host, never a package, owns allowlists and
  policy.
- The wire to thin clients stays `gooey.serve.v1`.

### Assumptions

- WASI Preview 1 is enough for the Go core today; components and WASI 0.2
  and later carry the packages.
- Measured 2026-12-21 on linux/arm64: every `cmd/*` and `apps/*` demo
  builds with `GOOS=wasip1`, and 22 of 26 run under `gooey-host`
  (`hosts/README.md`). The four that stop need `$HOME`, a process, or the
  network, which are host imports.

## Decision

1. **Gooey's core compiles to WASI** with the standard Go toolchain
   (`GOOS=wasip1`). `term` reads stdin and writes stdout on `wasip1` and
   waits for input with `poll_oneoff` (#646).
2. **Packs are WASM components.** They are resolved by identifier (OCI
   through ORAS, `https://…#sha256:`, wasm-pkg names), pinned by digest
   and signed.
3. **The host is Rust, on the `wasmtime` crate** (`hosts/rust`,
   `gooey-host`, #647). It owns the terminal (raw mode, size, the reset at
   every exit), gives the module only what it is granted (a read-only
   directory, named variables). It provides `process` and will provide
   the rest of Gooey's imports: files, network, secrets, terminal resize.
4. **The host is the bridge.** The Go core runs as a Preview 1 module, or
   as a component (the player, built by componentize-go, exporting
   `wasi:cli/run`) where it needs Gooey's own imports; packs are
   components. A `{{pack:Fn …}}` call from the core is a host
   import; the host calls the pack's export through Wasmtime's component
   API and converts values both ways. Every capability a pack imports comes
   back to the host.
5. **Policy is the host's, in OPA.** The interceptor at Gooey's dispatch
   point (#637) asks an OPA decision for each call: allow, refuse, reroute
   or ask. v0 is whole-capability grants with one environment profile.
6. **No Spin.** Wasmtime is embedded directly.

### Architecture Overview

```mermaid
graph TD
    D[Gooey document] --> C[Gooey core: Go, GOOS=wasip1]
    C -- host import --> H[gooey-host: Rust, wasmtime]
    H -- component call --> P[pack component]
    P -- capability import --> H
    H -- decision --> O[OPA policy]
    H --> T[terminal, files, processes, network]
```

### Key Principles

- The host grants; packs ask. A pack holds no capability the host did not
  give it.
- One contract in every mode: a call returns a value or a typed error.
- Adopt, do not own: Wasmtime, ORAS and wasm-pkg-tools, OPA.

## Alternatives Considered

### Alternative 1: Spin

- **Pros:** a ready component host with triggers and packaging.
- **Cons:** a second process and runtime to run and update; Gooey needs an
  embedded engine it controls, not a server.
- **Decision:** Rejected (2026-12-21).

### Alternative 2: A .NET or Go host

- **Pros:** .NET runs the module today (`hosts/dotnet`); a Go host keeps
  one language.
- **Cons:** the .NET package wraps Wasmtime's C API, which serves core
  modules and Preview 1, not components; the pure-Go runtime (wazero)
  serves Preview 1 only.
- **Decision:** Rejected as the reference host; `hosts/dotnet` stays a
  demo.

### Alternative 3: TinyGo or componentize-go for the core now

- **Pros:** the core becomes a component itself, so no conversion in the
  host.
- **Cons:** TinyGo is a second Go; componentize-go adds a build step the
  bridge does not need yet.
- **Decision:** Deferred for packs (2026-12-21). The bridge works with the
  standard Go module; making the core a component changes no pack. The
  player is built by componentize-go, with standard Go 1.27 and no TinyGo.

## Consequences

- `hosts/rust` is a Cargo workspace with its own CI job (`rust` in
  `ci.yml`), copied from eh-homelab/ScadBuddy's.
- The first host import exists: `process` in the WIT world `gooey:host`
  (`hosts/wit`; Go: `host.Run`), granted whole with `gooey --allow-process`,
  off by default. It hands the terminal to the child and takes it back.
  The hand-made `gooey_host.process_run` import is gone. `cmd/browser`
  cannot launch demos under WASM until it builds as a component
  (#652).
- The core runs as a component for `gooey`: the player (`hosts/player`),
  built by componentize-go and exporting `wasi:cli/run`. The Preview 1
  path still serves every other demo under `gooey-host`.
- The player needs Go 1.27.1 or later, because componentize-go does, and
  it is in the workspace, so the whole workspace needs at least that (the
  owner, 2026-12-21: "we can upgrade go"). `main` has since gone further
  for its own reasons (#691): `go.work` and every module that requires
  gooey, the player and the root one included, say `go 1.27.5`. Go refuses a
  `go` line lower than a required module's, so the player cannot keep
  1.27.1 (#526). For the same reason, a module outside this
  tree that requires gooey needs Go 1.27.5 too, or a toolchain download.
  With an older Go and `GOTOOLCHAIN=local` a build here stops with
  "go.work requires go >= …" and the version `go.work` names.
- A demo that needs the network, `$HOME` or a captured process waits for
  the matching host import.
- The Windows `gooey.exe` is built for `x86_64-pc-windows-msvc` with <!-- symbols: not-go gooey.exe -->
  cargo-xwin and a static CRT (the owner, 2026-12-21: "MSVC via
  cargo-xwin"), cross-built on the Linux runners (`ci.yml`,
  `gooey-binaries`). The reason is the Web engine. `webview2-com-sys`
  links the static `WebView2LoaderStatic.lib` only on the MSVC target;
  the GNU target imports `WebView2Loader.dll`, and a standalone binary
  cannot depend on a DLL that Windows does not ship (measured
  2026-12-21: a `wry` 0.53 probe cross-built for `x86_64-pc-windows-gnu`
  imports `WebView2Loader.dll`). cargo-xwin downloads Microsoft's CRT and
  Windows SDK, so a build accepts Microsoft's licence for them
  (`XWIN_ACCEPT_LICENSE=1`), and it compiles C dependencies with
  clang-cl. `.github/scripts/check-windows-imports.sh` fails the build
  when the exe imports a DLL outside the system DLLs.
- The Web engine's window draws an interim contract, `gooey.view.v0`: a
  JSON mirror of the running App's tree that the player pushes through
  the `gooey:host` `view` import, not `gooey.serve.v1` (the owner,
  2026-12-21: "Interim JSON, converge later"). `gooey.serve.v1` has no
  focus, hover, caret, selection, resolved style, bounds or input, and
  its backend refuses the `<x:Property>` declarations and handler
  namespaces a runner document uses. `hosts/web` is the interim renderer
  until `gooey.serve.v1` gains those fields; then the runner converges
  on it and on `clients/web/gooey-react`
  (`docs/specs/2026-12-21-gooey-web-engine.md`, Decisions).
- Design: `docs/specs/2026-12-21-packages-and-wasm-functions.md`.

## As built (2026-12-24)

[docs/wasm.md](../wasm.md) describes the parts as they are. Against the
decisions above:

| Decision | Built | Not built |
|---|---|---|
| 2, packs | components, pinned by digest, from a file beside the page or a registry (`gooey://`, `docs/specs/2026-12-22-gooey-pack-registry.md`) | signatures, plain `https://` sources, wasm-pkg names |
| 3, the host's imports | `process`, `terminal` (the size, asked again as the app runs), `view` and `packs` for the player; environment, files, commands and `wasi:http` for a pack | secrets; files or a network for the player itself, beyond the page's own folder |
| 4, the bridge | the player, a component, calls packs through `gooey:host/packs`, and a pack's capabilities come back to the host | packs for the Preview 1 module that `gooey-host` runs |
| 5, policy | an OPA policy in the host, compiled to WASM, asked at the load and at each use of a capability (`docs/specs/2026-12-24-gooey-pack-grants.md`) | a decision for each call of a function, and reroute (#637, to the targets of #638 and #639); asking a person in the middle of a call, and named environment profiles (the packages design §6 and §7; no issue holds either) |
