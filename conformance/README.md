# Served-UI conformance suite

This directory holds the fixtures that any client of `gooey.serve.v1`
must agree with. The server cases test the server. The client cases are
data for a client's own tests (React in TypeScript, .NET MAUI in C#):
they need no Go. `clients/web/gooey-react/test/conformance.test.tsx` runs
them for React.

The Go side is `grpc/conformance_test.go`. It sits in the `grpc` module,
and these fixtures sit here, because the test needs the module's own
proto converters and the root module takes no protobuf. A nested module
here would need its own go.mod pinned to a published commit of every
module in the tree; a test file in `grpc` needs none of that. Run it:

```sh
cd grpc && go test -run 'Conformance|ClientFixtures' .
cd grpc && go test -run 'Conformance|ClientFixtures' -update .   # rewrite every golden
```

After `-update`, read every changed golden before you commit it.

## Format

Every `.json` file here is JSON that the proto JSON mapping reads and
writes (protojson), for the messages of
`proto/gooey/serve/v1/serve.proto`: `Hello`, `Act`, `Snapshot`, `Diff`,
`Op`, `Node`. Decode them with your generated code.

- Keys are sorted and indented by two spaces, so a diff is readable.
  protojson's own output varies its whitespace between builds on purpose,
  so the suite sorts the keys itself.
- `int64` fields are strings (`"revision": "2"`), as protojson writes them.
- A field with its default value is absent. An absent `states` is an
  all-false `States`.
- `value` and `hints` are `gooey.control.v1.TypedValue`. A list or an
  object (a `cell` hint, a grid's `rows` and `columns`, `options`, an
  image reference) is `anyJson`, which is a `bytes` field, so it is the
  base64 of UTF-8 JSON.
  `{"anyJson": "eyJtZWRpYVR5cGUi..."}` decodes to
  `{"mediaType":"image/png","name":"logo.png"}`.
- The bytes of `anyJson` are what Go's `json.Marshal` writes: object keys
  sorted, and `<`, `>` and `&` escaped as `\u003c`, `\u003e` and
  `\u0026`. Another JSON encoder writes the same value with other bytes.
  So a client decodes `anyJson` and compares JSON values, never the
  base64 strings.
- Every node has a role of the role set; none has an empty role. A
  grouping with no role of its own, and the root of a page whose root
  makes no node (empty or hidden), is a `stack` with `axis` `vertical`
  and `gap` 0.
- A message in an error is informational. Compare the gRPC `code`, never
  the text.

## Server cases: `server/<case>/`

Inputs:

| File | Holds |
| --- | --- |
| `page.gooey` | the surface's markup |
| `values.json` | the surface's values; an integer literal is an int, an array of objects is the records of a list |
| `hello.json` | the `Hello` the client sends |
| `surface.json` | optional `{id, kind, version, revision}`; the default is `s1`, `page`, 1, 1 |
| `acts.json` | optional array of `Act`, sent in order to one session |

The test serves the surface through `ServeServer`, opens it with the
hello and sends the acts. `want/` holds what the client sees:

| File | Holds |
| --- | --- |
| `want/0.snapshot.json` | the `Snapshot` of the `Open` |
| `want/0.refused.json` | instead of a snapshot, `{"error": {code, message}}` when the `Open` was refused |
| `want/<n>.result.json` | the answer to act `n` (from 1): one of `diff` (an `Diff`), `stale_snapshot` (a `Snapshot`) or `error` (`{code, message}`), and `commands`, the host commands the act fired (`serve:Command`) in order |

A `diff` whose `fromRevision` equals its `toRevision` changed nothing.
The session id is not in the fixtures: the server makes it at random.

Cases, by what they pin:

- `role-*` is one case for each role of the role set: `stack`, `grid`,
  `group`, `tabs` (and `tab`), `text`, `button`, `check`, `choice`, `field`,
  `image`, `progress`, `list` (and `item`). `every-role` draws all of them
  in one page.
- `role-field` is a `set_value` that `Validate` marks invalid, and then
  valid again.
