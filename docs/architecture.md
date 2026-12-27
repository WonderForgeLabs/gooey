# Architecture

gooey is a framework for terminal apps, in the shape of XAML: a page is a tree
of components, its attributes are bound to properties, and a change repaints
only what read it. The same page can also be drawn by a browser, by a desktop
window, or worked by an agent.

These pages say how the code works today, and which rules hold it together.
Each names the real types and functions, and says where the implementation
stops. For a first app, start with [getting started](getting-started.md). For
the syntax of a page, see the [markup reference](markup-reference.md).

## In one paragraph

Components are persistent objects in a retained
tree. Every visual property on them is a `*prop.Property[T]` in a lazy
dirty-tracking graph. The `Composer` gives each component its own paint
node in that same graph, so a property change dirties exactly the
components that read it during their last paint. A frame is layout
(unconditional, cheap) plus repaint (dirty nodes only) into a persistent
cell buffer, flushed as ANSI. Input is a single ordered event stream
routed through the tree by focus (keys) or hit-testing (mouse). Markup
builds the same tree from XML, binding attributes to property handles.
`App` owns the run loop — terminal lifetime, signals, dispatcher,
companions — and `control` exposes the running app to out-of-process
clients through one settle-barriered door.

## From outside

<!-- c4:nav -->
**C4 level 1, system context**: Architecture
<!-- /c4:nav -->

```mermaid
%% c4: context
flowchart TB
  author(["Developer<br/>[Person]<br/>Writes pages, and Go or a pack where a page needs one"]):::person
  user(["User<br/>[Person]<br/>Works an app in a terminal, a window or a browser"]):::person
  agent["AI agent, tool or test<br/>[Software System]<br/>Looks at a running app and works it"]:::external

  gooey["gooey<br/>[Software System]<br/>Turns a page into a running app, and draws it"]:::system

  services["Services that a page calls<br/>[Software System]<br/>HTTP, Temporal, commands"]:::external
  registry["Pack registry<br/>[Software System]<br/>Holds packs, by their digest"]:::external

  author -->|"Writes .gooey files for"| gooey
  user -->|"Presses, types and points at"| gooey
  agent -->|"Reads and works an app through [gRPC, MCP]"| gooey
  gooey -->|"Calls, where the app or a grant allows it"| services
  gooey -->|"Fetches packs from [OCI]"| registry

  click gooey "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/containers.md"
  click author "https://github.com/WonderForgeLabs/gooey/blob/main/docs/getting-started.md"
  click user "https://github.com/WonderForgeLabs/gooey/blob/main/docs/demos.md"
  click services "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/handlers.md"
  click registry "https://github.com/WonderForgeLabs/gooey/blob/main/docs/wasm.md"
  classDef person fill:#08427b,stroke:#052e56,color:#ffffff
  classDef system fill:#1168bd,stroke:#0b4884,color:#ffffff
  classDef external fill:#6b7280,stroke:#4b5563,color:#ffffff
```

<!-- c4:links -->
Click an underlined box, or open it here: [gooey](architecture/containers.md) · [Developer](getting-started.md) · [User](demos.md) · [Services that a page calls](architecture/handlers.md) · [Pack registry](wasm.md)
<!-- /c4:links -->

