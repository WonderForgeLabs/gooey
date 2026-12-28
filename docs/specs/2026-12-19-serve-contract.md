# gooey.serve.v1: the semantic transport and its gRPC binding

**Issue:** [#597](https://github.com/WonderForgeLabs/gooey/issues/597)
**Date:** 2026-12-19
**Status:** decided.

## What was asked for

A host stores surfaces: markup and values. A thin client, such as a React
or .NET MAUI app, shows one. The client never sends markup or values. It
opens a surface by id, draws the semantic tree it gets
([role set v2](2026-12-24-role-set-v2.md)) with native controls, and sends
back what the user did. The server builds the page headless with package
`serve` and answers each act with the diff of the tree.

This record is the wire contract for that: `proto/gooey/serve/v1/serve.proto`.
It sits beside `gooey.control.v1`
([record](2026-08-10-grpc-contract.md)) and follows its rules: the type
system is `control.v1`'s `TypedValue`, evolution is additive, and the
generated Go, Python and TypeScript are committed.

## Package and service

`package gooey.serve.v1`, one file, `service ServeService` with these RPCs:

| RPC | Request | Response |
|---|---|---|
| `Open` | `OpenRequest{surface_id, hello}` | `OpenResponse{session_id, snapshot}` |
| `Get` | `GetRequest{session_id, since_revision}` | `GetResponse{snapshot or diff}` |
| `Act` | `ActRequest{session_id, act}` | `ActResponse{diff or stale_snapshot}` |

The file passes `buf lint` with the `STANDARD` rules and no
`buf:lint:ignore` comment.

## Message by message

- **`Hello`**: `client` (a name for the host's logs), `role_set_version`
  and `capabilities`. It mirrors `serve.Hello`. A server refuses a client
  whose role set is older than its own.
- **`OpenRequest`**: `surface_id` and `hello`, and nothing else. A client
  never sends markup or values (see "The host's store").
- **`OpenResponse`**: `session_id` and the first `snapshot`. The session id
  names the session in every later call (see "Sessions").
- **`Surface`**: `id`, `kind` (`page`, `sheet`, `notification`) and
  `version` (changes when the markup changes). It names what a tree
  belongs to and carries no content. The revision is `Snapshot.revision`
  only; field 4 and the name `revision` are reserved in `Surface`.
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
- **`Snapshot`**: `surface`, `node`, `revision` and `requests`, the
  capability requests the session still waits on.
- **`Diff`**: `surface_id`, `from_revision`, `to_revision`, `ops` and
  `requests`. The ops turn the tree at `from_revision` into the tree at
  `to_revision`.
- **`CapabilityRequest`** and **`CapabilityResult`**: see the capability
  flow.
- **`GetRequest`**: `session_id` and an optional `since_revision`.
- **`Act`**: an optional `surface_id` (when set it must be the session's),
  `revision_seen`, `node_id` and one of `invoke`, `set_value`,
  `capability_result` or `dismissed`. A `oneof` makes "exactly one" part of
  the schema, and an act with none is `INVALID_ARGUMENT`.
- **`ActRequest`**: `session_id` and the `act`.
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
   answer is a diff of the tree. When a later request for the same target
   was answered before it, `value` is passed over: the target keeps the
   answer to the last request made. The request is answered all the same.

A client that missed step 1 finds the request in a `Get` diff, or, when
it resyncs from a `Snapshot` (a `Get` without `since_revision`, a
`since_revision` the history no longer holds, or a `stale_snapshot`), in
the snapshot's `requests`, which lists every request still unanswered. A
request that is answered is no longer listed. A `request_id` that is unknown or
already answered is `NOT_FOUND`. A session holds a bounded number of
unanswered requests, `serve.MaxPendingRequests`, and an act that would
make one more is refused.

## The sealed-session rule

A session is sealed. Served markup may declare only the default Gooey
namespace, the serve namespace, `cap/<capability>` for a capability the
client's hello lists, and the value namespaces that the host grants in
`Config.Values`. Any other `xmlns` is refused before the build, and a
capability the client did not list is not granted. A host cannot be
tricked into running a namespace it registered process-wide. `Open` reports
a refusal as `INVALID_ARGUMENT` with the message, and the message names the
namespace.

## The host's store

A client sends a surface id. The server resolves it through a host
callback, and asks a second one whether the caller may use it:

```go
grpc.NewServeServer(resolve, authorize, opts...)
// resolve:   func(ctx context.Context, surfaceID string) (serve.Surface, serve.Config, error)
// authorize: func(ctx context.Context, surfaceID string) error
// option:    grpc.WithOnChange(func(ctx context.Context, surfaceID string, values map[string]any, revision int64))
```

The host decides what it stores, who may see it and what `OnCommand` does.
`resolve` runs on every `Open`. Its error is `grpc.ErrSurfaceNotFound` for
`NOT_FOUND`, a gRPC status error that the host chose, or anything else,
which is `INTERNAL` with no detail on the wire.

### Storing what a session changed

`WithOnChange` sets a hook that the server calls after each act that
moves a session's revision. It gets the act's context, the surface id,
the session's values after the act (`serve.Session.Values`, the same
keys and types the surface was opened with) and the new revision. An act
that changes nothing, a refused act and a stale act do not call it.

A host stores the values and the revision together, and `resolve` returns
both, the revision as `Surface.Revision`. A session counts on from that
revision, so a host that does not return it starts the next session at a
lower one.

Calls for one session come in revision order, one at a time, so each call
replaces what is stored. A host does not compare revisions to choose what
to keep. Two live sessions on one surface count separately from the same
start, so the higher revision is the session that acted more, not the
newer edit. Each reports all of its values, so the last call wins and the
other session's edits are lost. That is a stated limit.

The hook runs on the goroutine of the `Act` call, after the act. It may
block, and the session's next act then waits until the hook returns or
that act's own context ends. An act that gives up has changed nothing. The
hook may call `Get`. An `Act` on the same session from the hook waits for
the hook itself, so it can only fail when its context ends. The act's
context ends when the client goes away, so a host writes to its store with
`context.WithoutCancel`, or a client that disconnects can lose the write.

A handler's result that arrives between acts can move the revision at a
`Get` or a stale act, and neither calls the hook. The next act that changes
something reports that result's values with its own. Until then the store
holds the older values and revision. That is a stated limit.

### Values the host changes

`ServeServer.SetValues(surfaceID, values)` gives every live session of a
surface new values, such as the readings of a status page (added
2026-12-24, [#613](https://github.com/WonderForgeLabs/gooey/issues/613)).
Each session takes them in one step, through `serve.Session.SetValues`,
and keeps the step as a diff, so a client's next `Get` answers with it. No
message or call of the contract changed.

- `values` holds the ones that change. What a person typed into the others
  stays. A name or a type that the surface was not opened with is refused
  whole, for that session.
- It runs no command and does not call `WithOnChange`: the host knows what
  it set. The next act's call reports all values, these included.
- It does not count as use of a session, so a session nobody asks for
  still ends at its TTL.
- A host changes its store first and calls `SetValues` after. `resolve` may
  read the store just before the change, and the session go live just after
  the call, so an `Open` under way collects the values set meanwhile, the
  later value of a name winning, and takes them before its first snapshot.
  One it cannot take is dropped, and the `Open` goes on.
- `OnCommand` may call it. That is the ordinary case, a button that changes
  the page, and it runs while the act holds its session. So the history has
  a lock of its own, no host code runs under that lock, and a step is
  recorded in revision order although the command's comes before the act's.
  The act answers with its own diff only; the command's follows at the next
  `Get`.

### Authorization

`authorize` is required: `NewServeServer` panics on a nil one, so a server
is never open to every caller by omission. `Open`, `Get` and `Act` call it
before anything else, with the surface id of the request or, for `Get` and
`Act`, the surface of the session the session id names. A gRPC status
error from it passes through. Any other error is `PERMISSION_DENIED` with a
generic message. A refused call changes nothing: it does not touch the
session, and a refused `dismissed` does not end it.

### Sessions

Each `Open` starts its own session over the stored surface and returns its
`session_id`: 128 random bits from `crypto/rand`, base64url. Several
clients may hold sessions on one surface, each with its own tree, revision
and history, so one client's acts never reach another's session. A
`session_id` that is not live is `FAILED_PRECONDITION`, which tells the
client to `Open` again. The id is the capability to the session as well as
a name for it, so the host's `authorize` is the access check and the id is
not a replacement for it.

A session ends on `dismissed`, on `Close` of the server (a server restart
ends every session), and by the server's limits. Every limit is positive;
`NewServeServer` panics on one that is not, as it does on a nil hook.

- An idle limit, `WithSessionTTL`, default `DefaultSessionTTL`. A session
  not used for that long is dropped.
- A limit per surface, `WithMaxSessionsPerSurface`, default
  `DefaultMaxSessionsPerSurface`. An `Open` past it drops that surface's
  own least recently used session, and no other surface's. A caller that
  opens many sessions on a surface it may use can therefore only replace
  sessions of that surface.
- A limit on all sessions, `WithMaxSessions`, default
  `DefaultMaxSessions`. An `Open` at it, by a surface that is under its
  own limit, is `RESOURCE_EXHAUSTED`. It never drops another surface's
  session.

These limits are known and accepted, and tracked in
[#610](https://github.com/WonderForgeLabs/gooey/issues/610):

- On a surface that several people may open, one caller's `Open` can drop
  another caller's session. The per-surface limit drops that surface's
  least recently used session, whoever owns it.
- An authorized caller can fill the server's limit, so that other
  callers' `Open` is `RESOURCE_EXHAUSTED`. There is no quota per
  principal.

A host binds each surface to one person, so that only they can open it.
The limits then cannot reach across people.

The reference server also has these limits:

- It reads the host's store only at `Open`. Values the host changes later
  reach live sessions through `SetValues` (below). A change of the markup
  reaches a client only through a new `Open`.
- Capability requests live in the session's memory. A request is lost
  when its session is evicted or the server restarts, and a session that
  a host rebuilds from stored values holds none.

The least recently used session is found in constant time: the server
keeps its sessions in lists ordered by use, one for all and one per
surface.

Idle sessions are swept at each call and by a janitor on a ticker, whose
interval is the TTL or a minute, whichever is shorter. `Close` stops the
janitor, so a quiet server does not hold a session past its TTL. A call
with an evicted id is `FAILED_PRECONDITION`.

`Get` keeps a bounded history of acts: `maxServeHistory` diffs, a count of
diffs and not bytes. A client further behind gets a snapshot.

## Errors

| Case | Code |
|---|---|
| `authorize` refuses | the host's status error, or `PERMISSION_DENIED` |
| `Get` or `Act`: session id not live (unknown, dismissed, evicted, closed) | `FAILED_PRECONDITION` |
| `Open`: unknown surface | `NOT_FOUND` |
| `Open`: no id or no hello | `INVALID_ARGUMENT` |
| `Open`: a refusal that depends on the client (`serve.ErrRefused`: an old role set, a capability namespace the hello does not list) | `INVALID_ARGUMENT`, with the message |
| `Open`: the server holds all the sessions it allows | `RESOURCE_EXHAUSTED` |
| `Open`: the server is closed | `UNAVAILABLE`; a closed server holds no session and starts none |
| `Act`: stale node | not an error: `stale_snapshot` |
| `Act`: unknown or answered request id | `NOT_FOUND` |
| `Act`: not exactly one action, or a surface that is not the session's | `INVALID_ARGUMENT` |
| `Act`: a refusal the client caused (`serve.ErrRefused`: no such action, a disabled node, a value that does not parse or is out of range, a computed binding, too many unanswered requests) | `INVALID_ARGUMENT`, with the message |
| anything else, including stored markup that the role set refuses or that fails to build, a panic, and an error from the host's `OnCommand` | `INTERNAL`, with a generic message and no host detail |

`serve.ErrRefused` marks the errors whose text is written for the client.
Only those go back with their text. The host's own errors never do.

At `Open` the stored markup is the host's, not the client's. A markup
refusal by the role set (`serve.Validate`), or a namespace no client could
be granted, is a host fault: `INTERNAL`, with no element, `Name`, path or
URI for the caller. The host reads the cause from `serve.Open`'s own error,
which is not an `ErrRefused`. Only what the client chose changes the
outcome: its role set version and its list of capabilities.

## For hosts: realtime carries ids only

The contract has no push stream. A client learns of a change when it
calls `Get`, and `clients/web/gooey-react` calls it every two seconds. A
host that wants a client to hear sooner, or while it is not running, for
example through a WebSocket, a server-sent event or a mobile push, sends
only the surface id. The client then calls `Get` with `since_revision`, or
`Open` when it holds no session. A push channel carries ids only. One
that carried content would be a second path for the tree, outside the
host's access checks and unable to say stale. It is also the one that a
notification service sees. The content crosses only the `Serve` RPCs.

## Evolution

The rules are `control.v1`'s:

- Within `v1` changes are additive: new fields, new oneof cases, new enum
  values, new RPCs. Nothing is removed or renamed, and no field changes its
  type or number.
- A removed field is `reserved`, its number and its name.
- A new role, hint or style token is a new
  [role set version](2026-12-24-role-set-v2.md), not a new proto field:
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
`TestServeServerOpenRefusals`, `TestServeServerOpenHidesHostErrors`,
`TestServeServerRefusesAnActWithNoKind`,
`TestServeServerMapsRefusedActsToInvalidArgument`,
`TestServeServerSessionIDsGateGetAndAct`,
`TestServeServerCommandFlowsToTheHost`,
`TestServeServerHidesHostCommandErrors`,
`TestServeServerCapabilityFlow`,
`TestServeServerSnapshotCarriesUnansweredRequests`,
`TestServeHistoryTrimDropsWhatItTrims`,
`TestServeServerEachOpenIsItsOwnSession`,
`TestServeServerAuthorizeGatesEveryCall`,
`TestServeServerAuthorizeStatusErrorsPassThrough`,
`TestNewServeServerRequiresAuthorize`,
`TestServeServerDropsASessionIdlePastTheTTL`,
`TestServeServerJanitorSweepsAQuietServer`,
`TestServeServerPerSurfaceLimitDropsOnlyItsOwnLeastRecentlyUsed`,
`TestServeServerOneSurfacesOpensNeverEvictAnothers`,
`TestServeServerRefusesAnOpenAtTheServerLimit`,
`TestServeServerOpenAfterCloseIsUnavailable`,
`TestServeServerOnChangeGetsTheValuesOfEachRevision`,
`TestServeServerOnChangeCallsComeInRevisionOrder`,
`TestNewServeServerRefusesNonPositiveLimits` and
`TestServeNodeToProto`.

`grpc/servevalues_test.go`:
`TestServeServerSetValuesReachesEveryOpenSessionAsADiff`,
`TestServeServerSetValuesReportsWhatASessionRefuses`,
`TestServeServerACommandMaySetValues`,
`TestServeHistoryKeepsRevisionOrder`,
`TestServeServerSetValuesDuringAnOpenIsNotLost`,
`TestServeServerARefusedValueDuringAnOpenIsDropped`,
`TestServeServerAFailedOpenIsForgotten`,
`TestServeServerSetValuesDoesNotKeepASessionAlive` and
`TestServeServerSetValuesWhileClientsAct`.

`serve/values_test.go`: `TestSetValuesIsOneStepThatMovesTheTree`,
`TestSetValuesLeavesTheOthersAlone`,
`TestSetValuesToTheSameValuesKeepsTheRevision`,
`TestSetValuesSetsAllOrNothing`, `TestSetValuesCopiesTheRows`,
`TestSetValuesFromACommandAndFromManyGoroutines` and
`TestSetValuesOnAClosedSession`.

`serve/session_test.go`: `TestClientFaultRefusalsAreErrRefused`.
