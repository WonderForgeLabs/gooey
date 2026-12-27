# Markup

A `.gooey` file is XML. Package `markup` turns it into the same tree of
components that Go code would build, with each attribute bound to a property.
What each element and attribute means is in the
[markup reference](../markup-reference.md). This page is how it works.

<!-- arch:card -->

| Part | Layer | Folders | Imports | Imported by |
|---|---|---|---|---|
| **markup** | Markup | `markup`, `markup/internal/catalogen` | components, core, imaging, input, prop, render, validate | handlers, handlers/exec, handlers/temporal, paint/shapes, control, serve, grpc, mcp, hosts/player, programs |

<!-- /arch:card -->

```mermaid
flowchart LR
  file["app.gooey, from any fs.FS"] --> parse["parse: elements, attributes,<br/>and the page's namespaces"]
  parse --> build["build: look up each element,<br/>resolve each attribute"]
  context["Context: the page's values,<br/>commands, styles and controls"] --> build
  granted["namespaces that<br/>the host registered"] --> build
  build -->|anything wrong| error["an error, before<br/>anything is shown"]
  build --> tree["a tree of components<br/>that hold property handles"]
```

Nothing is looked up again after the build. A binding is a handle to the
property itself, so a change goes straight to the components that read it.

## How it resolves

The `markup` package is the XAML-analog authoring surface: XML elements
map to components, attributes to properties, `{{...}}` expressions
(Go-template spelling, but not Go templates) to bindings resolved
against a property registry. No reflection anywhere — resolution is
maps and type switches.

### Three loading tiers, one seam

`markup.Load` takes an `fs.FS`, and that seam is the whole deployment
story:

```go
// Load reads and builds a markup file from any fs.FS — os.DirFS in
// dev, embed.FS in release; the loader cannot tell the difference.
```