This is the first of four levels ([C4](https://c4model.com)). A click on a box
opens the next one down, and a line above each diagram leads back up:
[what runs](architecture/containers.md), then
[the parts inside a program](architecture/framework.md), then a part's own page,
which leads to the source.

## The pages

<!-- arch:pages -->

| Page | What it covers |
|---|---|
| [Properties](architecture/properties.md) | Values that know who read them |
| [Rendering](architecture/rendering.md) | From a frame to bytes: cells, pictures, and what is sent |
| [Components, layout and the Composer](architecture/composition.md) | What a component is, how the tree is laid out, and how a frame repaints only what changed |
| [Terminal and input](architecture/input.md) | Keys, mouse and paste, from the terminal to the component that acts |
| [The runtime](architecture/runtime.md) | The loop that runs an app, signals, and the services beside it |
| [The built-in components](architecture/components.md) | What ships, and what they share |
| [Markup](architecture/markup.md) | From a .gooey file to a tree of bound components |
| [Handlers and packs](architecture/handlers.md) | What a page can do beyond its app's own code, and who allows it |
| [The control plane](architecture/control.md) | How an agent or a tool works a running app |
| [Served pages](architecture/serving.md) | The same page, drawn by a browser or a phone |
| [Forms, settings and formatting](architecture/forms.md) | Validation, stored settings, and values as text |
| [Images and drawing](architecture/imaging.md) | Image files, SVG, and 2D drawing |
| [WebAssembly packs](wasm.md) | Code from outside, how a page calls it, and who allows what |
| [The host program and its engines](architecture/hosts.md) | `gooey page.gooey`, in a terminal or a window, and the programs around it |
| [Apps and demos](architecture/programs.md) | The designer and the showcase apps, and what each proves |
| [How the repository is built](architecture/building.md) | Modules, checks and releases |

<!-- /arch:pages -->

Two more pages hold for all of them:

- [The map](architecture/map.md): the layers, and what each part may import.
- [The rules](architecture/rules.md): what the code may count on, the test
  that keeps each rule, and every exception.

Both are written from tables in `internal/arch`, which tests compare with the
code. So are the box at the top of a page, which says what its parts may
import and who may import them, tests aside, and its list of design records,
where it has any. All the records, with what became of each, are in
[docs/specs](specs/README.md).

The most important arrow on the map: **`components` imports the root, and the
root never imports `components`.** That is what makes the component set
replaceable: an app can write its own `Component` implementations against the
same contracts and owe nothing to the built-ins. The root package's own tests
use throwaway fakes for exactly this reason. The tests that need real
components (damage counts, layout, input routing) live in `components/` and
exercise the root machinery through them.

## Designed, not built

The rest of packs as WASM components — epic
[#633](https://github.com/WonderForgeLabs/gooey/issues/633). The packs
themselves ship: a page declares them in `<Gooey.Packages>`, the Rust
host runs them, and its OPA policy decides what each may reach. How that
fits together, and what of it is still an idea, is [wasm.md](wasm.md).

`gooey gen` — compiling markup to Go at build time, with a typed
per-control surface for compile-checked instantiation. `<x:Property>`
declarations are its input: a declaration block is both a typed surface
and a per-control wire schema — the control plane now reads it the
second way; the code-generation reading is the one that remains. Epic
[#59](https://github.com/WonderForgeLabs/gooey/issues/59) breaks it into
codegen, typed surfaces, wire schemas and the CLI.

`Name`-keyed state adoption across hot reloads, so a declared default's
per-instance source survives a rebuild — epic
[#50](https://github.com/WonderForgeLabs/gooey/issues/50).

The rest of styles — epic
[#54](https://github.com/WonderForgeLabs/gooey/issues/54). Keyed
`<Style>`/`<Setter>` declarations ship ([markup](architecture/markup.md#scoped-resources-and-styles)); implicit
`TargetType` matching and the `<Style.State>` sections that would cover
`:focus` and `:hover`
([#57](https://github.com/WonderForgeLabs/gooey/issues/57)) do not, and
the loader refuses both as "not implemented yet".

This list used to be longer. The remote-handler design
([specs/2026-08-10-remote-handlers-design.md](specs/2026-08-10-remote-handlers-design.md))
shipped as [the handler namespaces](architecture/handlers.md); the
control plane it gestured at shipped as `control/` and its two
transports — and neither changed the foundations. The
declared-properties design works *because* every property is already a
graph node ("the graph is the callback system"); the handler design
works *because* bindings are already handles, not values; the settle
barrier works *because* a frame already sits between two drains. That is
the architecture doing its job.

Back to the [README](../README.md) for the short version, or on to
[demos.md](demos.md) to see all of this moving.
