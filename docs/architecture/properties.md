# Properties

Everything on a gooey screen that can change is a property: a value that
knows who read it. A component that reads one while it paints is painted
again when the value changes, and nothing else is. This is the one mechanism
that the rest of gooey is built on, and it is a small package with no
dependencies.

<!-- arch:card -->

| Part | Layer | Folders | Imports | Imported by |
|---|---|---|---|---|
| **prop** | Foundations | `prop` | nothing outside the standard library | format, validate, settings, core, components, markup, handlers, control, serve, hosts/player, programs |

<!-- /arch:card -->

```mermaid
flowchart LR
  set["Set on a source"] -->|marks dirty, computes nothing| total["a computed that read it"]
  total -->|marks dirty| paint["the paint of the component that read that"]
  paint -->|OnInvalidate, once| ask["asks for a frame"]
  ask -.->|later, in the frame| get["Get computes again,<br/>and records what it reads"]
  get -.-> total
```

A set only passes a mark along. The work is done when the next frame asks
for the values, so ten sets before it cost one calculation.

## How it works

`prop` is gooey's answer to WPF's `DependencyProperty`, and the
difference in philosophy is the most important design decision in the
codebase.

WPF is **eager**: `SetValue` immediately runs coercion, property-changed
callbacks, binding updates, and invalidation metadata
(`AffectsRender`, `AffectsMeasure`) through the tree, at set time.
gooey is **lazy**, in the Slint lineage: a set marks things dirty and
computes nothing; values are pulled at frame time.

There is one generic type, `prop.Property[T]`, in two flavors:

- `prop.NewSource[T](v)` — a settable value. `Set` assigns and walks
  the dependent set calling `invalidate()`; that is all it does.
- `prop.NewComputed[T](f)` — a derived value. It starts dirty. `Get`
  evaluates only if dirty, and **evaluation itself records
  dependencies**.

The recording mechanism is a package-level evaluation stack:

```go
// evalStack is the active-evaluation stack: reads record an edge to the
// computed property currently on top.
var evalStack []*node
```

When a computed evaluates, `Get` pushes its node, runs the compute
function, and pops. Any `Property.Get` called during that window runs
`recordRead`, which adds an edge from the read property to the computed
on top of the stack. Before re-evaluating, a computed detaches from all
its previous dependencies (`Get` deletes itself from each dep's
`dependents` set) and re-records from scratch. That re-recording is what
makes conditional reads precise: if the compute function is
`if mode { a.Get() } else { b.Get() }`, only the branch actually taken
this time is watched. Changing the untaken branch's source produces no
invalidation at all — `cmd/props` demonstrates this live with a
watched/unwatched source pair you can toggle.

The read-vs-subscription distinction falls out of the same mechanism:
**a read inside an evaluation is a subscription; a read outside is just
a read.** When `evalStack` is empty, `recordRead` returns immediately.
This is not an edge case — the Composer relies on it to keep layout out
of the graph ([why](composition.md#layout-runs-outside-the-evaluation-context)).

Invalidation propagates dirty flags up the dependent graph, and
`OnInvalidate` hooks fire on the clean→dirty transition only:

```go
func (n *node) invalidate() {
    if n.dirty {
        return
    }
    n.dirty = true
    if n.onInvalid != nil {
        n.onInvalid()
    }
    for d := range n.dependents {
        d.invalidate()
    }
}
```

`OnInvalidate` is the render-scheduler hook: it says "something you will
eventually want to repaint has changed", once, no matter how many sets
happen before the next frame. Because values only recompute on demand at
frame time, updates batch per frame for free — ten `Set`s between
frames cost ten dirty-flag walks and one recomputation, where WPF's
model costs ten full notification cascades.

The constraints are stated in the package comment and are real:
properties are confined to the UI goroutine (no locking), and
`Property.Evals()` exists only so tests and demos can prove laziness.
Anything arriving from another goroutine — fetch results in
`cmd/reader`, for instance — crosses onto the UI loop via a channel
before it may `Set`.
