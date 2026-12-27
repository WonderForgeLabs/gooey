# MCP server: direct tree manipulation of a running app (design)

Directive from Elan 2026-08-10: "add an MCP server to the gooey app
that allows for tree manipulation directly." A running gooey app
becomes an MCP host: an AI agent (or any MCP client) can inspect the
live component tree, read the screen, drive input, mutate state, and
replace markup — the automation/accessibility surface and the
live-edit surface in one protocol.

## Placement & transport

- Opt-in App integration: something like `app.ServeMCP(addr)` or an
  App option. Never on by default.
- Transport: streamable HTTP on localhost (or a unix socket) — stdio
  is owned by the terminal in a TUI. Loopback-only bind by default.
- Dependency policy: evaluate the official Go SDK
  (modelcontextprotocol/go-sdk) footprint first; if it drags a heavy
  graph, isolate exactly like Temporal — a nested module (e.g.
  `mcp/`) so the core stays clean. A raw JSON-RPC/streamable-HTTP
  implementation in std lib is acceptable if the SDK is unsuitable —
  the protocol surface needed here is small.

## The concurrency rule (invariant)

MCP requests arrive on HTTP goroutines. Properties are UI-goroutine-
confined. EVERY tool that touches the tree or properties marshals
through the Dispatcher (Post + reply channel) and runs on the UI
loop. No exceptions; the tool handler never holds tree references
across requests.

## Tools (v1)

Read:
- `tree_snapshot` — the component tree serialized by walking
  Container/Attacher: type names, Name= identities, bounds, layout,
  visibility, focus/hover flags. Type-switch serialization; no
  reflection.