- `role-list` is a keyed list: a row's id is its key, and a selection
  changes only `states` and `value`.
- `role-grid` gives each track kind: `rows` and `columns` list the
  tracks as markup writes them (`Auto`, `3`, `*`, `2*`).
- `style-tokens` gives each style token, a style of the host's own, which
  is not sent, and a bound one that changes: a token, a word that is none,
  and a token again.
- `hidden-root` is a page whose root is hidden: the snapshot is a root
  `stack` with no children.
- `capability-roundtrip` is a device capability: the act's diff carries a
  `CapabilityRequest`, the `capability_result` fills the bound `into`
  target, and an answered or unknown request id is `NOT_FOUND`.
- `notification` is a notification surface, a button that fires a host
  command, and a `dismissed` act.
- `stale-act` is an act on a node that the previous act removed: the
  answer is the current snapshot, not an error.
- `refuse-*` are the refusals of an `Open`: a client on an older role set,
  a capability the hello does not list, and markup the role set does not
  allow (`INTERNAL`: it is the host's markup, so the wire holds no detail).
  `refuse-row-input` is such markup: an input inside an `ItemsView` row,
  which the role set keeps read-only.

## Client cases: `client/<case>/`

A client case holds what a client receives and the tree it must end
with. A case made by the server has these files:

| File | Holds |
| --- | --- |
| `source.json` | `{"server": "<case>"}`: the server case the page, values and hello come from, and `"noActs": true` to leave its acts out. Not for a client |
| `rebuilds.json` | optional array of values that replace the surface's current ones, one step each, as when a host rebuilds a surface and the server sends the diff |
| `snapshot.json` | the `Snapshot` a client holds first |
| `diffs.json` | an array of `Diff`, in order; each starts at the revision the one before it ended at |
| `want.dump.json` | the tree after the diffs |
| `taps.json`, `want.acts.json` | optional: what a person did, and the `Act` the client must send |

To run a case, a client decodes `snapshot.json`, applies each `Diff`'s ops
in order, and compares the result with `want.dump.json`.

**The dump** is the tree in pre-order as a list of
`{id, role, name, value, states, style}`. `value` is the proto JSON of the
node's `TypedValue`, or `null` when it has none. `states` is the proto
JSON of its `States`. `style` is absent when the node has none. A client
compares these fields of its own model for each node, in this order.

**Ops** apply in order. `insert` puts `node` (with its subtree) at
`index` in `parent`. `remove` deletes `id` with its subtree. `move` puts
`id` at `index` among the other children of `parent`. `update` replaces
each field that is present in `fields` whole, and a `value` that is
present with no case set clears the value. The reference is
`serve.Apply`.

**Taps.** `taps.json` is a list of `{gesture, node}`:

- `tap` presses a button, flips a check, opens a tab, picks a row, or
  presses a button in a notification. A tab or a row names the node the
  act is for in `actNode` (the `tabs` or `list` node), because the tab or
  row has no action of its own. The act is `set_value` with the index.
- `input` gives a field its text or a choice its index in `value`. The act
  is `set_value`.
- `capability` answers a request. `node` holds the request id and `value`
  the answer. The act is `capability_result`.

`want.acts.json` has the act for each tap, in order. A client sends
`node_id` and its action, and sets `revision_seen` to the revision it
holds; the suite does not compare that field. The Go test sends every act,
in order, to one fresh session and checks that the server accepts it: it
answers with a diff, not an error and not a `stale_snapshot`.

`refuse-unknown-role` is a client case that is not made by the server: a
`snapshot.json` that has a role outside the role set, and
`want.refusal.json`: `{reason: "unknown_role", role, node}`. A client
that draws role set version 2 must refuse to draw the snapshot, and must
say that the role is unknown. It must not skip the node and draw the
rest. The test checks that the fixture has exactly that one unknown role.

## What the suite cannot say

A snapshot carries no role set version, and a server accepts a client on
a newer role set than its own. A client on version 2 that meets a server
on a later version learns it only through an unknown role, which is the
case above.
