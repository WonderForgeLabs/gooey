# Components, layout and the Composer

Package `gooey` itself: what a component is, how the tree is laid out, and
how a frame repaints only what changed. The built-in components are in a
package of their own, and the core never imports them, so an app's own
component has the same rights as `Button`.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **core** | Core | `.` | graphics, input, prop, render, term, viewport | components, markup, pack logic, handlers, handlers/exec, handlers/temporal, paint/shapes, control, serve, grpc, mcp, serve/browser, hosts/player, programs |

<!-- /arch:card -->

The same package routes [input](input.md) through the tree and runs
[the app's loop](runtime.md). One frame goes like this:

```mermaid
flowchart TB
  watch["read the observed values<br/>Visibility, Frozen"] --> layout["lay out the whole tree<br/>Measure, Arrange, late arrangers"]
  layout --> sync["when the tree changed: add and drop<br/>paint nodes, rebuild the focus order"]
  sync --> sweep["compare each component's bounds and visibility<br/>with the last frame's: clear what it left,<br/>and mark what lay beneath"]
  sweep --> paint["paint the dirty components, in z-order<br/>and whatever lies on what they painted"]
  paint --> flush["send the difference to the terminal"]
```

Layout runs every time. Painting runs only for components whose properties
changed, or that something moved over or off.

## The component model

### Component, Container, Base

The tree is retained: components are persistent objects that survive from
frame to frame, so invalidation can be per-node instead of
rebuild-the-world. The core contract is three methods:

```go
type Component interface {
    Measure(avail Size) Size   // desired size within avail (bottom-up)
    Arrange(bounds Rect)       // final bounds (top-down)
    Render(f *Frame)           // paint THIS component only
}

type Container interface{ ChildComponents() []Component }
```

Two details matter more than they look:

- `Render` paints *this component only*. Children are walked by the
  framework, not the component — `Container` exists so `renderTree` (and,
  critically, the Composer) can enumerate them. This is what lets the
  Composer give every component its own independent paint node.
- Containers paint nothing themselves unless they have chrome.
  `VStack.Render`, `HStack.Render`, and `Grid.Render` are empty;
  `Border.Render` draws only its box and title.

`Base` is the embeddable struct carrying the retained-tree bookkeeping:
arranged bounds (`Bounds() Rect`), the `Layout` properties
(`LayoutProps() *Layout`), and the attachment list (`Attach`/
`Attachments`, used by `KeyBinding` — see [input](input.md#routed-dispatch)).
Third-party components embed `Base` and get all of it.

Every visual property on the built-in components is a `*prop.Property[T]`:
`Text.Content`, `Text.Style`, `Border.Title`, `Border.Style`,
`Button.Content`. There is no second kind of property for literals —
`components.Str("hello")` and `components.Sty(style)` wrap literals as source
properties, so a component field is the same thing whether it came from a
literal, a viewmodel source, or a markup binding — `Image.Src` and
`Image.Cols/Rows` included, since the pixel plane became damage-tracked.

### The measure-arrange sandwich

Layout is the classic XAML two-pass, with one rule: **parents never call
`child.Measure` or `child.Arrange` directly**. They go through
`MeasureChild` and `ArrangeChild` in `layout.go`, which wrap the child's
own methods in the FrameworkElement behavior — the "sandwich":

- `MeasureChild(w, avail)` subtracts `Margin` from the available size,
  clamps to explicit `Width`/`Height` if set, calls `w.Measure` on the
  inner size, overrides the result with the explicit size, adds margin
  back, and caches the result in `Layout.desired`. A `Collapsed` child
  measures as zero.
- `ArrangeChild(w, slot)` carves margin out of the slot, then applies
  alignment: `AlignStretch` (the default) fills the content rect;
  `Start`/`Center`/`End` use the cached desired size and position it
  inside the slot. Only then does `w.Arrange` run with the final rect.

The root is nobody's child, so it gets one part of this: the frame's
layout measures and arranges it in the screen less its own `Margin`
(`rootSlot`). An explicit size, an alignment and a `Visibility` on a root
do nothing.

`MeasureChild` and `ArrangeChild` refuse a component that is already on
their path, and stop at `MaxLayoutDepth` (512). Both record a
`LayoutFault` instead of recursing further, so a constructible markup
cycle costs one frame rather than the process
([#216](https://github.com/WonderForgeLabs/gooey/issues/216)). Layout is
only two of the seven walks over `ChildComponents` that a cycle used to
kill, and the first to die was `Composer.build`, which runs *before*
layout exists and wedges the heap rather than the stack — so capping
here alone would have turned the original crash into a hang.

Six of the seven detect a cycle by identity. Compose, Focus, Focusable
and Render refuse a component that the walk has already met. `Measure`
and `Arrange` cannot, because a container may measure a child twice; they
refuse one that is its own ancestor. That bounds each path and not the
number of paths, so after the first fault they also answer a repeated call
from the first one, until the outermost call returns. Until
[#506](https://github.com/WonderForgeLabs/gooey/issues/506) four of these
only counted depth, and on a container that is its own child twice they
did not return. `HitTest` counts depth and gives up the whole walk at the
cap.

A control that includes itself is usually caught earlier still, as a load
error naming the loop — but not through a row seam.
`<ItemsView.ItemTemplate>` RESETS the cycle ancestry
(`markup/itemsview.go`), because a tree-view template instantiating its
own control is the legitimate shape and identity cannot tell it from the
one that never terminates. What bounds that seam is
`markup.MaxTemplateDepth` (64), counted per row rather than recognised,
exactly as this paragraph's own two walks count depth; a self-supplying
source is a load error naming the TEMPLATE, 64 levels down, rather than
one naming the loop. The two numbers are deliberately different
quantities — 512 bounds a visual tree walked every frame, 64 bounds
nested document loads — and `MaxTemplateDepth`'s doc comment says why
reusing one for the other would make a change to either look safe for
both. Nothing panics: read the report with
`Composer.LayoutFault()`, `App.LayoutFault()`, or `Frame.LayoutFault()`
on the one-shot path. The record is
[`docs/specs/2026-08-23-layout-cycle-bounds.md`](../specs/2026-08-23-layout-cycle-bounds.md),
and the walks outside the root package, most of them with no bound, are
listed in [the rules](rules.md#exceptions) and are
[#375](https://github.com/WonderForgeLabs/gooey/issues/375).

`Layout` itself is the FrameworkElement property set — margin
(`Thickness`, in cells), explicit size, `HAlign`/`VAlign`, and
`Visibility` (`Visible`, `Hidden` = occupies space, renders no content
and is not hit-tested, `Collapsed` = occupies nothing, subtree skipped
entirely). In Go composition it applies via `gooey.L`:

```go
gooey.L(&Text{...}, gooey.Layout{Margin: gooey.M(1), HAlign: gooey.AlignCenter})
```

In markup the same fields are the attributes `Width`, `Height`,
`Margin`, `HAlign`, `VAlign`, `Visibility` (see `applyLayout` in
`markup/markup.go`).

### Grid and star sizing

`Grid` is the workhorse panel: `Rows` and `Cols` are lists of `GridLen`
— `Fixed(n)` cells, `Auto()` (size to content), or `Star(w)` (weighted
share of the remainder), i.e. XAML's `GridLength`. The markup form
parses via `ParseGridLens("Auto,2*,10,*")`.

Measure and arrange split the work: `Grid.Measure` measures every child
once (caching desired sizes), sizes `Auto` tracks to the max desired of
their span-1 children, and leaves star tracks at zero — a starred grid
simply asks for everything it is offered. `Grid.Arrange` then resolves
stars against the final extent with `distributeStars`: fixed and auto
tracks are subtracted, the remainder is split by weight, and integer
rounding leftovers are handed to the last star track so the tracks
always sum exactly to the extent. Star sizing is what replaces the
"greedy child must come last" ordering hack that stack-based TUI layouts
force on you.

### Attached properties, Go-style

Grid placement uses the attached properties `Grid.Row` / `Grid.Col` /
`Grid.RowSpan` / `Grid.ColSpan`. Go has no attached-property store, so
the design takes the honest shortcut, documented on `Layout` itself:

```go
// Layout is the per-element layout state — the XAML FrameworkElement
// properties plus grid attached properties (Grid.Row etc. live here
// because Go has no attached-property store; the element itself is it).
```

The fields live directly on `Layout`; markup maps the dotted attribute
syntax (`<Text Grid.Row="2"/>`) onto them. This means the set of
attached properties is fixed by the framework rather than open-ended —
a limitation the [x:Property spec](../specs/2026-08-10-markup-declared-properties.md)
explicitly decides to keep (markup-declarable *attached* properties are
ruled out there, because they would reintroduce a stringly-typed
per-element bag).

## The Composer

`Compose` in `component.go` is the one-shot path: fresh buffer, full
layout, full render walk. The interesting path is `Composer` in
`composer.go` — the retained, damage-tracked renderer, and the place
where the property graph and the component model fuse.

### Every component's paint is a graph node

`NewComposer` walks the tree once and builds a `paintNode` per component:

```go
n.node = prop.NewComputed(func() int {
    n.rev.Get()
    n.covered = false
    // a hidden node writes no cells (#508 leaf, #591 container)
    if b, ok := w.(Bounded); ok && paintable(w) {
        r := b.Bounds()
        if !isContainer(w) {
            fillRect(c.frame.Cells, r, c.clearStyle(n)) // a leaf
            n.covered = true
        } else if bp := backgroundProp(w); bp != nil {
            ... // a container with a declared background
        }
        // a chrome-only container pre-clears nothing
    }
    outer := c.frame.sink // placements are filed under this node
    n.places = clearToCap(n.places) // NOT n.places[:0]: see the retention note
    c.frame.sink = func(p graphics.Placement) { n.places = append(n.places, p) }
    prevClip := c.frame.Cells.Clip(render.Rect(n.bounds)) // #357
    if paintable(w) {
        w.Render(c.frame)
    }
    c.frame.Cells.Unclip(prevClip)
    c.frame.sink = outer
    c.painted++
    n.stamp = c.frameSeq
    return c.painted
})
```

The pre-clear is a visibility gate, two cases and a fall-through,
spelled out under
[damage semantics](#damage-semantics-pre-clear-leaves-fill-backgrounds-repaint-in-z-order)
below; `c.clearStyle(n)` is what makes it the nearest ancestor's
background rather than the terminal default.

`paintOne` has the same `Cells.Clip` bracket for the one-shot path
([#493](https://github.com/WonderForgeLabs/gooey/issues/493)).

Evaluating the computed *is* painting the component. Because `Render` runs
inside an evaluation context, every property the component reads while
painting — `Content`, `Style`, `IsFocused()`, `IsHovered()`, a bound
viewmodel computed — is recorded as a dependency of that component's paint
node, automatically. This is the payoff line from the package comment:
**"AffectsRender" metadata is discovered, not declared.** WPF makes you
annotate each dependency property with `FrameworkPropertyMetadata
(AffectsRender)`; gooey observes what the paint actually read, and
because computeds re-record on every evaluation, the metadata is always
exactly current — even through conditional reads.

The consequence is minimal damage with zero bookkeeping in components: a
`Set` on any property dirties precisely the paint nodes that read it,
and `Composer.Frame` re-evaluates only dirty nodes into the persistent
buffer. `components/composer_test.go` pins this down (change one of three texts,
exactly one node repaints), and `cmd/props` shows it live (a tick
repainting 2 of 8 components).

### Damage semantics: pre-clear leaves, fill backgrounds, repaint in z-order

Before a dirty leaf repaints, its rect is cleared — to the nearest
ancestor's `Background`, not to the terminal default, so a `Text` inside
a colored panel repaints without punching a default-colored hole. The
read happens inside the leaf's paint node, so the panel's `Background`
property becomes a dependency of every leaf that clears against it:
recolor the panel and they all repaint, automatically.

A `Hidden` component, leaf or container, clears and fills nothing and
stays uncovered, so it writes no cells and forces nothing above it. Its
old cells leave the screen through the visibility sweep on the frame it
turns `Hidden` (see `restoreUnder` below), and that sweep also repaints
a hidden container's still-visible children. Until
[#508](https://github.com/WonderForgeLabs/gooey/issues/508) a hidden
leaf still pre-cleared its rect whenever its node evaluated, and until
[#591](https://github.com/WonderForgeLabs/gooey/issues/591) a hidden
container still filled its rect. Each erased an earlier sibling beneath
it that nothing could repaint, because forcing runs forward only.
`gooey.Compose` applies the same rule in `paintOne`.

A chrome-only container still clears nothing. A `Border`'s bounds
enclose its child; if a title change cleared the whole border rect, the
child's cells would be blanked — and the child's paint node, being
clean, would never repaint them. So containers overpaint their chrome
(box characters, title) in place, and a title change costs exactly one
component.

A container *with* a `Background` is different by declaration: its fill
covers its children, so the Composer's z-ordered repaint puts them back.
Z-order is document order (children above parents, later siblings above
earlier) **in two layers**: the ordinary tree, and then every component
implementing `gooey.Overlay` lifted to the end with its subtree, because
a dropdown is not at a position in the document, it is on top of it. The
marker decides membership and nothing else — which components carry it
is a question for the source, not for a list here.

Within the lifted layer, document order is **not** the whole rule.
`gooey.OverlayRanker` orders it: `OverlayRankPopup` (0), then
`OverlayRankToast` (10), then `OverlayRankAdornment` (20), and a plain
`Overlay` ranks as a popup. Equal ranks keep document order — and that
is a **bucket pass**, not a stable sort. The distinction is the reason
`appendByRank` exists: "stable" was a claim about the standard library
that no mutation of this repo could falsify, whereas appending in
encounter order within a rank makes the property structural and there is
no comparator to get wrong.

The ranks exist because "lifted" alone still left the three hosts
fighting over position — a toast raised while a menu was open landed
under the dropdown and was simply not seen
([#439](https://github.com/WonderForgeLabs/gooey/issues/439)). A rank is
asked of the **lifting root only**: a popup nested inside a toast
inherits the toast's rank rather than sorting out of its parent's run.

One function answers this for both paint paths. `overlayOf` in
`component.go` is the single implementation of membership-and-rank;
`Composer.orderPaint` asks it per paint node and `gooey.Compose`'s
`collectPaint` asks it per component
([#438](https://github.com/WonderForgeLabs/gooey/issues/438)). Before
that the one-shot path had never implemented the rule at all, so the two
exported paint paths answered "what is on top" differently. The
mouse follows the same rule since
[#465](https://github.com/WonderForgeLabs/gooey/issues/465): `hitTest` asks
`overlayOf` too, so all three walks answer "what is on top" alike.

The paint loop forces a repaint of every node above a rect somebody
below just painted — the forcing is a `Set` between evaluations, never
inside one, so the
evaluation-only-reads discipline holds. The same pass makes overlapping
`Canvas` children correct, and three exemptions keep the counts tight:
a chrome-only container never forces its own descendants, a `Hidden`
node writes no cells and so forces nothing, and a `Decorator` (a
component that owns no cells, like the ItemsView row highlight) is
forced from below only while it re-styles something (`LiveDecorator`).
All of it
landed as [PR #88](https://github.com/WonderForgeLabs/gooey/pull/88) (epic
[#26](https://github.com/WonderForgeLabs/gooey/issues/26)), whose three
children are the three cases:
[#27](https://github.com/WonderForgeLabs/gooey/issues/27) the
ancestor-aware leaf pre-clear,
[#28](https://github.com/WonderForgeLabs/gooey/issues/28) the z-ordered
repaint, [#29](https://github.com/WonderForgeLabs/gooey/issues/29) the
hidden container. #29's fill is gone since
[#591](https://github.com/WonderForgeLabs/gooey/issues/591): the
visibility sweep erases a container that turns `Hidden`.

### Layout runs outside the evaluation context

`Composer.Frame` runs layout unconditionally, every frame, before
touching the graph:

```go
layoutTree(c.root, c.cols, c.rows)   // Measure, Arrange, then the late arrangers
```

A component that is placed against another component's bounds, rather than
in its parent's, cannot do it in its own `Arrange`: layout walks children
in document order, and the other one may not have bounds yet. It
implements `gooey.LateArranger`, asks with `gooey.DeferArrange`, and is
called when the whole tree is arranged, in the same frame.
`AdornmentLayer` and `ToastHost` do
([#514](https://github.com/WonderForgeLabs/gooey/issues/514)).

Two reasons, both deliberate. First, layout at terminal scale is cheap —
the POC does not need `AffectsMeasure`-style layout invalidation, and
skipping that machinery keeps the model small. Second, and more
structurally: layout runs *outside any evaluation context*, so property
reads during `Measure` (e.g. `Text.Measure` reading `Content` to count
lines) record nothing. If they did, every content property would become
a dependency of nothing-in-particular, or worse, of whatever computed
happened to be evaluating. The read-vs-subscription distinction in
`prop` is exactly what makes this a one-line non-event.

Bounds changes are reconciled after layout in a per-frame sweep: each
`paintNode` remembers its component's last bounds, and if arrange moved
the component, the vacated region is cleared (to the ancestor
background, so a component shrinking inside a colored panel leaves no
default-colored scar) and the node's `rev` source is bumped —
`rev.Get()` is the first line of every paint closure, so bumping it
force-dirties the paint node. That is how a moved-but-content-unchanged
component still repaints at its new position. The same sweep catches
`Hidden`↔`Visible` flips: the `Visibility` field is plain, so nothing
dirties on its own; the sweep notices the delta, clears the vacated
rect, and drops the node's recorded placements so the pixel plane
follows the cells off screen. Every `Set` in the sweep happens outside
any evaluation — the sweep is the legal place to force-dirty, the same
call-site rule as everywhere else.

### restoreUnder: the reverse half of the z-order pass

The forward paint loop restores what sits *above* a rect somebody
painted. `restoreUnder` is its mirror: when a rect *leaves* the screen —
a component turned `Hidden` or `Collapsed`, departed in a `Dynamic`
re-sync, or moved away — every still-visible node whose bounds
intersect the vacated rect is force-dirtied, and the ordinary paint
loop lays them down again in z-order, in the same frame. The forward
pass can only force nodes *above* a painter, so a vanished overlay's
vacated cells have to be restored from this side. This is what overlays
required to exist: a dismissed menu dropdown or an expired toast covers
cells whose owners are clean paint nodes that would never repaint on
their own. The vanished component itself paints nothing — erasure is a
sweep, and costs zero paint nodes.

### Dynamic: structural change without a rebuild

The tree is *mostly* static: a Composer is rebuilt when the whole tree
is replaced, which is what markup hot reload does. A container that
changes its own child set while the composition is live — `ItemsView`
realizing the rows that actually fit — implements `Dynamic`
(`dynamic.go`):

```go
type Dynamic interface{ SetStructureHook(func()) }
```

The Composer hands every `Dynamic` a hook at build time; the container
calls it after changing what `ChildComponents()` returns — legally from
inside `Measure`/`Arrange`, since layout is exactly when a list learns
its size. The hook only raises a flag. The next `Frame` re-syncs paint
nodes and the input tree after layout and before painting, so a row
realized this frame is painted this frame, and the sync **keeps the
node of every component that is still there**, clean/dirty state and
recorded dependencies intact — realizing one new row paints one new
row, not the tree. Departed components get their last rectangle
cleared, `restoreUnder` run beneath it, and their pixel placements
queued for removal. `Composer.InvalidateStructure` triggers the same
re-sync for a shape change made from outside the tree — the control
plane's markup patch path is the motivating caller. The node-preserving
diff is specified in
[specs/2026-08-10-datatemplates.md](../specs/2026-08-10-datatemplates.md)
and shipped, with ItemsView virtualization, in
[PR #83](https://github.com/WonderForgeLabs/gooey/pull/83) (epic
[#14](https://github.com/WonderForgeLabs/gooey/issues/14)).

`Frozen` (`component.go`) is the adjacent seam, and it reaches the same
flag from the other side: a component whose `Frozen() bool` reports true
takes its *subtree* out of play — no focus stops, no Startables, every
pointer event retargeted to the host — while staying live itself, which
is what lets a design surface keep its own gestures over a picture of a
UI. The Composer arms an observer for it, `armFrozen`, the same shape as
`armVisibility`: a computed that calls `Frozen()`, so any property read
inside subscribes by the ordinary call-site rule, and a real flip raises
the same structural-change flag a `Dynamic` container raises. The
re-sync runs in that frame before anything paints, so the key that turns
design mode on leaves nothing in the subtree reachable by the very next
event. Freezing costs no repaint of its own. The limit is the usual one:
the observer subscribes to what `Frozen()` *reads*, so an implementation
over a plain bool field records no dependency and stays sampled. Design
record:
[specs/2026-08-14-frozen-observed.md](../specs/2026-08-14-frozen-observed.md).

The bool is now a **projection** of a wider answer. "Renders but does not
act" is all-or-nothing, and a design surface needs *frozen except X* — so
the framework asks `FrozenAllows` for a `gooey.Allow`, a comparable
bitmask of interaction categories (focus, each class of key, scoped
bindings, mnemonics, pointer, hover, Startables). `AllowAll` is a member
of that lattice and means "not frozen", so "is this frozen" is exactly
`allow != AllowAll` and there is still one observed value per component
rather than two that can disagree. Nothing about the observer changed:
`armFrozen`'s computed calls both methods, so a host whose permissions
are derived from properties is subscribed by the same call-site rule, and
the per-frame sweep compares `Allow` values — raising the structural flag
on **any** change to the set, because a subtree that starts allowing
hover really does need its watcher registrations rebuilt. Markup reaches
it as `<Frozen Allow="…">` (`components/frozen.go`), and the set is
composed with `handlers/sets`; the vocabulary and its two closure rules
are in
[markup-reference.md](../markup-reference.md#the-allow-vocabulary).

### Start and Close: the composition owns its goroutines

Some elements own a background goroutine — `Timer` (a non-visual
attachment), `Spinner` and `ProgressBar` when animating, `Tooltip`'s
show delay, `ToastHost`'s expiry clock. They implement `Startable`:

```go
type Startable interface {
    Start(post func(func())) (stop func())
}
```

The Composer discovers them on the same walk that builds paint nodes
(attachments included), and `Composer.Start(disp)` brings them to
life; `Composer.Close` stops them. `post` is the *only* way a started
goroutine may reach the property graph: it queues work onto the UI
goroutine via `Dispatcher.Post`, per the confinement rule. Nothing runs
until `Start`, which makes "started" a property of the composition
rather than of the component — a tree that was built but never composed
never ticks. A `Dynamic` re-sync gets the same treatment: arrivals are
started if the composition is running, departures are stopped, so a row
realized on frame 40 is treated exactly like one that existed at frame
0.

The stop function must **join**, not just signal — `close(done);
<-stopped` — because a tick that already won its `select` still posts
before stop returns, so `Close` guarantees no further posts, ever. A
stop that only closes a channel lets one last tick land after teardown,
which is precisely the kind of lifetime bug that flakes in CI and
nowhere else. That is one line of difference and it was written out by
hand in seven controls, so it now lives once, in `startable.go`:
`gooey.Every(post, d, fn)` for a ticker and `gooey.Delays` for any
number of one-shots that stop together. `Timer`, `Spinner` and
`ProgressBar` return `Every`; `Tooltip` and `ToastHost` return
`Delays.Start`. A `Startable` rolling its own done/stopped pair is now a
claim that neither shape fits, and nothing will catch it if the claim is
wrong. Hot reload leans on the whole
contract: `App.attach` closes the outgoing Composer before the new one
starts, so a replaced tree's timers cannot keep ticking against a
viewmodel nobody is showing.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-05 | [Popups, then toasts, then adornments, by rank](../specs/2026-09-05-overlay-ranks.md) | Built | [Changed later](../specs/2026-09-09-ranked-hit-testing.md). |
| 2026-09-05 | [Both ways to paint ask one function what is on top](../specs/2026-09-05-one-shot-overlay-order.md) | Built |  |
| 2026-08-30 | [What floats paints in a layer above the page, wherever it is declared](../specs/2026-08-30-overlay-layer.md) | Built | [Changed later](../specs/2026-09-05-overlay-ranks.md). [Changed later](../specs/2026-09-09-ranked-hit-testing.md). |
| 2026-08-23 | [A tree that contains itself costs one frame and a report, never the process](../specs/2026-08-23-layout-cycle-bounds.md) | Built |  |
| 2026-08-23 | [Frozen answers with a set of what still acts](../specs/2026-08-23-frozen-allow-sets.md) | Built | [Changed later](../specs/2026-09-05-frozen-allow-error.md). |
| 2026-08-14 | [The Composer watches Frozen, so a subtree stops acting in the frame that freezes it](../specs/2026-08-14-frozen-observed.md) | Built | [Changed later](../specs/2026-08-23-frozen-allow-sets.md). |
| 2026-08-10 | [A container's background repaints what lies on it, in z-order](../specs/2026-08-10-container-backgrounds.md) | Built |  |
| 2026-08-10 | [A bound Visibility gets an observer in the Composer, so layout still reads nothing](../specs/2026-08-10-bindable-visibility.md) | Built |  |

<!-- /arch:records -->