- `screen_size` — the visible surface in cells (`cols`, `rows`), its
  absolute origin (`x`, `y`), plus the terminal's cell metrics in pixels
  ([#204](https://github.com/WonderForgeLabs/gooey/issues/204)). A scoped
  session is told its island's size, the same fiction `screen_text`
  maintains by cropping — and the origin is what keeps that fiction
  actionable, because `send_mouse` takes ABSOLUTE screen cells and refuses
  anything outside the island. The size alone would hand a guest
  coordinates its own pointer call rejects.

  Two limits stated rather than implied. The cell metrics are `0` only
  where the host is CERTAINLY unmeasured, and the converse does not hold
  — `0` means nobody probed, non-zero means *usable*, not *measured*.
  Two sites substitute `term.DefaultCellW/H` behind a client's back:
  `term.Screen.Detect` does it on `caps.CellW == 0` with no plane test
  at all, so even a cell-plane app run with the probe in a terminal that
  ignores `CSI 16 t` reports 10x20; and `App.caps` does it for a
  pixel-plane host with a pinned encoder that never probed. A client
  must branch on the zero rather than divide by the number, and must not
  read a non-zero as evidence the terminal was measured — sizing a
  picture against an invented 10x20 is the habit this tool exists to
  replace. `mcp.cellProbeRule` is the one spelling of that sentence the
  clients receive, and it states both directions; this bullet used to
  state only "never probed ⇒ 0", which is the direction that is false. And **#204 is closed on the MCP
  surface only** — `control.Service.ScreenSize` is where both transports
  could call it, but `grpc/controlserver.go` has a `ScreenText` RPC and no
  size verb, so a gRPC client still infers the screen. Adding it is a
  proto change and its own decision.
- `screen_text` — the current cell buffer as plain text (+ an option
  for styled/SGR form): the "screenshot".
- `list_values` — the markup Context's value names and kinds
  (property handle vs command vs literal), so an agent can discover
  the bindable surface.

Act:
- `invoke_command` — run a named Command from the context (button
  semantics without coordinates).
- `set_value` — set a named source property (typed: string/int/bool
  via the existing boundProp-style type switches).
- `send_keys` / `send_mouse` — inject input.Events through
  Composer.Handle (works on ANY app, markup or Go-composed).
- `focus` — move focus to a Named element.

Mutate structure (the "directly" part):
- `swap_markup` — replace the page with provided gooey source through
  the same swap path hot reload uses (load against the app's context;
  errors return to the client, tree stays).
- `patch_markup` — stretch goal: targeted subtree replacement by
  Name; defer if it needs machinery that doesn't exist.

## Security posture

Loopback bind + opt-in flag is v1. Note in docs: an MCP client can do
anything the keyboard can. Token auth and remote binds are future
work, not v1 — further schema/correctness work on this tool surface is
tracked under epic [#205](https://github.com/WonderForgeLabs/gooey/issues/205).

## Proof

A demo app served over MCP, driven end-to-end by a scripted MCP
client (raw streamable-HTTP JSON-RPC is fine): snapshot → read screen
→ click a button via invoke_command → assert the screen changed →
swap_markup and verify the new UI renders. Evidence per house
conventions.

## As built (2026-08-10) — see the override below for the transport

Shipped in `mcp/`, with `mcp/cmd/mcpdemo` and `mcpdemo.gif`.

**Superseded: "no SDK, no nested module."** The first build wrote the
protocol by hand and lived in the root module, on the argument that
modelcontextprotocol/go-sdk v1.7.0 adds eight modules — jsonschema-go,
segmentio/{asm,encoding}, uritemplate, x/{oauth2,sync,time} — to a
framework whose graph is x/term, and that its ergonomic path (`AddTool`
deriving schemas from Go structs via jsonschema-go) is reflection.
Elan overrode that on 2026-08-10 ("no, use the sdk"). The dependency
weight is handled by the *established* mechanism instead — a nested
module — rather than by reimplementing a protocol. See "Overridden"
below; everything else in this section still describes what runs.

**Transport (superseded).** The hand-written layer was POST-only
streamable HTTP: one JSON-RPC message or batch in, `application/json`
out, GET 405, DELETE dropping a stateless session, protocol versions
2024-11-05 … 2025-11-25 echoed. The SDK's handler now does all of this.

**The marshaling primitive is `bridge.do`, and it waits TWICE.** The
first wait is the tool body. The second is a bare barrier, and it is
what makes the surface usable: `Dispatcher.Drain` snapshots its queue,
so a closure posted during a drain lands in the *next* one, and the run
loop composes a frame between two drains. Waiting for the barrier
therefore waits for the repaint the tool's `Set`s asked for — which is
why `screen_text` immediately after `invoke_command` sees the new
pixels, and why none of the tests need sleeps. A panic inside a tool
(e.g. `Set` on a computed property) is recovered on the UI goroutine
and returned as a tool error: an MCP client must not be able to kill
the app.

**`Tool.Run` is *defined* as running on the UI goroutine** and dispatch
is its only caller, so the confinement rule is structural rather than
remembered. `Host.Composer()` and `Host.Swap()` are consequently only
ever called from inside a `Run`, which is why `App.comp` still needs no
lock.

**Root-package additions** (three, all small and independently
useful): `Composer.Root()`, `Composer.Cells()` — the retained plane as
of the last frame, deliberately NOT a fresh compose, since composing
here would mark dirty nodes clean and steal the app's own damage count
— and `App.Swap(root)`, the hot-reload attach path exposed for a tree
that arrives from somewhere other than `Content`.

**`ServeMCP` is `mcp.Serve(app, opts)`, not a method.** The server
needs `markup`, `markup` needs `gooey`; a method on `App` would be an
import cycle.

**Deviations from v1 above** *(the first two closed by #117 — see the
extension section at the end)*. ~~`patch_markup` is punted~~ — targeted
subtree replacement originally needed an addressing scheme and a
re-parent path that did not exist; both now do. ~~Results are text
content only~~ — the data tools now publish `outputSchema` and return
`structuredContent`. `send_keys` routes through `Composer.Handle`, not
the App's handler, so the app-level quit key is out of reach of a
client. Bad markup restores the *previous* `Named` table as well as the
tree — otherwise a typo in `swap_markup` would silently break every
name-addressed tool.

**Ceiling worth naming.** `tree_snapshot` type-switches the built-in
widgets for their interesting fields; a third-party widget serializes
with its `%T`, bounds, layout and children but no props, because its
fields cannot be discovered without reflection. `<x:Property>`
(2026-08-10-markup-declared-properties.md) is the declaration that
would lift it.

**Security posture as shipped.** Loopback binds only — a non-loopback
`Addr` is a hard error, not a warning. No auth: an *unscoped* MCP client
can do anything the keyboard can. (The SDK adds a second, complementary
guard; see the override section.)

Superseded in part by 2026-08-14-island-grants.md: `Options.Grant` narrows
what one endpoint reaches — one island's subtree, one value list —
enforced host-side in `control`, so the sentence above describes the
grant-less default rather than the ceiling. The distinction that matters
is unchanged: a grant is **scoping, not authentication**. It bounds a
guest that was handed an address; it does nothing about who can reach the
host's own unscoped endpoint, which is still the bind address's job.

The `Origin` check is the loopback trust boundary and is **default-deny
for anything claiming to be a browser**. Absent header → allow (Go and
Node clients do not set one). Present → it must parse, have scheme
`http`/`https`, have hostname exactly `localhost` / `127.0.0.1` / `::1`,
and — when the port we are reachable at is knowable — match that port,
so another local service's page (a dev server on `:3000`) cannot drive
this app. A duplicated `Origin` header is refused rather than guessed
at.

That precision is not theoretical. The first version allowed an empty
hostname, and `url.Parse` yields an empty hostname for `null` (what a
sandboxed iframe and a `file://` page send), for unparseable junk, for
an empty value, and for `file://` URLs — so the guard was a no-op for
the exact attack it existed to stop. Two more shapes are worth
remembering: `//localhost:7788` has no scheme but *does* parse to
hostname `localhost`, which is why the scheme allowlist is load-bearing;
and `http://localhost:7788@evil.com` parses to host `evil.com`, while
`http://127.0.0.1.evil.com` is an ordinary DNS name that merely starts
like a loopback address — exact hostname matching rejects both, prefix
matching would not. `checkOrigin` is a free function precisely so the
table test can enumerate all of these without a listener; restoring the
old logic fails ten of its rows.

## Overridden 2026-08-10: the official SDK, in a nested module

Directive from Elan: **"no, use the sdk."** The dependency-weight
argument that justified hand-writing the protocol is answered by the
mechanism this repo already has for exactly that problem — a nested Go
module — not by reimplementing a spec. The SDK's internal use of
reflection for its own schema derivation is accepted at this protocol
boundary; gooey core's no-reflection invariant is untouched, because
core does not import this module.

**`mcp/` is now a module.** `mcp/go.mod` requires
`github.com/modelcontextprotocol/go-sdk v1.7.0` with `replace
github.com/WonderForgeLabs/gooey => ../`, exactly like
`handlers/temporal`. The root graph is still three nodes — the module
itself, `x/sys`, `x/term` — and `go build ./...` / `go test ./...` at
the root skip `mcp/` entirely, which is the mechanical proof. The
module gains eight: the SDK, `google/jsonschema-go`,
`segmentio/{asm,encoding}`, `yosida95/uritemplate/v3`, `x/oauth2`,
`x/sync`, `x/time`. `cmd/mcpdemo` moved to `mcp/cmd/mcpdemo` for the
same reason the Temporal demos live in their module: a binary that
imports the SDK must build from inside the quarantine. `cmd/browser`
lists it through the `modDir` root mechanism.

**What the SDK now owns.** JSON-RPC framing, batching, the `initialize`
handshake and protocol-version negotiation, `tools/list` (with paging),
`tools/call` routing, `ping`, capability advertisement, the
streamable-HTTP rules (Accept/Content-Type validation, body limits), and
a Host-header DNS-rebinding guard that rejects a loopback-served request
whose `Host` is not loopback. `jsonrpc.go` — 424 lines — is deleted.

**What stayed custom, and why.** The `bridge` and its double wait; the
`Tool` type whose `Run` is *defined* as UI-goroutine-only; the
panic-recovery-to-tool-error; the `swap_markup` `Named`-table restore;
the hand-written schemas; the loopback bind check; and the `Origin`
guard. The last two are the load-bearing ones:

- `checkLoopback` is ours because the SDK does not decide where you
  bind. A non-loopback `Addr` is still a hard error.
- The `Origin` guard is ours because **the SDK does not check Origin by
  default.** In v1.7.0 (and still in v1.9.1, checked 2026-12-26)
  `StreamableHTTPOptions.CrossOriginProtection` is nil unless set, and it is deprecated in favour of "wrap the handler
  with cross-origin protection middleware" — which is what
  `Server.originGuard` does. Wrapping rather than adopting also keeps
  the port pin: `net/http`'s `CrossOriginProtection` is a
  Sec-Fetch-Site/Origin CSRF check with no notion of *which* loopback
  port is legitimate, and the port rule is the thing that stops another
  local service's page from driving this app. All eight enumerated
  origin cases pass unchanged against the new stack, plus a live check
  against the running `mcpdemo` binary.

**The settle guarantee survives the port.** `bridge.do` runs inside the
SDK's tool handler, so the handler does not return — and the SDK does
not write the response — until the barrier round has come back and the
frame has been composed. No sleeps were added anywhere.

**Behavioral deltas, all in the transport envelope.** The handler runs
`Stateless: true` with `JSONResponse: true`, which fits a server with
exactly one app behind it: each POST is independent, the SDK synthesizes
initialized state for a request that arrives without a handshake (so a
bare `tools/call` from curl still works), and responses are
`application/json`. Consequences: `Mcp-Session-Id` is no longer minted
at `initialize` (it named nothing), and `DELETE` is 405 rather than 204
(there is no session to delete). `GET` is still 405. One error shape
changed: a method the protocol does not define is refused by the SDK's
transport as HTTP 400 with a plain-text body, where the hand-written
layer returned a JSON-RPC `MethodNotFound`; an unknown *tool* is still a
JSON-RPC `InvalidParams`. `TestNoStreamAndNoSession` and
`TestUnknownMethodAndUnknownTool` pin all of this. The tool inventory,
argument handling, result text and error wording are unchanged, so
`mcpdemo.gif` still shows what happens.

## Extended 2026-08-10: the v1 gaps ([#117](https://github.com/WonderForgeLabs/gooey/issues/117))

Filed from hands-on use (a Python Temporal worker driving a live app);
four gaps closed, one path kept: each new tool has its RPC in
`gooey.control.v1` and its row in the grpc-contract mapping table, added
the same day (see that record's #117 amendment). Landed in
[PR #128](https://github.com/WonderForgeLabs/gooey/pull/128).

**`patch_markup(name, source)` — targeted subtree replacement.** The
machinery the original punt said did not exist now does, and the tool is
built from it: the fragment builds against the live context into scratch
Named/Declared tables, the target's slot is found by walking
`Container.ChildComponents()` for pointer identity, the slot is written,
and the new `Composer.InvalidateStructure()` (a one-line export of the
Dynamic containers' `structureChanged` path) makes the next frame
re-sync paint nodes and the input tree while KEEPING every surviving
component's node — clean/dirty state, focus, caret and all. That reuse
is why a patch costs the patched subtree, not the page, and why sibling
state survives by construction rather than by copying.

Three recorded rules:

- **The name is the address, and the address survives.** The fragment's
  root element must carry the same `Name=` as the element it replaces —
  refused otherwise — so an agent iterating on one panel patches the
  same name every round. Fragment names are merged into the page's
  table (departed subtree names out, fragment names in); a fragment
  name colliding with a surviving element is refused before anything
  moves.
- **Layout attributes not restated are preserved.** A fragment
  describes a panel's content; its cell in the parent's grid is the
  parent's business. Every `applyLayout` attribute (`Grid.Row`,
  `Width`, `Margin`, …) absent from the fragment root is copied from
  the old element's `Layout`, per attribute — restating one does not
  surrender the others. "Restated" is syntactic presence, extracted by
  a light second scan of the already-validated source.
- **The parent must be rewritable.** Supported parents are the builtin
  containers whose child sets are public fields — VStack, HStack, Grid,
  Canvas, ButtonBar, Border('s Child) — plus the root itself, which
  degrades to a whole swap. The same deliberate type-switch ceiling
  `tree_snapshot` has; a third-party container's children cannot be
  rewritten without reflection.

**`list_styles`** — a separate tool (not a field bolted onto
`list_values`, so the RPC mapping stays 1:1): the `Context.Styles`
names, each with only its SET attributes (`fg`/`bg` as `#rrggbb`,
`bold`/`dim`/`underline`/`reverse` when true). Exists because an
unknown `Style=` name silently renders unstyled — a generator that
cannot see the table can only guess.

**`validate_markup(source)`** — `swap_markup`'s exact parse-and-bind
path with the attach cut off: scratch tables, build, restore, discard.
Nothing is attached and nothing is Set, so no paint node dirties and no
frame is composed — the unit test pins the frame counter, the e2e pins
zero bytes on the pty. An INVALID document is a *normal result*
(`valid:false` + the typed load error text), not a tool error: the tool
was asked whether the markup is valid and it answered, which is what a
write→check→regenerate loop wants to branch on.

**`structuredContent` + `outputSchema`** — published for the tools
whose results are data (`tree_snapshot`, `list_values`, `list_styles`,
`validate_markup`), via `Tool.OutputSchema` handed to the SDK and the
result set as `structuredContent` alongside the same JSON as text, so
text-only clients keep working. Schemas are hand-written like the input
schemas (the SDK's explicit `Server.AddTool` path neither derives nor
validates them — validation is the client's, and the Python SDK does
validate, so the schemas are permissive about extras and strict only
about what is always present). `screen_text` stays text — its result IS
text — and the mutation acks stay text-only for now (additive later).
Slices in structured results must be non-nil: a nil slice encodes as
JSON `null` where the schema says array.

**Declared properties in `tree_snapshot`.** New retention machinery in
markup: `Context.Declared` — a PAGE-WIDE registry (`map[Component]
DeclaredSurface`, created on demand, inherited by reference through
control instantiation the way Styles are, where `Named` is deliberately
per-instance) — records every control instance built with
`<x:Property>` declarations, keyed by its root component, with the
declaration list and the instance's resolved handles. The snapshot walk
looks each component up and emits `control` (the file) and `declared`
(name, declared type, current value; `any` handles report the `%T` of
what they hold — the descriptor ceiling). `Page.Build`, `Watch` and the
MCP swap/patch paths reset/merge the registry the same way they handle
`Named`, with the same scratch-and-restore atomicity. The ceiling for
arbitrary Go components is unchanged and deliberate: declared surfaces
serialize; undeclared Go structs never will.

## Extended 2026-08-10: runtime viewmodel growth (#89)

Landed in [PR #139](https://github.com/WonderForgeLabs/gooey/pull/139).
Found by a peer session driving `cmd/mcpdemo`: `swap_markup` rebuilds
against the app's EXISTING context, so a page could never introduce a
bound property the app didn't pre-register — `ProgressBar
Value="{{.Pct}}"` was unreachable on any app without an int property.
The service layer (#111) and the contract already carried the fix
(`control.Registration`, `Service.Register`, `SwapMarkup(source,
regs)`, the gRPC `RegisterProperties` RPC and `SwapMarkupRequest.
register`); this extension is the MCP adapter catching up — the only
layer where work remained.

**`swap_markup` gains an optional `register` argument** — an array of
`{name, type, value?}` — parsed to `[]control.Registration` and handed
to the same `SwapMarkup` call the adapter always made (it passed nil
before). Registrations apply BEFORE the build, so the new page may bind
the new names; a failed build rolls them back along with the tree and
the Named table (control's existing atomicity — the adapter adds no
wording of its own, the rollback is stated in the tool description and
the load error passes through the usual `toolError` mapping). On
success the ack gains `registered: [names]`.

**`register_properties` is the standalone path** — the MCP face of
`ControlService.RegisterProperties`, argument-for-argument (`properties`,
matching the proto field) — for the iterate-on-a-live-page loop:
register once, then bind the names from as many swaps and patches as it
takes. Existing name = refused (the context is the one source of
truth); batches are all-or-nothing; commands cannot be registered —
behavior needs code, not storage (#89's recorded boundary). Its result
is data an agent acts on, so it publishes an `outputSchema` and returns
`structuredContent` (`registered: string[]`), unlike the structural
mutation acks which stay text-only.

**The registration surface is control's FULL kind table** — string,
int, bool, float, duration, color, `any`, and `image` — deliberately wider than
`set_value`'s kept ceiling, because this is a NEW surface mirroring the
contract's `PropertyRegistration`, not a widening of a preserved one.
Initial-value semantics at the JSON boundary: string/int/bool/float
take the matching JSON value, color a `#rrggbb` string, duration a Go
duration string (`"750ms"` — `time.ParseDuration`, the same syntax
markup's duration literals use), and `any` takes any JSON value, stored
as decoded JSON (control re-parses the payload; a swapped page can bind
the handle wherever a `Property[any]` binds). The asymmetry is
deliberate and pinned by test: a registered duration/any property still
shows as a plain `"value"` entry in `list_values` and still refuses
`set_value` — the #112 ceiling-lift follow-up remains its own deliberate
change, untouched here.

**`unregister_properties` is the inverse** — the MCP face of
`ControlService.UnregisterNames`, added with the dynamic-activities
demo, which invents a bindable name per activity and needs to stop
inventing them permanently. Without it every generated name lives as
long as the process and `list_values` grows monotonically into noise.
Unknown name = refused, batches all-or-nothing, and it publishes an
`outputSchema` (`unregistered: string[]`) for the same reason
`register_properties` does. The semantics worth stating once: removal
does NOT disturb the running tree. A component bound to a removed name
still holds its property handle and keeps rendering and updating; the
name simply goes out of scope for markup built AFTERWARDS. That is what
"unbind it from future pages" means, and it is why a delete flow patches
the markup first and unregisters second.

One schema (`registrationsArg`) serves both tools' argument, so the two
registration paths cannot drift; the server instructions text now names
both. Verified: unit tests (swap-with-register binds previously
unregistered names and the sources are live; failed build and failed
batch both roll back atomically and the names re-register cleanly;
standalone register then a plain later swap binds; duplicate/bad-type/
bad-value wordings; structured round-trip; tools/list surface) plus the
e2e pty test growing the live app's viewmodel over the wire.

## `screen_size`: five claims measurement retired

`control.Service.ScreenSize`'s godoc carried the account of each of these
inline. It grew to 113 lines of `go doc` output, most of it narrative about
what the comment used to say — and `go doc` is the API reference a package
consumer reads, not a place to look for why a sentence was retired. The
contract stayed there; the history is here.

Each entry is a claim that was written down, believed, and then falsified by
running something. They are recorded rather than deleted because four of the
five are the *plausible* reading — a reader who re-derives them from the same
starting point will write them again.

- **"The root-bounds inference equals the terminal only while the root happens
  to fill it — give the root a margin, a fixed `Width` or a non-stretch
  alignment."** Issue #204 said this and so did an earlier draft of the tool's
  justification. It is false. `Composer.Frame` arranges the root with
  `Arrange(Rect{0, 0, c.cols, c.rows})` and `Base.Arrange` stores what it is
  handed, so the root reports the screen whatever it declares; margin, size and
  alignment are applied by `MeasureChild`/`ArrangeChild`, the sandwich the root
  — being nobody's child — never passes through. Measured with a root declaring
  `Margin`, `Width`, `Height`, `HAlign` and `VAlign` together: it reported the
  full terminal. `mcp.TestTheRootFillsTheScreenButForItsMargin` pins it, so the
  *replacement* claim fails rather than rots if the root ever starts honouring
  its own size. (The margin part has been true since
  [#808](https://github.com/WonderForgeLabs/gooey/issues/808), 2026-12-26: a
  root now fills the screen less its margin, because a margin that did nothing
  and said nothing was a bug. Size and alignment still do nothing on a root.)
  The reason the tool survives is the contract — the result IS
  this session's visible surface whatever its scope — not a disagreement about
  numbers.

- **"x/y supply the knowledge that the root you read was the island rather than
  the screen."** A claim about the payload the payload does not support. There
  are six fields and no scope flag, and `(0,0)` is what an unscoped session
  reports *and* what a session scoped to an island arranged at the origin
  reports — `mcpIslandMarkup` is exactly that fixture, which is why
  `islandOffOriginMarkup` had to be added before the origin could be tested at
  all.

- **"A scoped session told the terminal's size gets silence rather than an
  error."** The same comment said thirteen lines down that `mayPoint` refuses
  anything landing outside the island, and a reader who took the first would
  conclude out-of-island clicks fail open. `mayPoint` (`control/input.go`)
  denies both arms — outside the terminal because nothing would receive it, and
  inside the terminal but outside the island because the target is not in
  `islandSet`. Silence *is* what an **unscoped** session gets, since `mayPoint`
  returns nil with no grant and the event dispatches to nothing; the sentence
  was true of the session the paragraph was not about.

- **"An ordinary cell-plane app reports 0/0 for the cell metrics."** True only
  while the probe is off. There are **two** substitution sites and this named
  the second: `term.Screen.Detect` substitutes `DefaultCellW/H` on
  `caps.CellW == 0` alone, with no plane test at all, so a probed cell-plane app
  in a terminal that ignores `CSI 16 t` reports 10x20; `App.caps`' backfill
  (`c.CellW <= 0 && a.pixelPlane(c)`) can only fire where the first did not.
  The surviving rule runs the other way and is the one the clients receive in
  `mcp.cellProbeRule`: **0 means certainly unmeasured; non-zero means usable,
  not measured.**

- **`SendMouse` is the MCP tool name, not the Go method.** The Go method is
  `control.Service.SendPointer`. The type's method doc had it right while the
  struct field doc — the half `go doc control.ScreenSize` prints, and the half a
  Go caller meets first — did not. The same paragraph also named `SendKeys` as
  an API the origin must be converted for; `SendKeys` takes no coordinates.

The general shape, which is why this section exists rather than a line in a
changelog: **four of the five were corrections to a justification, not to
behaviour.** The tool did the right thing throughout. What kept being wrong was
the sentence explaining why — and a wrong justification is what gets a correct
mechanism removed by the next person simplifying it.

A sixth correction belongs with them without being one of them, because it is
the same failure one layer down and not a claim anybody believed. `App.caps`'
doc cited `term/term.go:291` for `term.Screen.Detect`'s `caps.CellW == 0`
substitution — the first of the two sites the fourth entry above is about. By
the time #504 read it, line 291 had become the middle of `DecoderDone`'s doc
comment, so a reader checking the cell-metrics rule landed on the decoder
tripwire with nothing to tell them they were in the wrong place. A line number
in prose rots silently and nothing can see it go: the three other surfaces
carrying this rule (`mcp.cellProbeRule`, `control.ScreenSize`'s doc,
`docs/learn/08-remote-control.md`) all cite by name, and `App.caps` now does
too.

## Extended 2026-12-26: a port that survives a restart ([#344](https://github.com/WonderForgeLabs/gooey/issues/344))

A client registration is a static URL and the default port was a new one
every run, so every registration died with the app. A fixed default port
is not the answer: two instances at once must both work
([#188](https://github.com/WonderForgeLabs/gooey/issues/188)).

`Options.PortFile` names a file that remembers the port. The rules:

- The remembered port is tried first, on the host `Addr` gives. The file
  never supplies a host.
- Taken means an ephemeral port for this run, and the file is left
  alone. Whoever has the port may be the first instance, and a client is
  registered against it. Which of the two it is does not matter: a
  program that holds the port for a moment must not cost it either.
- The port is written when it is bound, not on `Close`, so a crash keeps
  it. The write is a hard link of a finished temporary file, which
  refuses an existing one: of two first runs that race, one is remembered.
- A file that holds no usable port (1024 to 65535) is replaced, and one
  that cannot be read or written is ignored. Neither stops the server.
- An `Addr` with a port of its own neither reads nor writes the file.

It is off by default, so a library user's app writes nothing to disk it
did not ask for. `UserPortFile(name)` is the usual path, and `Listen` is
the same listener for a host that mounts `Handler` itself
(`apps/kanban`).

A discovery file that a client looks up was the other candidate. It needs
a launcher or a shim between the client and the app, because no MCP
client reads one.
