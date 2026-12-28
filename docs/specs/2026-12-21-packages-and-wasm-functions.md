# Packages and WASM functions: the Gooey document is the app

Date: 2026-12-21. Status: the design for epic #633, built in part. This is
the whole plan as it was drawn, so read it as intent. What exists is in
[docs/wasm.md](../wasm.md), whose "Later, not built" names what does not:
of this document, the `wasm` and `native` modes, digests, the cache, the
grants and the OPA policy are built; discovery, `http`, `serve` and
`temporal` modes, configuration, signatures, component packages and
composing packs with one another are not.

## 1. Intent

The owner's direction, gathered across 2026-12-20 and 2026-12-21:

- A Gooey document **is the app**, and shipping the document is how an app is distributed. Clients can change a running app.
- Handlers call **WASM functions**: "serverless functions", but WASM. A WASM function may itself call a remote service or a Gooey server. WASM functions are **untrusted**.
- A call the platform cannot or may not run does not crash: an **interceptor** handles it, for example by running an `exec` in a cloud microVM. **Interception lives in the Gooey framework**, as a host function, before dispatch to WASM, HTTP, Temporal or anything else.
- Platforms without proper WASM support use the interceptor to run the function elsewhere.
- A package is named by **one identifier, which can be a URL**, and a **resolver** knows how to download it. A Gooey server may serve packages. The same mechanism delivers **Gooey component packages**, not only WASM functions.
- **Do not reinvent.** Rust is fine; use ORAS where needed; own nothing we do not have to.
- **No Spin** (dropped 2026-12-21): Gooey's own core becomes the WASM component (§5).
- The first acceptance criterion is the document shape in §3: packages and their sources declared in the document, discovery first with inline fallback, an execution mode per package, and per-package configuration.

Out of scope: running Gooey itself as WASM on devices; ScadBuddy flows.

## 2. What exists

