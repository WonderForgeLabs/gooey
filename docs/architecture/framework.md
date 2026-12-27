# Inside a gooey program

The parts of the framework, in one process and mostly on one goroutine. Each
box opens the page that says how that part works.

<!-- c4:nav -->
**C4 level 3, components**: [Architecture](../architecture.md) › [What runs](containers.md) › Inside a gooey program
<!-- /c4:nav -->

```mermaid
%% c4: component
flowchart TB
  terminal["Terminal<br/>[Software System]"]:::external
  control["Control plane<br/>[Container: Go]"]:::container
  serving["Served pages<br/>[Container: Go, TypeScript]"]:::container

  subgraph program["A gooey program [Container: Go]"]
    markup["Markup<br/>[Component: package markup]<br/>A .gooey file becomes a tree"]:::component
    handlers["Handlers and packs<br/>[Component: handlers/...]<br/>What a page can do beyond its app"]:::component
    components["Built-in components<br/>[Component: package components]<br/>Text, buttons, lists, menus"]:::component
    imaging["Images and drawing<br/>[Component: imaging, paint]<br/>Files and shapes as pictures"]:::component
    forms["Forms, settings, formatting<br/>[Component: validate, settings, format]"]:::component
    runtime["Runtime<br/>[Component: gooey.App]<br/>The loop, signals, companions"]:::component
    input["Terminal and input<br/>[Component: term, input]<br/>Raw mode, and bytes as events"]:::component
    composition["Layout and the Composer<br/>[Component: package gooey]<br/>Measures, arranges, repaints"]:::component
    properties["Properties<br/>[Component: package prop]<br/>Values that know who read them"]:::component
    rendering["Rendering<br/>[Component: render, graphics]<br/>Cells and pictures as bytes"]:::component
  end

  terminal -->|"Keys, mouse and paste"| input
  input -->|"One event at a time"| runtime
  runtime -->|"Routes events, asks for frames"| composition
  composition -->|"Paints into"| rendering
  rendering -->|"Writes what changed"| terminal
  markup -->|"Builds"| components
  markup -->|"Asks for a command or a value"| handlers
  components -->|"Are laid out and painted by"| composition
  markup -->|"Loads picture files with"| imaging
  composition -->|"Repaints what read a change in"| properties
  handlers -->|"Deliver results to"| properties
  forms -->|"Compute from, and keep"| properties
  control -->|"Sees and works the tree of"| runtime
  serving -->|"Builds pages with"| markup

  click markup "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/markup.md"
  click handlers "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/handlers.md"
  click components "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/components.md"
  click imaging "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/imaging.md"
  click forms "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/forms.md"
  click runtime "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/runtime.md"
  click input "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/input.md"
  click composition "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/composition.md"
  click properties "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/properties.md"
  click rendering "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/rendering.md"
  click control "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/control.md"
  click serving "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/serving.md"
  class program boundary
  classDef external fill:#6b7280,stroke:#4b5563,color:#ffffff
  classDef container fill:#2f7bbf,stroke:#1f5a8f,color:#ffffff
  classDef component fill:#85bbf0,stroke:#4a8fd0,color:#000000
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [Markup](markup.md) · [Handlers and packs](handlers.md) · [Built-in components](components.md) · [Images and drawing](imaging.md) · [Forms, settings, formatting](forms.md) · [Runtime](runtime.md) · [Terminal and input](input.md) · [Layout and the Composer](composition.md) · [Properties](properties.md) · [Rendering](rendering.md) · [Control plane](control.md) · [Served pages](serving.md)
<!-- /c4:links -->

Two things hold the parts together. Every visual value is a
[property](properties.md), so a change finds what to repaint by itself, and
everything that touches one runs on the loop's goroutine
([the rules](rules.md) have both, with their tests).

The arrows say what a part does with another while an app runs. What a package
may *import* is on [the map](map.md), and the two differ: `markup` builds
components, and the core that lays them out never imports them.
