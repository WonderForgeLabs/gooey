# Tutorial 11: Read what your app means — the semantic tree

The tree snapshot of [Tutorial 8](08-remote-control.md) says what each
component *is*: a Go type, bounds, props. A client that is not a terminal
needs to know what a component is *for*. This tutorial reads that from
the control plane: each node says it is a button, a check or a field,
names it, and reports its value and its flags.

**Time:** about 15 minutes.
**Prerequisites:** [Tutorial 8](08-remote-control.md).

The finished code is
[`examples/11-semantic-tree`](examples/11-semantic-tree).

## Step 1: Read the semantics of a page

```sh
cd docs/learn/examples/11-semantic-tree && go run .
```

The program builds a small page from markup, takes a snapshot with
`control.Service.Tree`, and prints one line per node that has a role:

```text
stack ""
  text "Newsletter"
  check "Subscribe" value=true [checked]
  button "Save"
  progress "Upload" value=40
```

No terminal draws anything. A snapshot needs a composition, not a screen.

## Step 2: Know the four fields

Each `control.Node` carries four semantic fields. They come from
`gooey.SemanticsOf`, so any component that implements `gooey.Semantic`
takes part.

| Field | Meaning |
|---|---|
| `Role` | What the component is for: `stack`, `grid`, `group`, `tabs`, `text`, `button`, `check`, `choice`, `field`, `image`, `progress`, `list`. Empty when the component has no semantics. |
| `AccessibleName` | The name a client shows or announces, such as a button's label with its mnemonic marker removed. |
| `States` | `Disabled`, `Checked`, `Selected`, `Busy`, and `Invalid` (the validation message; empty means valid). |
| `SemanticValue` | The current value: a string, int, bool or float. `KindUnspecified` when there is none. |

An `Image` has no inline bytes. Its value is JSON, `{"name": …,
"mediaType": …}`, built from its `Ref` property. A client fetches the
picture by that name.

## Step 3: Read it over the wire

The gRPC `TreeNode` carries the same fields as `role`, `accessible_name`,
`states` and `semantic_value`. The MCP `tree_snapshot` tool spells them
`role`, `accessibleName`, `states` and `semanticValue`, and writes a key
only when it says something. A disabled button looks like this:

```json
{"type": "*components.Button", "role": "button",
 "accessibleName": "Save", "states": {"disabled": true}}
```

`TestTreeCarriesSemantics` pins the in-process fields. The gRPC and MCP
forms are checked by `TestSnapshotTree` in the `grpc` module and
`TestTreeSnapshot` in the `mcp` module.

## What you learned

- A node's role, name, states and value are separate from its drawing.
- Every transport reads them from the one `control.Node`.
- A component joins the tree by implementing `gooey.Semantic`.