- **Dev**: `os.DirFS` behind `markup.Page`, a 300 ms polling watcher over
  the page and the files it includes — a placeholder for filesystem
  notifications ([#53](https://github.com/WonderForgeLabs/gooey/issues/53)).
  It reports only THAT something
  changed; `gooey.App` does the rebuild on the UI goroutine, because
  resolving bindings touches the property graph. Parse errors leave the
  current tree in place, so a bad edit never blanks the running app.
  A reload rebuilds the tree and the `Composer` with it — the same
  whole-tree swap seam as `App.Swap`, distinct from the *within*-a-live-
  composition structural changes `Dynamic` handles — while viewmodel
  properties live outside the tree and survive; that is why hot reload
  keeps your state. Focus does not: it is derived from the tree that was
  replaced ([#52](https://github.com/WonderForgeLabs/gooey/issues/52)).
- **Release**: `embed.FS`. The same call is a natural no-op — embed.FS
  reports constant zero ModTimes — so dev and release run identical
  code.
- **Future**: `gooey gen`, compiling markup to Go at build time. This
  tier is designed, not built; it appears as a consequence in the
  [x:Property spec](../specs/2026-08-10-markup-declared-properties.md)
  (declared property surfaces would give it a typed per-control API for
  compile-checked instantiation).

### The binding DSL and lvalue semantics

`Context` is the binding environment. `Values` is what `{{.Name}}` roots
resolve against; `Named` collects components by `Name="..."`, read back
via the generic `markup.Find[T]`; `Includes` is below. The whole field
set, and which half of it crosses a control boundary, is
`markup.boundaryPartition` (`markup/boundaryfields_test.go`) — a row per
field with its reason, checked against `Context` in both directions. So the
fields are not listed here: a list went stale once
([#314](https://github.com/WonderForgeLabs/gooey/issues/314)).

`bindText` turns mixed content like `count: {{.Count}}` into a
`prop.NewComputed[string]` that concatenates literal parts and property
reads. The crucial property is in its comment:

```go
// Resolution happens once at build time — handles, not values — so
// evaluation does no lookups; this is the "lvalue semantics" of the
// design.
```

`{{.Count}}` resolves at build time to the `*prop.Property[string]`
*handle* in `Values`; the computed closes over the handle and calls
`Get` on it at evaluation. So evaluation does zero map lookups, and —
because the computed's reads are recorded like any other — a bound
`Text` repaints exactly when the bound source changes. A binding is not
string interpolation over a snapshot; it is an edge in the graph.

Event attributes go through `Context.Command`, the two-halves split
described in [routed dispatch](input.md#routed-dispatch): `{{.Save}}` resolves a func out of
`Values` (works in markup-only controls, no code-behind), a bare name
resolves through `Handlers` (requires code-behind).

### Handler namespaces: behavior as a capability grant

The DSL has a third, prefixed form for event attributes — shipped, not
sketched:

```xml
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:net="gooey.dev/handlers/net">
  <Button Content="fetch" Click="{{net:Get .Url | into .Body}}"/>
</Gooey>
```

A prefixed expression produces a `gooey.Command` from a
*framework-provided* handler instead of a viewmodel func. Four handler
packs ship — `net` (HTTP GET), `fs` (rooted file access, read-only
unless the writable grant is registered), `temporal` (standalone
activities), and `exec` (allowlisted local commands, conventional
prefix `sys:`) — plus the workflow namespace (conventional prefix
`wf:`) that signals exactly one Temporal workflow, which is what lets a
workflow serve its own approval UI. The heavy packs are nested modules,
so the root module stays free of their SDKs. The design holds three lines:
**registration is the capability grant**
(`markup.RegisterHandlers(URI, provider)` — a document reaches exactly
the capabilities its host registered and can never widen its own grant,
which is what makes served, untrusted markup safe to run); arguments
keep lvalue semantics (`.Url` is a handle read at invoke time, not at
load); and results return through the optional `| into` stage,
delivered onto the UI goroutine via the context's `Dispatcher`
(`markup.Target.Deliver` — delivering to an absent target is a no-op)
because properties are goroutine-confined. Calls end in any order, and a
target keeps the answer to the one that was started last
(`markup.Target.ForCall` numbers them). `| into` is the only stage
that ships; `| err`, `| progress`, multiple targets and bounded
retry/timeout are designed in the v2 grammar and tracked as epic
[#38](https://github.com/WonderForgeLabs/gooey/issues/38). Grammar and
provider tables:
[markup-reference.md](../markup-reference.md#handler-namespaces); the pack
taxonomy and grant doctrine:
[specs/2026-08-10-pack-distribution.md](../specs/2026-08-10-pack-distribution.md);
the original design record, now history rather than plan:
[specs/2026-08-10-remote-handlers-design.md](../specs/2026-08-10-remote-handlers-design.md).

### Value namespaces: the pull half of the same mechanism

A handler namespace answers "what happens when the user does this". It
is reachable only from an event attribute, and its result is *pushed*
into a property by `| into`. An ambient reading like the environment, or
a pure transform like uppercasing a name, is not an event — it **is**
the value of a binding, and wants to go where a binding goes:

```xml
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:env="gooey.dev/handlers/env"
       xmlns:str="gooey.dev/handlers/str">
  <Text>{{str:Upper .User}} @ {{env:Get `HOSTNAME`}}</Text>
</Gooey>
```

Same grammar, opposite direction. A `{{ns:Func …}}` expression in a
value position resolves at build time to a `*prop.Property[string]`
handle, exactly as `{{.Path}}` does, and composes with literals and
paths in the same interpolation. The damage guarantee comes for free:
the provider builds its handle with `prop.NewComputed`, so every
argument read runs *inside* an evaluation and is therefore a
subscription — `{{str:Upper .Name}}` repaints exactly the components
that display it, when and only when `.Name` changes. The registry is
separate on purpose: `markup.RegisterValues` grants a document the
capability to **read** a namespace, `markup.RegisterHandlers` the
capability to **write** one, so a namespace offering both is registered
twice and a host can grant either half. Three packs ship in-tree:
`handlers/env`, `handlers/str` and `handlers/sets` — the last one set
algebra over name sets, which is how a page composes `<Frozen Allow>`.
Decision record:
[specs/2026-08-12-value-namespaces.md](../specs/2026-08-12-value-namespaces.md).

### UserControl: context isolation and the attribute hand-off

`markup.UserControl(fsys, "storylist.gooey", setup)` wraps a markup file
plus a code-behind setup as a `Builder`, registered like any custom
component and instantiated as an element: `<StoryList
Stories="{{.Stories}}"/>`.

The contract is **context isolation**: `setup` returns the instance's
*own* `Context`, and bindings inside the control's markup resolve
against it — never against the page. Data crosses the boundary through
element attributes, resolved in the *parent* context via
`Context.BindingValue`, which returns the raw context value — typically
a `*prop.Property[T]` handle — that setup wires into its own context or
components. This is XAML's DataContext-plus-dependency-property hand-off,
done with explicit handles instead of an ambient inherited value.
Everything a page *registers* inherits from the parent context when the
child leaves it unset; what does not cross is `Values` — values arrive only
through the declared surface — and `Named`, which is scoped per instance
like `x:Name` inside a template. The partition is `markup.boundaryPartition`
(`markup/boundaryfields_test.go`), a row per field with its reason,
checked against `Context` in both directions.
"Unset" rather than "nil" because two of those fields are strings the
loader tests with `== ""`.

### Include: markup-only controls

`markup.Include` is the zero-code tier. If `Context.Includes` is set,
an unknown element resolves by convention: `<Card/>` with no registered
builder loads `card.gooey` from that FS. The instance's attributes
*become* the control's context — each resolves in the parent context
(binding → property handle, literal → string) and is exposed under its
attribute name:

```go
// So <Card Title="{{.Header}}" Sub="details"/> gives card.gooey a
// context where {{.Title}} is the parent's Header handle and {{.Sub}}
// is a literal.
```

Layout attributes (`Width`, `Margin`, `Grid.Row`, ...) still apply to
the instance itself and are not passed through. The result is a
component with a real property surface — implicit unless the control
declares it (below).

### Markup-declared dependency properties

A `.gooey` file declares its property surface with `<x:Property>` as
direct children of the root, under gooey's language-services namespace
(`xmlns:x="wonderforge.io/gooey/x"` — XAML 2009's `x:Property`, which
WPF specified and never shipped):

```xml
<x:Property Name="Title"   Type="string" Required="true"/>
<x:Property Name="Caption" Type="string" Default="no caption"/>
```

**Declared markup properties are ordinary dependency properties,
registered from markup — one property system throughout.** Each
declaration materializes the same artifact a code-behind wires by hand,
a `*prop.Property[T]`: a bound attribute passes the parent's handle
through, now type-checked; an absent one materializes a per-instance
source carrying the declared default; `Required` makes absence a load
error. This is the markup tier of registration, exactly as
`DependencyProperty.Register` is WPF's code tier.

Those three are the whole of what a *page* sees, and a fourth case is
not an instantiation site at all: a tool holding the control **file
itself** has no parent to take a handle from and no attribute to coerce,
so `markup.Declaration.AbsentValue` gives it the absent-optional answer
for every declaration — including a `Required` one, which previews as
the type's zero rather than as an error nobody can act on. That is what
the designer seeds a control's own names with, so `{{.Title}}` renders
in the editor instead of failing the build.

`Type="any"` is the boundary, and it is not a defect in `AbsentValue`:
the absent-optional answer for `any` is a `*prop.Property[any]`, and
every consumer one level down wants the concrete handle
(`<Text Style="{{.Tint}}">` needs a `render.Style` or a string), so a
defining document that uses the escape hatch does not build in the
designer. A `Declaration` does not know its consumer, so giving those a
preview would be a separate decision rather than a fix here;
`TestAnAnyDeclarationSeedsAHandleItsConsumersRefuse` pins the state of
play.

The mechanics that keep it inside the framework's constraints:

- **Types are a type-switch table** (`markup.propKinds`), one row per
  type, each row's closures carrying their own `T`. `any` is the escape
  hatch for app types with no markup literal. No reflection, as
  everywhere.
- **`Element.Space`** — the parser keeps each element name's resolved
  namespace URI, which is how a declaration is told apart from a
  component without reserving the name `Property`. It is a separate
  mechanism from the flat xmlns table of the handler namespaces, and the
  two answer different questions: **nothing resolves an element name
  through `ns`.** `parse` copies
  `Element.Space` straight from `encoding/xml`, which has already
  applied real subtree scoping, and `splitDeclarations` switches on it
  without consulting `ns` at all. `ctx.ns` answers a different
  question — which URI a prefix inside an attribute VALUE means, the
  `t:` of `Click="{{t:Fire}}"`; a prefix on an attribute NAME is never
  looked up there, because `parse` refuses it outright
  (`markup.namespacedAttrError`); the reserved `xmlns:` declarations are
  the other side of that rule rather than an exception to it, consumed by
  `parse`'s own `a.Name.Space == "xmlns"` arm ahead of the refusal, and
  they are what builds the table. That difference is the whole reason a
  rebound prefix behaves one way for an expression and another for an
  element; see [markup-reference.md](../markup-reference.md).
- **Declaring anything makes the control strict**: an undeclared
  attribute at an instantiation site is a load error, so a typo is
  caught rather than silently doing nothing. No declarations keeps the
  implicit pass-through, unchanged.
- **Merge with code-behind**: declarations resolve first into a
  pre-populated context (readable from setup via
  `Context.DeclaredProperties`), setup runs second and extends it, and a
  setup value colliding with a declared name is a load error — one
  source of truth, the same reason a property system rejects double
  registration.

Markup-declarable *attached* properties stay out (they would need a
dynamic per-element bag on `Base`), and a declared default materializes
a fresh source per instantiation, so hot reload resets it — the concrete
customer for `Name`-keyed state adoption. Reference:
[markup-reference.md](../markup-reference.md#declared-properties-xproperty);
decision record:
[specs/2026-08-10-markup-declared-properties.md](../specs/2026-08-10-markup-declared-properties.md);
shipped in [PR #84](https://github.com/WonderForgeLabs/gooey/pull/84)
(epic [#7](https://github.com/WonderForgeLabs/gooey/issues/7)).

### Scoped resources and styles

`<Gooey.Resources>` declares a palette in markup: `<Resource Key Type
Value>` entries and keyed `<Style>`s, each written as style attributes
or `<Setter Property Value|Resource>` children, lexically scoped to the
subtree that declares them. A resource reference is an lvalue like
every other binding — the key resolves once, at build, to a
`*prop.Property[T]`, read inside the style computed — so a `Set` on a
resource repaints exactly the components whose style depends on it.
Implicit `TargetType` matching and state sections are not built yet
([designed, not built](../architecture.md#designed-not-built)). Reference:
[markup-reference.md](../markup-reference.md#resources-a-palette-a-page-can-declare);
decision record:
[specs/2026-08-10-styles-and-resources.md](../specs/2026-08-10-styles-and-resources.md);
shipped in [PR #135](https://github.com/WonderForgeLabs/gooey/pull/135).

`cmd/reader` is the working proof of the whole markup layer: a
`Grid Rows="*,Auto"` shell in `reader.gooey` whose `Cols="26,1*"` grid
stacks the story list over the reader pane, three UserControls with
their own contexts, bindable focus-aware pane titles, and
`<KeyBinding>`s scoped by where they are declared. Its design record is
[specs/2026-08-10-reader-design.md](../specs/2026-08-10-reader-design.md),
and the running app is in [demos.md](../demos.md).

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-05 | [An element that only its parent reads is declared, and refuses what it would ignore](../specs/2026-09-05-pseudo-elements.md) | Built |  |
| 2026-08-23 | [A container declares the placement attributes that it gives its children](../specs/2026-08-23-layout-grants.md) | Built |  |
| 2026-08-23 | [An element names its icon, and who draws it brings the picture](../specs/2026-08-23-element-icons.md) | Built |  |
| 2026-08-15 | [An app's own component binds with the same helpers as a built-in one](../specs/2026-08-15-third-party-binding-surface.md) | Built |  |
| 2026-08-11 | [The element table is the catalog, an unknown attribute is an error, and the designer reads the same table](../specs/2026-08-11-component-catalog-and-wysiwyg-builder.md) | Built |  |
| 2026-08-10 | [Resources belong to the subtree that declares them, and a style is a set of setters](../specs/2026-08-10-styles-and-resources.md) | Partly built | Not built: selectors and the :focus and :hover states ([#57](https://github.com/WonderForgeLabs/gooey/issues/57)), the demos' move to styles ([#58](https://github.com/WonderForgeLabs/gooey/issues/58)). |
| 2026-08-10 | [A property declared in markup is an ordinary one, with a type and a default](../specs/2026-08-10-markup-declared-properties.md) | Built |  |
| 2026-08-10 | [A page may declare a process that it needs, and a host can refuse that](../specs/2026-08-10-markup-companions.md) | Built |  |

<!-- /arch:records -->
