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

## The pages

<!-- arch:pages -->

| Page | What it covers |
|---|---|
| [Properties](architecture/properties.md) | Values that know who read them |
| [Rendering](architecture/rendering.md) | From a frame to bytes: cells, pictures, and what is sent |
| [Components, layout and the Composer](architecture/composition.md) | What a component is, how the tree is laid out, and how a frame repaints only what changed |
| [Terminal and input](architecture/input.md) | Keys, mouse and paste, from the terminal to the component that acts |
| [The runtime](architecture/runtime.md) | The loop that runs an app, signals, and the services beside it |
| The built-in components, to come ([#886](https://github.com/WonderForgeLabs/gooey/issues/886)) | What ships, and what they share |
| [Markup](architecture/markup.md) | From a .gooey file to a tree of bound components |
| Handlers and packs, to come ([#887](https://github.com/WonderForgeLabs/gooey/issues/887)) | What a page can do beyond its app's own code, and who allows it |
| [The control plane](architecture/control.md) | How an agent or a tool works a running app |
| Served pages, to come ([#888](https://github.com/WonderForgeLabs/gooey/issues/888)) | The same page, drawn by a browser or a phone |
| Forms, settings and formatting, to come ([#889](https://github.com/WonderForgeLabs/gooey/issues/889)) | Validation, stored settings, and values as text |
| Images and drawing, to come ([#889](https://github.com/WonderForgeLabs/gooey/issues/889)) | Image files, SVG, and 2D drawing |
| [WebAssembly packs and hosts](wasm.md) | Code from outside, and the programs that run a page with it |
| Apps and demos, to come ([#889](https://github.com/WonderForgeLabs/gooey/issues/889)) | The designer and the showcase apps, and what each proves |
| How the repository is built, to come ([#889](https://github.com/WonderForgeLabs/gooey/issues/889)) | Modules, checks and releases |

<!-- /arch:pages -->

Two more pages hold for all of them:

- [The map](architecture/map.md): the layers, and what each part may import.
- [The rules](architecture/rules.md): what the code may count on, the test
  that keeps each rule, and every exception.

Both are written from tables in `internal/arch`, which tests compare with the
code. So are the box at the top of each page and its list of design records.
All the records, with what became of each, are in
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
shipped as the handler namespaces above; the control plane it gestured
at shipped as `control/` and its two transports — and neither changed
the foundations. The declared-properties design works *because* every
property is already a graph node ("the graph is the callback system");
the handler design works *because* bindings are already handles, not
values; the settle barrier works *because* a frame already sits between
two drains. That is the architecture doing its job.

Back to the [README](../README.md) for the short version, or on to
[demos.md](demos.md) to see all of this moving.