- **Handler packs** (`handlers/<name>`): `markup.HandlerProvider`s behind an xmlns URI; registering one is the capability grant (`docs/specs/2026-08-10-pack-distribution.md`). **Value packs** do the same for `{{p:Fn …}}` in value position.
- **Activity packs** (`packs/temporal-*`): Go libraries of Temporal standalone activities with no gooey imports, reached from markup through `temporal:Activity`.
- **Component libraries** (`gooey/components`): built-in controls; no grant.
- **Protocols:** `gooey.control.v1` on main (read the tree, set properties, invoke commands, swap or patch markup); `gooey.serve.v1` in review (#611: snapshots, diffs and acts for thin clients).
- **Served-markup gate** (in review, #605): an allowlist of role-set elements; sealed sessions (#608) reach only the namespaces that a client's hello and the host grant.
- **Planned seam:** #236, middleware around every action.

## 3. The document (first acceptance criterion)

```xml
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:serve="wonderforge.io/gooey/serve"
       xmlns:scan="wonderforge.io/gooey/cap/scan.code"
       xmlns:pricing="acme:pricing@^1.2"
       xmlns:quotes="acme:quotes">

  <Gooey.Packages Discovery="gooey+discover://packages.acme.example" DefaultMode="native">
    <Package Id="wonderforge.io/gooey/serve" Mode="native"/>
    <Package Id="acme:pricing@^1.2" Mode="wasm"
             Source="oci://ghcr.io/acme/pricing" Digest="sha256:…">
      <Package.Configuration>
        <Setting Name="currency" Value="USD"/>
        <Setting Name="apiKey" Secret="pricing-key"/>
      </Package.Configuration>
    </Package>
    <Package Id="acme:quotes" Mode="http" Endpoint="https://quotes.acme.example/gooey"/>
    <Package Id="acme:catalog" Mode="serve" Endpoint="gooey+serve://catalog.acme.example"/>
  </Gooey.Packages>

  <VStack>
    <Button Content="Price" Click="{{pricing:Quote .Order | into .Quote}}"/>
  </VStack>
</Gooey>
```

- **The prefix names a package; `<Package>` says where it comes from and how it runs.** The body never changes when a package moves. An `Id` is a package name (`acme:pricing@^1.2`, wasm-pkg naming) or a URL.
- **Execution modes:**
  - `native`: a capability the host provides (§6); every pack today, until it is published as WASM.
  - `wasm`: a WASM component, fetched by digest and composed with Gooey's WASM core (§5).
  - `http`: a remote function endpoint.
  - `serve`: a remote Gooey server, over `gooey.serve.v1`.
  - `temporal`: a Temporal standalone activity on a task queue the host grants (what `temporal:Activity` does today).
- **Discovery** fetches a static document mapping each `Id` to its mode, source, digest, endpoint and default settings, in the manner of a `.well-known` file. Discovery wins; the inline entries are the defaults and the fallback when discovery cannot be read. `Discovery`, `Source` and `Endpoint` may be bound like any attribute.
- **`<Package.Configuration>`** holds a package's settings. A secret is only ever named (`Secret="…"`); the host supplies the value and never puts it in the document.
- **Back-compat:** a prefix with no `<Package>` entry and a registered native provider behaves exactly as today.
- **The host decides.** A package the host has not granted (by mode, source, signature or name) is a load error that names it. Served markup may use only packages the host already granted; it cannot add sources.

## 4. Packages: one resolver for everything

Apps, WASM functions and component packages are all **packages**, resolved one way (#640, #641):

- **Identifier forms:** `oci://registry/repo@sha256:…` (through ORAS), `https://…#sha256:…` (digest required), a wasm-pkg name such as `acme:pricing@1.2.0` (namespace mapped to a registry by wasm-pkg-tools' config and `.well-known/wasm-pkg/registry.json` discovery), and `gooey://host/name@sha256:…` (a Gooey server).
- **Pinned by digest, checked by signature** (Sigstore/cosign or Notation). The digest is the identity; the cache keys on it.
- **Lazy, streamed fetch** with a local cache, one fetch for concurrent first uses, and an offline mode that uses only what is cached.
- **Resolvers are host-registered** and go through the interceptor (§7): a host can refuse remote sources.
- **Adopted, not built:** ORAS / `oras-go` for OCI, wasm-pkg-tools' naming, config and discovery formats, cosign or Notation for signatures, and any standard OCI registry for hosting. Gooey owns the resolver interface and its wiring only.
- **The app is a package too:** a Gooey document is published, pinned and fetched like any other package. A changed app is a new version with a new digest.
- **Component packages** (markup controls, includes, styles) use the same path. A host-granted, signed component package is the vetted-control mechanism that role set v1 anticipated: a later role-set version can admit packaged controls in served markup.

## 5. WASM: Gooey's core as a component

Decision record: Gooey `docs/ADR/001-wasm-core-and-rust-host.md` (ADR-001, accepted 2026-12-21; Gooey PR #647).

Owner, 2026-12-21: "I'm not sold on Spin. What we need is a wasm version of gooey's core platform." and "I don't think we need spin." Spin is dropped.

- **Gooey's core platform compiles to a WASI component** with the standard Go toolchain and componentize-go (Go 1.25.5 or later), the route Spin 4's Go SDK v3 uses to drop TinyGo (https://spinframework.dev/blog/announcing-spin-4-0, https://spinframework.dev/v4/go-components). The markup loader, the property graph, bindings, validation, the dispatcher, the interceptor and the `serve` session logic run inside WASM. Measured 2026-12-21 on linux/arm64: every package in Gooey's root module builds with `GOOS=wasip1 GOARCH=wasm`, and `cmd/state` builds to an 8.1 MB `.wasm`. The terminal (`term`) runs on `wasip1` with stdin and stdout (Gooey PR #646); the TTY control WASI lacks (raw mode, size, resize) is the host's.
- **Function packages are components too,** and are **linked to the core by composition** (WAC / `wasm-tools compose`) or by the host's linker at load. A function exports Gooey's function world (§12); the core imports it. No function host of our own, and no Spin.
- **Everything that touches the host is a WIT import the embedder provides:** files, processes, environment, sockets and HTTP, stdio, secrets, clocks, and the terminal or the renderer. The packs that stay `native` (§6) become those imports. The embedder is the only place with authority, and the interceptor (§7), inside the core, decides every call before it reaches an import.
- **The host is Rust** (owner, 2026-12-21: "We're going w/ rust"), on the `wasmtime` crate: the Component Model, WASI 0.3, Gooey's own imports as typed traits generated from WIT, terminal control (raw mode, size, resize), resource limits for untrusted packs (fuel or epochs, memory caps, pooled instances), and OPA policies evaluated in the same engine. Other embedders (a browser through jco; .NET inside the phone app later) are possible but not the reference.
- **The host is the bridge** (owner, 2026-12-21: "We need to implement a bridge"). Gooey's core runs as a plain WASI Preview 1 module, as standard Go builds it today; packs are WASI components. The Rust host links both in one engine: a `{{pack:Fn …}}` call in the core is a host import; the host calls the pack component's export through Wasmtime's component API, converting values between Gooey's typed values and WIT on the way, and every capability import the pack makes comes back to the host, where the interceptor and the policy decide it. The core need not be a component itself for this; making it one later (componentize-go) removes one conversion and changes no pack.
- **Measured 2026-12-21 on linux/arm64:** `cmd/state` built with `GOOS=wasip1 GOARCH=wasm` (8.1 MB) runs end to end under the Wasmtime CLI 52 and from .NET on the Wasmtime NuGet package 51.0.2: it draws, takes keys, serializes and quits (Gooey PR #646, `hosts/`). Two things the host must do, found doing it: put the terminal in raw mode and restore every mode the app turned on at any exit (a killed app otherwise leaves a terminal, a tmux pane included, in mouse mode); and the core waits for stdin with `poll_oneoff`, because a blocking stdin read in a one-thread WASI module stops every goroutine and Wasmtime refuses to make stdin non-blocking.
- **Measured 2026-12-21 on linux/arm64, the Rust host:** `hosts/rust` (`gooey-host`, wasmtime 52, Gooey PR #647) runs a module with raw mode and size through `crossterm`, the mode reset on every exit, a read-only preopened directory and only `COLUMNS`, `LINES` and `TERM` in the environment. Every `cmd/*` and `apps/*` demo (26) builds with `GOOS=wasip1` (13 MB on average); 22 start, take keys and quit cleanly under `gooey-host`. The four that stop name the next host imports: `cmd/prefs` needs `$HOME` (an environment profile), `apps/gitui` launches `git` (`gooey:host/process`), and `apps/kanban` and `apps/dynamic-activities` reach Temporal over the network (kanban also starts a companion process). The list is in Gooey's `hosts/README.md`. CI's `rust` job and the weekly toolchain-pin check are copied from eh-homelab/ScadBuddy's.
- **Scope now: the host side.** The core runs where Gooey runs today (servers, terminals) and serves thin clients over `gooey.serve.v1` as decided. Running the same core inside web and phone clients is later work (the owner: "we don't need that really yet"); it would bring offline use and local taps, and revisit the wire decision for those clients.
- **What stays outside the core:** the Temporal SDK and gRPC servers do not compile to WASM, so `temporal` mode and `gooey.serve.v1`'s transport are host imports or native embedder code.
- **Untrusted functions:** a function's imports are only those the core links for it; anything that carries a capability is routed by the interceptor to an embedder import or refused.
- **Platforms without a WASM runtime** route calls to a remote host (`http` or `serve` mode).

## 6. Packs are WASM components

Owner, 2026-12-21: "we want packs via wasm is really what we want"; "allowlist and policy belong to the host."

- **A pack is a WASM component.** It exports the functions markup calls (what `AllNames()` lists today) and imports only the capabilities it uses. Distribution, digests, signatures, discovery and `<Gooey.Packages>` apply to packs directly.
- **Granting a pack is linking it to the core** with the imports the host chooses. Registration is still the grant; it now happens at link time.
- **A pack holds logic only:** shaping requests, parsing, formatting. **Every allowlist, root, origin list, argument rule and grant belongs to the host**, enforced by the interceptor and the host's imports. A pack cannot carry or relax policy; it can only call.
- **`native` shrinks to the host's capabilities:** the raw file, process, environment, network, terminal, Temporal and secret access the embedder provides.

How today's packs split:

| Pack | In the WASM pack | The host provides, behind the interceptor |
|---|---|---|
| `str`, `sets` | everything | nothing |
| `net` | building requests, reading responses | outbound HTTP (`wasi:http`), with the host's origin rules |
| `fs` | paths and formats | file access (`wasi:filesystem`), with the host's roots |
| `exec` | building commands, reading output | process launching (`gooey:host/process`, below), with the host's rules |
| `env` | reading and formatting values | environment reads, with the host's rules |
| `temporal` | call shapes (activity, signal, start, update, query) | a Temporal client import (the SDK's gRPC does not run inside WASM) |
| `prop`, `serve`, `cap/*` | stay in the core | the transport to clients |
| `packs/temporal-*` | unchanged worker-side libraries, reached through `temporal` mode | |
| `gooey/components` | built in; new controls arrive as component packages | |

**Process launching.** WASI has no stable interface for starting a process, so Gooey defines one in WIT, `gooey:host/process`: start a command with arguments, environment and working directory; stream stdin, stdout and stderr (WASI 0.3 `stream<T>`); return the exit code. The host implements it behind the interceptor: run locally, in a microVM, on a remote runner, or refuse. Go code compiled to WASM cannot redirect `os/exec`, so it calls the import through a small shim selected by build tag.

**Environment profiles.** The host defines named execution-environment profiles (for example a local profile, a sandbox-pod profile with egress off, a microVM profile), and a capability grant names the profile its calls run in. ScadBuddy's agent sandbox (#5864: one pod per session, an exec server, an egress proxy, workspace sync) already implements most of this; the owner wants it moved out of ScadBuddy into a reusable sandbox service that both ScadBuddy's agent and Gooey's `gooey:host/process` use.

**v0 scope (owner, 2026-12-21: "v0 isn't that").** A grant is a whole capability (process, network, files, environment) for a package, with one environment profile. No command allowlists or finer policy yet: the default OPA policy (§7) allows exactly what is granted, so finer policy comes later as a policy change, without changing packs or apps.

### Worked example: tier0 as WASM

Compiled with `GOOS=wasip1 GOARCH=wasm` on 2026-12-21 (eh-homelab/clusters `tier0/bootstrap`): the whole binary does not build, only because its terminal UI (the toolkit it used that day and a clipboard library) has no WASM implementation. Every other package builds, including `wf`, `activities`, `codec`, `execx`, `opclient`, `config`, `events` and the Temporal SDK. At run time it would fail where it touches the host: launching terraform, ansible and `op`; the network (Temporal's gRPC, SSH, HTTP); and the terminal. In this design those become `gooey:host/process` (through a WASM build of `execx`), network imports granted by the host, a Temporal client import, and a Gooey document in place of the TUI: tier0's logic runs as a WASM package and every command it starts passes the host first.

## 7. The interceptor and policy

- **In the Gooey framework, as a host function,** at markup's dispatch point (#637), beside #236's control-plane middleware but not blocked by it. Every call that leaves the host process (`wasm`, `http`, `serve`, `temporal`), every call to a host capability (process, files, environment, network), and every capability-carrying import a WASM pack makes passes through it **before** dispatch. Pure calls inside the core (`str`, `sets`, `prop`) are not wrapped, to keep hot paths cheap.
- **One routing primitive** (#637): a call is routed to an implementation. Allow is the granted implementation; refuse is an implementation that returns a typed error; reroute is any other (a remote host, a Temporal activity, a remote Gooey server, a sandbox or microVM profile); waiting for a person's approval is one too. **No route means refusal** (fail closed). Routes are chosen by the host, never by the document or a pack. Every decision is observable at the seam (tracing, audit).
- **Policy is OPA** (owner, 2026-12-21: "for the policies, we should use OPA"). The interceptor asks an Open Policy Agent decision for each call, with the call as input (package, function, capability, arguments' shape, the caller, the app's digest) and gets back the route (allow, refuse, reroute with a profile, ask). Policies are Rego, owned by the host, shipped as OPA bundles (which OPA can pull from an OCI registry, so they travel the same way as packages). A Go host embeds OPA's evaluator; OPA can also compile a policy to WASM for hosts that prefer that.
- **v0:** the policy is the grant itself: a capability granted to a package, with one environment profile, is allowed; anything else is refused. It is still expressed as the default Rego policy, so finer policy later is a policy change, not a code change.

## 8. Changing a running app

- **`gooey.serve.v1`** (thin clients): acts only. An act changes state (values, what is shown), never the document.
- **`gooey.control.v1`** (authors, agents, tools): changes the document (`SwapMarkup`, `PatchMarkup`) and values (`SetProperty`).
- Both go through the host's authorization and the interceptor. Changed markup is checked again; a change can never widen what the app may do (a package it adds still needs the host's grant). A changed document is a new version.

## 9. The terminal (console UI)

The terminal is Gooey's original renderer, and it is a full Gooey host, not a thin client:

- **A terminal app is the same document.** A launcher (for example a `gooey run <app-id>` command, which does not exist yet) or an embedding program resolves the app as a package (§4), resolves its `<Gooey.Packages>`, and runs it locally with the cell renderer and pixel graphics, as `gooey.App` does today.
- **The terminal is an embedder of the WASM core** (§5): the core runs the app, and the terminal provides the cell renderer, input and pixel graphics as imports. A terminal host grants what its user allows; on a platform without the runtime, `wasm` calls route to a remote host.
- **Local documents keep the whole terminal vocabulary** (`Canvas`, pixel graphics, `KeyBinding`, `MenuBar`, `Companion`, `FileWatcher`). The role-set allowlist applies only to **served** markup, which thin clients must be able to draw.
- **One app, several renderers.** An app written to the role set runs in a terminal and serves web and phone clients unchanged. An app that uses terminal-only elements is a terminal app; a host can still serve a role-set variant through `Context.Variant` files (`app.gooey` beside `app.served.gooey`).
- **Functions never draw.** A WASM function returns values; UI is always markup. Console input and output for a function (its stdin, stdout and stderr) are host capabilities like any other: refused by default, granted by the host (for example captured into a property, or shown in a log pane), never the terminal itself.
- **The control plane is the same.** An agent or tool changes a running terminal app over `gooey.control.v1` exactly as it changes a served one.

## 10. Order of work

1. Spike (#634): the Rust host, the bridge. Done: `gooey-host` runs the demos (PR #647), packs are called from the core (PR #668), and a console page follows a resize (`gooey:host/terminal`).
2. The document shape and resolution of `<Gooey.Packages>`, with discovery and fallback (the first acceptance criterion; a new story).
3. The resolver on adopted parts (#640), and a Gooey server serving packages (#641).
4. The interceptor's routing primitive (#637).
5. The `wasm` mode: a function composed with the WASM core (#636), with `str` published as `wasm` as the end-to-end proof.
6. `http` mode on the grown `net` pack (#630), and remote hosts (#638).
7. The microVM route for `exec` (#639).

## 11. Left to the builder

- The discovery document's exact schema, within §3's fields.
- The WIT of the embedder imports, within §5's list.
- Cache layout and eviction policy.

## 12. Calls made without the owner (from the builder check)

- **One function contract in every mode.** A fixed Gooey WIT world: `call(name: string, args: list<value>) -> result<value, error>`, where `value` is the WIT image of Gooey's typed values (the `control.v1` `TypedValue` kinds, records included). `http` mode sends the same call as JSON; `serve` mode adds a `Call` RPC to `gooey.serve.v1` (#611 is unmerged, so it changes before release); `temporal` mode passes it as the activity's input. A package exports this world; mapping arbitrary WIT interfaces is later work.
- **Value position.** Only `native` and local `wasm` calls may sit in a value position (they are synchronous and bounded). A call that may route remotely or wait for approval is an event-position call only; using one as a value is a load error. `str` stays a valid proof, run locally.
- **Load.** Loading a document reads discovery (with a timeout; on failure the inline entries are used), resolves each package to a digest, and checks each function's existence and arity from the cached package or its published interface; a package that cannot be resolved and has no inline fallback fails the load. `Discovery`, `Source` and `Endpoint` are read once, at load; changing them means a reload, not a live re-resolution.
- **The interceptor's seam and scope:** §7.
- **Imports:** §5 (everything that touches the host is an embedder import).
- **The spike (#634)** is the Rust host as the bridge: it runs the Go core (a Preview 1 module), links one pack component, converts a call and its result, and feeds terminal resize through an import: start-up, call latency, and which nested modules (`exec`, `temporal`, `grpc`, `mcp`) do not build.
