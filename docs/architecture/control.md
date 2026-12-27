# The control plane

A running app can let another program look at it and work it: read the tree
and the screen, send keys, set values, change the markup. An agent does it
over MCP, a test or a tool over gRPC. Both call the same service, so both can
do the same things, within the same limits.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **viewport** | Foundations | `internal/viewport` | only the standard library | core, control, programs |
| **control** | Services | `control` | components, core, imaging, input, markup, prop, render, viewport | grpc, mcp, hosts/player, programs |
| **contracts** | Edges | `grpc/gen/...` | `google.golang.org/grpc`, `google.golang.org/protobuf` | grpc, grpc/web, programs |
| **grpc** | Edges | `grpc` | contracts, control, core, imaging, input, markup, render, serve, `google.golang.org/grpc`, `google.golang.org/protobuf` | programs |
| **mcp** | Edges | `mcp` | control, core, imaging, input, markup, render, `github.com/modelcontextprotocol/go-sdk` | programs |

<!-- /arch:card -->

<!-- c4:nav -->
**C4 level 3, components**: [Architecture](../architecture.md) › [What runs](containers.md) › The control plane
<!-- /c4:nav -->

```mermaid
%% c4: component
flowchart TB
  agent["AI agent<br/>[Software System]"]:::external
  tool["Tool or test<br/>[Software System]"]:::external

  subgraph control["Control plane [Container: Go]"]
    mcp["mcp<br/>[Component: module mcp]<br/>Each call as a tool"]:::component
    grpc["grpc<br/>[Component: module grpc]<br/>Each call as an RPC of gooey.control.v1"]:::component
    grant["Grant<br/>[Component: control.Grant]<br/>One subtree, one set of names"]:::component
    bridge["Bridge<br/>[Component: control.Bridge]<br/>Runs the call on the UI goroutine, and waits for the frame after it"]:::component
    service["Service<br/>[Component: control.Service]<br/>What each call does, once"]:::component
  end

  app["A gooey program<br/>[Container: Go]<br/>The live tree, its values, its input"]:::container

  agent -->|"Calls tools [MCP over HTTP]"| mcp
  tool -->|"Calls [gRPC]"| grpc
  mcp -->|"Hands the call to"| bridge
  grpc -->|"Hands the call to"| bridge
  bridge -->|"Runs"| service
  grant -->|"Limits"| service
  service -->|"Reads, presses, sets, patches"| app

  click mcp "https://github.com/WonderForgeLabs/gooey/tree/main/mcp"
  click grpc "https://github.com/WonderForgeLabs/gooey/tree/main/grpc"
  click grant "https://github.com/WonderForgeLabs/gooey/blob/main/control/grant.go"
  click bridge "https://github.com/WonderForgeLabs/gooey/blob/main/control/bridge.go"
  click service "https://github.com/WonderForgeLabs/gooey/blob/main/control/control.go"
  click app "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/framework.md"
  class control boundary
  classDef external fill:#6b7280,stroke:#4b5563,color:#ffffff
  classDef container fill:#2f7bbf,stroke:#1f5a8f,color:#ffffff
  classDef component fill:#85bbf0,stroke:#4a8fd0,color:#000000
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [mcp](../../mcp) · [grpc](../../grpc) · [Grant](../../control/grant.go) · [Bridge](../../control/bridge.go) · [Service](../../control/control.go) · [A gooey program](framework.md)
<!-- /c4:links -->

Serving a page to a browser or a phone is another thing, with a contract of
its own: `gooey.serve.v1`, in packages `serve` and `grpc`.

## One path, one model

A running gooey app can expose itself to out-of-process clients — an
agent over MCP, a test driver or a dashboard over gRPC — and the
layering rule is stated in `control/control.go`'s package comment:
**one path, one model** — the thesis of epic
[#108](https://github.com/WonderForgeLabs/gooey/issues/108). `control`,
in the root module, is the
in-process control-plane service; the gRPC server (`grpc/`, a nested
module) is a proto adapter over it and the MCP server (`mcp/`, another
nested module) is a tool adapter over it. A tool or an RPC does what
`control.Service` does, or it does not exist. The shared logic lives in
the root on purpose: the transports' SDKs are heavy, but what they
share is plain Go over the framework's own interfaces — the
alternative, one transport calling the other over loopback, would put a
network hop inside what is semantically a function call.

### Host, Service, and the snapshot ceiling

`Service` reaches the app through the three-method `Host` seam:
`Post` (onto the UI goroutine), `Composer()` (the live composition —
read per call, never cached, because every swap replaces it), and
`Swap`. `*gooey.App` implements it; it is an interface so the service
can be tested against a hand-run loop, the only honest way to test the
confinement rule. The methods are the whole remote surface: the tree
snapshot (`Tree`), screen text from the retained cell plane (`Screen` —
it never composes a frame, which would steal the app's damage counts),
the bindable values (`Values`/`Value`/`Set`), commands (`Invoke`),
input injection (`SendKeys`/`SendPointer` — into the one ordered
stream, routed via the composition so the app's quit key is out of a
remote client's reach), focus (`Focus`), the viewport (`Resize` —
advisory on a tty, where the next SIGWINCH overrides it), the visible
surface's extent, absolute origin and the terminal's cell metrics
(`ScreenSize` — narrowed to the island for a scoped session, so a guest
reads the rect its own pointer calls are measured against), and the
markup operations (`SwapMarkup`, `PatchMarkup`, `Validate`, `Styles`,
`DeclaredSchema`, `Register`/`Unregister`). Failures are classified
(`KindInvalidArgument`, `KindNotFound`, `KindFailedPrecondition`,
`KindPermissionDenied`) so a transport maps them without parsing text —
gRPC into status codes, MCP into tool errors.

`control.TestTheArchitectureDocListsEveryRemoteMethod` checks that list
against the code. A method that returns an error is remote, because the
service can refuse a client's call and has to say why. The exported
methods that return none (`Grant`, `Bind`, `VisibleDamage`) are helpers
for the transports and the runtime.

The snapshot serializes the tree without reflection, from the same
interfaces the Composer and the FocusManager already walk —
`Container`, `Bounded`, `Focusable`, the attachments — plus a type
switch over the built-ins for per-component props. An unknown Go
component still yields a useful node (type, bounds, layout, children);
its fields stay undiscovered, and that is the deliberate ceiling — a
semantic tree of roles, names and states is what would raise it for
unknown Go components, tracked in
[#101](https://github.com/WonderForgeLabs/gooey/issues/101).
Markup-built controls declare their way past it: an `<x:Property>`
surface is retained on the context and serializes with current values —
the declaration block finally read as the per-control wire schema the
x:Property spec said it was.

### Islands: registration is the grant, on the control plane too

A `Service` carries an optional `*Grant`, and a nil one is the host's
own service — unscoped, the only way to reach the whole app.
`control.Island("EditorPane", "Doc")` narrows an endpoint to the subtree
rooted at `Name="EditorPane"` plus the value namespace `Doc`, and
nothing else. This is the framework's existing model rather than a new
one: `markup.Context.Components`, `.Handlers` and `.Rules` all work this
way — the host registers, and what it registered is exactly what the
guest can reach. There is no token and no negotiation, because the grant
is a field on the server the host started, not a parameter on the call.
**The address is the capability**: one endpoint carries one grant, and
two guests with disjoint islands are two servers on two loopback ports.

Both halves of a grant are used. Some verbs are *refused* outside the
island, which is what `KindPermissionDenied` exists for — deliberately
distinct from `KindNotFound`, since a guest asking for something outside
its island must not be told the app has no such name, because it usually
does. `SendKeys` is the awkward one and the check has to be on focus
rather than on a name, since keys go wherever focus is: the focused
element must be inside your island, which a guest satisfies by calling
`Focus` on something it owns first. Other verbs are *filtered*:
`Service.VisibleDamage` clips damage rects to the island. Stated
plainly, because the distinction matters: a grant is **scoping, not
authentication**. It stops an attached guest from exceeding its brief;
it does nothing about something that can reach the host's own unscoped
endpoint. Both transports default to `127.0.0.1:0`, but neither refuses
a non-loopback `Addr`: it goes to `net.Listen` as given, and exposes an
unauthenticated control handle to every host that can reach it — the
operator's choice, not something the package prevents. Decision
record:
[specs/2026-08-14-island-grants.md](../specs/2026-08-14-island-grants.md).

### Bridge.Do and the settle barrier

The confinement rule takes its sharpest form here. Requests arrive on
transport goroutines; the property graph is unlocked and
UI-goroutine-only; so every `Service` method is UI-goroutine-only, and
transports marshal each call through `control.Bridge.Do`. `Do` waits
twice, and the second wait is the point: first fn itself, then a bare
barrier closure that does nothing but come back. It works because
`Dispatcher.Drain` snapshots its queue — a closure posted while a
drain runs lands in the *next* drain, and the run loop composes a
frame between two drains — so waiting for the barrier waits for the
repaint fn's Sets asked for. A screen read immediately after a command
invocation sees the new pixels, and the end-to-end proofs need no
sleeps. A panic inside fn is recovered into a `*PanicError` (a remote
client must not be able to kill the app), and a blocked run loop is a
`*TimeoutError`, reported rather than hung on.

Two more disciplines complete the rule. Results are plain copied data —
never a component or a property handle, which read later from a
transport goroutine would be exactly the bug the Dispatcher exists to
prevent. And every property Get the service performs happens outside
any computed evaluation, so it reads a value and records nothing — a
snapshot that subscribed would wire the control plane into the damage
graph and repaint the app every time a client looked at it. The
call-site rule of [the property graph](properties.md), doing remote duty.

### The wire contract

The proto contract is a decision record,
[specs/2026-08-10-grpc-contract.md](../specs/2026-08-10-grpc-contract.md):
package `gooey.control.v1`, additive-only evolution, and `TypedValue`
mirroring markup's `propKinds` table — adding a wire type
means adding a propKinds row first, so the two type systems grow in
lockstep or not at all. The axis the rule is really about is literal
versus bind-only: some propKinds rows have no literal parser at all,
because there is no way to spell the value inline. `image` is one —
markup can bind a picture (`<Image Src="{{.Logo}}">`) without ever
being able to write one down — and it still has a wire kind,
`control.KindImage` / `image_bytes`. The other bind-only rows, `style`
and `series`, have no wire kind yet: `control.KindOf` maps them to
`KindUnspecified`, so they cross as `VALUE_KIND_UNSPECIFIED`.
`ControlService` is the unary surface,
argument-for-argument the MCP tool inventory, which is what made
rerouting MCP over `control`
([PR #137](https://github.com/WonderForgeLabs/gooey/pull/137))
mechanical. `SessionService.Attach` is one
bidi stream: client acts apply in stream order (the remote mirror of
the one ordered input stream), and `FrameDelta` carries everything one
composed frame changed — property deltas, damage rects, the repaint
count — in a single message keyed by frame sequence, so the torn read
(values arriving without the frame they belong to) is impossible by
construction. `FrameDelta.repainted` is the same damage number the
contract tests assert on, put on the wire — on an *unscoped* session. On
one carrying an island grant both it and `damage` mean something
narrower, counting only the repaints touching that island, so two
sessions watching the same frame report different numbers. That is
correct rather than incidental: a guest's damage budget is its own
subtree, and the app's total is a measurement of something it does not
own. The committed generated
clients live in `grpc/gen` (Go) and `clients/` (Python, TypeScript).

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-23 | [A server reports its sessions or its end. A stateless one has no clients to count](../specs/2026-08-23-control-plane-connection-state.md) | Built |  |
| 2026-08-14 | [A server carries a grant, and a guest reaches one subtree and one set of names](../specs/2026-08-14-island-grants.md) | Built |  |
| 2026-08-10 | [An agent reads the tree, sends input and patches markup, over local HTTP, when the app opts in](../specs/2026-08-10-mcp-server.md) | Built |  |
| 2026-08-10 | [The contract comes first, and only grows. gRPC and MCP are two doors to one service](../specs/2026-08-10-grpc-contract.md) | Built |  |

<!-- /arch:records -->
