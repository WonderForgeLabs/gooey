# gooey.serve.v1: the semantic transport and its gRPC binding

**Issue:** [#597](https://github.com/WonderForgeLabs/gooey/issues/597)
**Date:** 2026-12-19
**Status:** decided.

## What was asked for

A host stores surfaces: markup and values. A thin client, such as a React
or .NET MAUI app, shows one. The client never sends markup or values. It
opens a surface by id, draws the semantic tree it gets
([role set v1](2026-12-19-role-set-v1.md)) with native controls, and sends
back what the user did. The server builds the page headless with package
`serve` and answers each act with the diff of the tree.

This record is the wire contract for that: `proto/gooey/serve/v1/serve.proto`.
It sits beside `gooey.control.v1`
([record](2026-08-10-grpc-contract.md)) and follows its rules: the type
system is `control.v1`'s `TypedValue`, evolution is additive, and the
generated Go, Python and TypeScript are committed.

## Package and service

`package gooey.serve.v1`, one file, `service Serve` with three RPCs:

| RPC | Request | Response |
|---|---|---|
| `Open` | `OpenRequest{surface_id, hello}` | `Snapshot` |
| `Get` | `GetRequest{surface_id, since_revision}` | `GetResponse{snapshot or diff}` |
| `Act` | `Act` | `ActResponse{diff or stale_snapshot}` |

`Open` returns a `Snapshot` and `Act` takes an `Act` directly, so no
`OpenResponse` or `ActRequest` exists, and the service is `Serve`, not
`ServeService`. `buf lint` asks for those names, so `serve.proto` carries
a `buf:lint:ignore` for each rule these break.

## Message by message

- **`Hello`**: `client` (a name for the host's logs), `role_set_version`
  and `capabilities`. It mirrors `serve.Hello`. A server refuses a client
  whose role set is older than its own.
- **`OpenRequest`**: `surface_id` and `hello`, and nothing else. A client
  never sends markup or values (see "The host's store").
- **`Surface`**: `id`, `kind` (`page`, `sheet`, `notification`), `version`
  (changes when the markup changes) and `revision` (changes when the state
  changes). It names what a tree belongs to and carries no content.
- **`Node`**: `serve.Node` field for field. `role` is an open string, so a
  later role set adds no enum value. `States` is its own message.
- **`Node.value`** and **`Node.hints`** are `gooey.control.v1.TypedValue`.
  A scalar is its case: string, int, bool or float. Anything else, such as
  the `options` list of a `choice`, the `cell` of a grid child or an image's
  `{name, mediaType}` reference, is `any_json`. A value that does not
  marshal is left out, as `gooey.Semantics` says. Records never appear in a
  node, and the read-only rule of `control.v1` holds: a client sets a value
  only through `Act.set_value`, as a string.
- **`Action`**: `kind` (`invoke` or `set`) and `name`.
- **`Op`**: `op` (`OpKind`: insert, remove, move, update), `id`, `parent`,
  `index`, `node` and `fields`. The meaning of each kind is the comment on
  `OpKind`, and it is `serve.Op`'s.
- **`NodeFields`** is an update op's `Fields`. A field that is present
  replaces that field whole, and one that is absent is unchanged, as in
  `serve.Op`. A message cannot say "present and empty" for a hint map or an
  action list, so `hints` and `actions` sit in wrapper messages (`HintSet`,
  `ActionSet`). A `value` that is present with no case set clears the
  value. `name` and `style` are `optional` strings.
- **`Snapshot`**: `surface`, `node` and `revision`.
- **`Diff`**: `surface_id`, `from_revision`, `to_revision`, `ops` and
  `requests`. The ops turn the tree at `from_revision` into the tree at
  `to_revision`.
- **`CapabilityRequest`** and **`CapabilityResult`**: see the capability
  flow.
- **`Act`**: `surface_id`, `revision_seen`, `node_id` and one of `invoke`,
  `set_value`, `capability_result` or `dismissed`. A `oneof` makes "exactly
  one" part of the schema, and an act with none is `INVALID_ARGUMENT`.
- **`ActResponse`**: `diff` or `stale_snapshot`.

## The stale rule

An act on a node that is no longer in the tree is not an error. The server
answers with `stale_snapshot`: the current tree and its revision. The act
changed nothing. The client replaces its tree with the snapshot and lets
the user act again.

`revision_seen` is not what decides this. As in `serve.Session.Apply`, an
act on a node that is in the tree applies whatever revision the client
saw. A node id is deterministic, so a client that is behind still acts on
the right node when the node is still there. Staleness is a property of the
node, not of the number.

`Get` is how a client that missed a response catches up. With
`since_revision` it gets a `Diff` when the server still holds every step
from that revision to the current one, and a `Snapshot` when it does not:
the revision is too old, is unknown, or is ahead of the server, or the
tree moved without a diff (a stale refusal can move the revision). Without
`since_revision` the answer is always a `Snapshot`. A `Diff` from `Get`
joins the steps, so for one step it is the diff the `Act` returned. At the
current revision it is an empty diff.

## The capability flow

A document may call a device capability the client listed in its hello:
`{{nfc:Read `ntag` | into .Tag}}`.

1. The user invokes the node. The `ActResponse` diff carries a
   `CapabilityRequest`: `request_id`, `capability` (`nfc`), `fn` (`Read`),
   `node_id` and `args` (`ntag`).
2. The client runs the capability on the device.
3. The client sends an `Act` with `capability_result{request_id, value}`.
   The session writes `value` into the call's `into` target, once. The
   answer is a diff of the tree.

A client that missed step 1 finds the request in a `Get` diff. A request
that is answered is no longer listed. A `request_id` that is unknown or
already answered is `NOT_FOUND`. A session holds a bounded number of
unanswered requests, `serve.MaxPendingRequests`, and an act that would
make one more is refused.

## The sealed-session rule

A session is sealed. Served markup may declare only the default Gooey
namespace, the serve namespace and `cap/<capability>` for a capability the
client's hello lists. Any other `xmlns` is refused before the build, and a
capability the client did not list is not granted. A host cannot be
tricked into running a namespace it registered process-wide. `Open` reports
a refusal as `INVALID_ARGUMENT` with the message, and the message names the
namespace.

## The host's store

A client sends an id. The server resolves it through a host callback:

```go
grpc.NewServeServer(func(ctx context.Context, surfaceID string) (serve.Surface, serve.Config, error))
```

The host decides what it stores, who may see it and what `OnCommand` does.
The callback runs on every `Open`. A resolve error is `grpc.ErrSurfaceNotFound`
for `NOT_FOUND`, a gRPC status error that the host chose, or anything else,
which is `INTERNAL` with no detail on the wire.

### One session per surface id

The server keeps one session per surface id, not one per caller. A `Get`
or `Act` carries the surface id and nothing else that names a caller, so
the id is the only key the wire gives. `Open` starts the session from the
stored surface and replaces one that is live. `Act` with `dismissed` ends
it. An `Act` or `Get` on a surface that is not open, or on a session that
closed, is `FAILED_PRECONDITION`, which tells the client to `Open` again.
A server restart ends every session. The server does not evict an idle
session; the set of ids is the host's own store.

A session's hello fixes its capabilities, so two clients with different
capabilities do not share a surface id: the later `Open` replaces the
earlier session.

## Errors

| Case | Code |
|---|---|
| `Open`: unknown surface | `NOT_FOUND` |
| `Open`: client role set older than the server's | `FAILED_PRECONDITION`, with the message |
| `Open`: no id or no hello, markup or values refused, namespace refused | `INVALID_ARGUMENT`, with the message |
| `Act`: stale node | not an error: `stale_snapshot` |
| `Act`: unknown or answered request id | `NOT_FOUND` |
| `Act` or `Get`: surface not open, session closed | `FAILED_PRECONDITION` |
| `Act`: not exactly one action | `INVALID_ARGUMENT` |
| anything else, including an error from the host's `OnCommand` | `INTERNAL`, with no host detail |

`serve.Apply` returns a plain error for an act it refuses (a node with no
such action, a disabled node, a value that does not parse), with no
sentinel to tell it from a host error, so those answer `INTERNAL` too.

## For hosts: realtime carries ids only

The contract has no push stream. A host that wants a client to hear of a
change, for example through a WebSocket, a server-sent event or a mobile
push, sends only the surface id and the revision. The client then calls
`Get` with `since_revision`. A push channel that carried content would be a
second path for the tree, outside the host's access checks and unable to
say stale. It is also the one that a notification service sees. The
content crosses only the `Serve` RPCs.

## Evolution

The rules are `control.v1`'s:

- Within `v1` changes are additive: new fields, new oneof cases, new enum
  values, new RPCs. Nothing is removed or renamed, and no field changes its
  type or number.
- A removed field is `reserved`, its number and its name.
- A new role, hint or style token is a new
  [role set version](2026-12-19-role-set-v1.md), not a new proto field:
  `role` is a string and hints are a map. It lands in the server, in both
  clients and in the conformance fixtures together.
- A new kind of op or of act is a new enum value or oneof case. A client
  ignores an op kind it does not know and, if it cannot draw the result,
  asks `Get` without `since_revision` for a snapshot.
- A breaking redesign is `gooey.serve.v2`, a package beside this one.

`buf lint` and `buf breaking` against `main` gate it, and the committed
generated trees are checked for drift, as for `control.v1`.

## Tests

`grpc/serve_test.go`: `TestServeServerRoundTrip`,
`TestServeServerStaleActIsAnAnswerNotAnError`,
`TestServeServerGetFallsBackToSnapshot`,
`TestServeServerGetCatchesUpAcrossActs`,
`TestServeServerOpenRefusals`, `TestServeServerHidesResolveFailures`,
`TestServeServerRefusesASurfaceOfAnotherID`,
`TestServeServerRefusesAnActWithNoOrManyKinds`,
`TestServeServerActOnASurfaceNotOpen`,
`TestServeServerCommandFlowsToTheHost`,
`TestServeServerHidesHostCommandErrors`,
`TestServeServerCapabilityFlow`,
`TestServeServerOneSessionPerSurface` and `TestServeNodeToProto`.
