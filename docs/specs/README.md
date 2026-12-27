# Design records

A record says what was decided, and why, on its date. It is not kept up to
date after that. How things are now is in [the architecture](../architecture.md),
and this page says what became of each record: here, and not in the record
itself, whose own words about its status are from its day.

Newest first in each group, and the ADR last. "Changed later" leads to a
record that replaced a part of this one.

| Status | Means |
|---|---|
| Built | It is in the code |
| Partly built | Some of it is. The last column says what is not |
| Not built | It is an idea that was thought through |
| Turned down | The question was asked, and the answer was no |
| Kept | There is nothing to build: a way of working, or a measurement |

<!-- arch:records -->

### Rendering

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-24 | [Cutting text between whole characters is one place's job](2026-12-24-cluster-windowing.md) | Built |  |
| 2026-09-09 | [An encoder says that it has no transparency, and the drawing is then another one](2026-09-09-alpha-less-encoders.md) | Built |  |
| 2026-08-27 | [A column of the buffer is a column of the terminal](2026-08-27-display-width.md) | Built | [Changed later](2026-12-24-cluster-windowing.md). |
| 2026-08-25 | [A component cannot paint outside its own rectangle](2026-08-25-clipping.md) | Built |  |
| 2026-08-10 | [The flush sends the cells that differ, and the Composer owns each picture's place](2026-08-10-rendering-2.md) | Built |  |

### Components, layout and the Composer

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-05 | [Popups, then toasts, then adornments, by rank](2026-09-05-overlay-ranks.md) | Built | [Changed later](2026-09-09-ranked-hit-testing.md). |
| 2026-09-05 | [Both ways to paint ask one function what is on top](2026-09-05-one-shot-overlay-order.md) | Built |  |
| 2026-08-30 | [What floats paints in a layer above the page, wherever it is declared](2026-08-30-overlay-layer.md) | Built | [Changed later](2026-09-05-overlay-ranks.md). [Changed later](2026-09-09-ranked-hit-testing.md). |
| 2026-08-23 | [A tree that contains itself costs one frame and a report, never the process](2026-08-23-layout-cycle-bounds.md) | Built |  |
| 2026-08-23 | [Frozen answers with a set of what still acts](2026-08-23-frozen-allow-sets.md) | Built | [Changed later](2026-09-05-frozen-allow-error.md). |
| 2026-08-14 | [The Composer watches Frozen, so a subtree stops acting in the frame that freezes it](2026-08-14-frozen-observed.md) | Built | [Changed later](2026-08-23-frozen-allow-sets.md). |
| 2026-08-10 | [A container's background repaints what lies on it, in z-order](2026-08-10-container-backgrounds.md) | Built |  |
| 2026-08-10 | [A bound Visibility gets an observer in the Composer, so layout still reads nothing](2026-08-10-bindable-visibility.md) | Built |  |

### Terminal and input

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-09 | [The click finds what paints last](2026-09-09-ranked-hit-testing.md) | Built |  |
| 2026-09-01 | [Typed keys that look like the start of a paste wait for a moment, and no longer](2026-09-01-paste-marker-grace.md) | Built |  |
| 2026-08-23 | [A paste is one event, and the clipboard is only written](2026-08-23-clipboard-and-bracketed-paste.md) | Built |  |
| 2026-08-10 | [Never call Fd() on the terminal, or a waiting read cannot be ended](2026-08-10-tty-read-lifecycle.md) | Built |  |
| 2026-08-10 | [Capture, tunnelling and CanExecute are one design](2026-08-10-input-2.md) | Built | [Changed later](2026-08-23-clipboard-and-bracketed-paste.md). |

### The runtime

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-10 | [App owns the loop and the terminal, and a signal is an event of the loop](2026-08-10-runtime-signals.md) | Built |  |
| 2026-08-10 | [A service that the UI needs starts before it and ends after it](2026-08-10-companions.md) | Built |  |

### The built-in components

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-21 | [A toast can be a small piece of markup with its own commands](2026-12-21-actionable-toasts.md) | Built |  |
| 2026-09-05 | [A menu item has a picture where the terminal draws one, and a character elsewhere](2026-09-05-menu-item-icons.md) | Built |  |
| 2026-09-05 | [A bound Allow that cannot be read allows nothing, and can report why](2026-09-05-frozen-allow-error.md) | Built |  |
| 2026-08-23 | [The scroll arithmetic is shared, and each pane owns its window](2026-08-23-scrolling.md) | Built |  |
| 2026-08-23 | [An adornment may follow the pointer in place of a component](2026-08-23-free-adornments.md) | Built |  |
| 2026-08-23 | [What counts as a change of a file is decided once](2026-08-23-filewatcher.md) | Built |  |
| 2026-08-11 | [Typing in a list moves to the first match. It is a behavior that a page attaches](2026-08-11-type-ahead-search.md) | Built |  |
| 2026-08-10 | [MenuBar and toasts, and how they take the keys and the pointer](2026-08-10-toolkit-wave2.md) | Built | [Changed later](2026-08-30-overlay-layer.md). [Changed later](2026-09-05-overlay-ranks.md). |
| 2026-08-10 | [The first six toolkit components, as built](2026-08-10-toolkit-wave1.md) | Built |  |
| 2026-08-10 | [Tabs builds every page and shows one](2026-08-10-tabs.md) | Built |  |
| 2026-08-10 | [One primitive places, opens and dismisses what floats](2026-08-10-popup.md) | Built |  |
| 2026-08-10 | [ItemsView makes a component per visible row from a template, and keeps the ones that stay](2026-08-10-datatemplates.md) | Built |  |
| 2026-08-10 | [ColorPicker draws real gradients where the terminal has a pixel protocol](2026-08-10-colorpicker-pixel.md) | Built |  |
| 2026-08-10 | [Decoration of a component is a layer that anchors to it, and Tooltip is its first user](2026-08-10-adornments.md) | Built | [Changed later](2026-08-30-overlay-layer.md). [Changed later](2026-09-05-overlay-ranks.md). |

### Markup

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-05 | [An element that only its parent reads is declared, and refuses what it would ignore](2026-09-05-pseudo-elements.md) | Built |  |
| 2026-08-23 | [A container declares the placement attributes that it gives its children](2026-08-23-layout-grants.md) | Built |  |
| 2026-08-23 | [An element names its icon, and who draws it brings the picture](2026-08-23-element-icons.md) | Built |  |
| 2026-08-15 | [An app's own component binds with the same helpers as a built-in one](2026-08-15-third-party-binding-surface.md) | Built |  |
| 2026-08-11 | [The element table is the catalog, an unknown attribute is an error, and the designer reads the same table](2026-08-11-component-catalog-and-wysiwyg-builder.md) | Built |  |
| 2026-08-10 | [Resources belong to the subtree that declares them, and a style is a set of setters](2026-08-10-styles-and-resources.md) | Partly built | Not built: selectors and the :focus and :hover states ([#57](https://github.com/WonderForgeLabs/gooey/issues/57)), the demos' move to styles ([#58](https://github.com/WonderForgeLabs/gooey/issues/58)). |
| 2026-08-10 | [A property declared in markup is an ordinary one, with a type and a default](2026-08-10-markup-declared-properties.md) | Built |  |
| 2026-08-10 | [A page may declare a process that it needs, and a host can refuse that](2026-08-10-markup-companions.md) | Built |  |

### Handlers and packs

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-12 | [A function in a binding is a computed property, and reading is a grant of its own](2026-08-12-value-namespaces.md) | Built |  |
| 2026-08-10 | [An activity pack is a thin wrapper of Temporal's own messages, and knows nothing of gooey](2026-08-10-temporal-visibility-stdlib.md) | Built |  |
| 2026-08-10 | [An xmlns names a provider, and an event can call it with no code in the app](2026-08-10-remote-handlers-design.md) | Built | [Changed later](2026-08-10-pipeline-grammar-v2.md). |
| 2026-08-10 | [Errors, progress, several targets and retry, as stages after a handler's call](2026-08-10-pipeline-grammar-v2.md) | Not built | Not built: all of it ([#38](https://github.com/WonderForgeLabs/gooey/issues/38)). |
| 2026-08-10 | [Importing gooey never brings an SDK, and registering a pack is the grant](2026-08-10-pack-distribution.md) | Built |  |
| 2026-08-10 | [The root that the host gives is all that a page can read, and writing is a grant of its own](2026-08-10-fs-pack.md) | Built |  |
| 2026-08-10 | [A page runs only commands that the host listed, and never through a shell](2026-08-10-exec-pack.md) | Built |  |
| 2026-08-10 | [Panels served by Temporal activities, with no workflow and the state in the client](2026-08-10-activity-islands.md) | Not built | Not built: all of it ([#107](https://github.com/WonderForgeLabs/gooey/issues/107)). |

### The control plane

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-23 | [A server reports its sessions or its end. A stateless one has no clients to count](2026-08-23-control-plane-connection-state.md) | Built |  |
| 2026-08-14 | [A server carries a grant, and a guest reaches one subtree and one set of names](2026-08-14-island-grants.md) | Built |  |
| 2026-08-10 | [An agent reads the tree, sends input and patches markup, over local HTTP, when the app opts in](2026-08-10-mcp-server.md) | Built |  |
| 2026-08-10 | [The contract comes first, and only grows. gRPC and MCP are two doors to one service](2026-08-10-grpc-contract.md) | Built |  |

### Served pages

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-25 | [The same page with the engine inside the browser](2026-12-25-serve-in-the-page.md) | Built |  |
| 2026-12-24 | [A browser draws the page with its own controls, over plain HTTP](2026-12-24-serve-web-client.md) | Built |  |
| 2026-12-24 | [A node also says how the thing that it shows is doing](2026-12-24-role-set-v2.md) | Built |  |
| 2026-12-19 | [The client opens a page by its id and sends acts. It never sends markup or values](2026-12-19-serve-contract.md) | Built |  |
| 2026-12-19 | [A served page uses a fixed set of roles, and markup that needs more is refused](2026-12-19-role-set-v1.md) | Built | [Changed later](2026-12-24-role-set-v2.md). |

### Forms, settings and formatting

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-12 | [A setting is an ordinary property, and the host owns where it is kept](2026-08-12-settings-store.md) | Built |  |
| 2026-08-10 | [A validator is a computed property, so the graph is what notifies](2026-08-10-validation-core.md) | Built |  |
| 2026-08-10 | [A formatter is a computed property, so formatted text repaints itself](2026-08-10-format-constructors.md) | Built |  |

### Images and drawing

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-10 | [Formats register by their first bytes, and SVG is a module of its own](2026-08-10-image-formats.md) | Built |  |

### WebAssembly packs

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-24 | [What fills a pack, measured. Nothing was changed for it](2026-12-24-pack-sizes.md) | Kept |  |
| 2026-12-24 | [A pack reaches nothing until the person who starts the host allows it](2026-12-24-gooey-pack-grants.md) | Built |  |
| 2026-12-24 | [A function starts on a request and stays warm](2026-12-24-functions-runtime.md) | Partly built | Not built: all but the first step, which runs on one machine ([#785](https://github.com/WonderForgeLabs/gooey/issues/785)). |
| 2026-12-21 | [The document is the app, and it names the packs that it needs](2026-12-21-packages-and-wasm-functions.md) | Partly built | Not built: discovery, signatures, and calls to other places ([#637](https://github.com/WonderForgeLabs/gooey/issues/637)). [Changed later](2026-12-21-gooey-packs-wasm.md). [Changed later](2026-12-24-gooey-pack-grants.md). |
| 2026-12-21 | [The contract between a page, its packs and the host](2026-12-21-gooey-packs-wasm.md) | Built | [Changed later](2026-12-24-gooey-pack-grants.md). |
| 2026-12-21 | [The steps to the first packs, str and sets](../plans/2026-12-21-gooey-packs-wasm.md) | Built |  |

### The host program and its engines

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-22 | [A page can name a pack on a server, and its digest is what vouches for it](2026-12-22-gooey-pack-registry.md) | Built |  |
| 2026-12-22 | [The steps to packs from a registry](../plans/2026-12-22-gooey-pack-registry.md) | Built |  |
| 2026-12-21 | [The same page in a desktop window, and the picker between the two](2026-12-21-gooey-web-engine.md) | Built |  |
| 2026-12-21 | [One program opens a .gooey file and runs it](2026-12-21-gooey-runner-design.md) | Partly built | Not built: a page served to a client far away, and the .NET MAUI window. [Changed later](2026-12-21-gooey-web-engine.md). |
| 2026-12-21 | [The steps to a page in a desktop window](../plans/2026-12-21-gooey-web-engine.md) | Built |  |
| 2026-12-21 | [The steps to `gooey app.gooey`](../plans/2026-12-21-gooey-runner-m1.md) | Built |  |
| ADR-001 | [Code from outside runs as WebAssembly, under a Rust host that keeps every rule](../ADR/001-wasm-core-and-rust-host.md) | Partly built | Not built: signatures, a policy for each call, sending a call elsewhere ([#637](https://github.com/WonderForgeLabs/gooey/issues/637)). |

### Apps and demos

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-15 | [What a click selects is worked out from the tree, and a grid is asked where its cells are](2026-08-15-designer-selection-and-drag.md) | Built |  |
| 2026-08-11 | [The designer shows a live page that does not act, and edits it by pointing](2026-08-11-design-surface.md) | Partly built | Not built: what is open is in its own list. [Changed later](2026-08-15-designer-selection-and-drag.md). [Changed later](2026-08-14-frozen-observed.md). |
| 2026-08-10 | [The feed reader, and the UserControl that it needed](2026-08-10-reader-design.md) | Built |  |
| 2026-08-10 | [The demo browser can open the demos of another branch or worktree](2026-08-10-browser-branches.md) | Built | [Changed later](2026-08-30-overlay-layer.md). |

### How the repository is built

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-05 | [A rule that changed is swept from every text, and a test keeps it out](2026-09-05-zorder-doc-sweep.md) | Built |  |
| 2026-08-15 | [Showcase programs live in apps, and this is where an old path is looked up](2026-08-15-apps-rename.md) | Built |  |
| 2026-08-10 | [New demos and components go through a scripted interview, build and review](2026-08-10-workflow-driven-development.md) | Kept |  |
| 2026-08-10 | [Should the root package move behind aliases? No: accept it as it is](2026-08-10-root-package-facade.md) | Turned down |  |
| 2026-08-10 | [They are components and not widgets, and they live in a package that the core never imports](2026-08-10-package-reorg.md) | Built |  |

<!-- /arch:records -->

## Adding one

Put the file here, with its date in front, and a line in `Records`
(`internal/arch/records.go`). A test fails while a record has none. When what
it describes is built, change its status there. Then write this page again:

```sh
go test ./internal/arch -update
```
