# Apps and demos

The programs in this repository are where the framework is tried out. A
component starts in one of them and moves to `components` when its shape
has settled. An app uses only what any other user of gooey can use, so what
it can't do is a gap in the framework, and is filed as one.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **programs** | Programs | `apps/...`, `cmd/...`, `docs/learn/examples/...`, `tools`, `grpc/cmd/...`, `handlers/temporal/cmd/...`, `handlers/temporal/internal/...`, `handlers/temporal/workers/...`, `hosts/player/samples/...`, `hosts/registry/cmd/...`, `mcp/cmd/...`, `paint/cmd/...`, `serve/browser/sample`, `clients/android/...` | everything |  |

<!-- /arch:card -->

```mermaid
flowchart LR
  demo["a demo or an app<br/>writes its own component"] -->|a second user needs it| components["components"]
  demo -->|it can't be done| gap["an issue on the framework"]
  gap --> core["core, markup, control"]
  components --> all["every program"]
  core --> all
  browser["cmd/browser"] -->|finds and runs| all
```

## The programs

Each line is the first sentence of the program's own comment.

<!-- arch:programs -->

**`apps`**, each a module of its own, but for `intro`

| Program | What it says of itself |
|---|---|
| `apps/dynamic-activities` | A gooey app whose buttons run Python that did not exist when the app started. |
| `apps/gitui` | A lazygit-lite built entirely on the exec pack — three panes over a real git repository, and not one git invocation in Go code. |
| `apps/intro` | Gooey, from nothing. |
| `apps/introdeck` | The gooey introduction, presented by gooey. |
| `apps/introtarget` | The empty app from beat 3.2, with the door open. |
| `apps/kanban` | A real Kanban board — Todo, Doing, Done — built on components.ItemsView, driven live over MCP. |
| `apps/scene` | A demo, in the demoscene sense. |
| `apps/soundboard` | Eight channels, a sixteen-step sequencer, and one stereo stream out. |
| `apps/store` | Three parties, one screen. |
| `apps/synth` | A polyphonic synthesiser with a visualiser, in a terminal. |
| `apps/wysiwyg` | A terminal UI builder that edits gooey markup, driven entirely by the component catalog. |

**`cmd`**, in the root module, so with no heavy dependency

| Program | What it says of itself |
|---|---|
| `cmd/browser` | The launcher for everything runnable in this repo. |
| `cmd/cards` | The "just XAML" UserControl demo. |
| `cmd/colors` | The visual chapter: absolute layout, capability-adaptive color, and a component whose experience changes with the terminal. |
| `cmd/finder` | The interactive demo: an fzf-style fuzzy file finder. |
| `cmd/logview` | A non-contrived dependency-property demo: a streaming log viewer with pause, in the lnav/k9s mold. |
| `cmd/markuplog` | Logview authored in markup: the UI loads from logview.gooey, bindings resolve against the same property-graph viewmodel, and the file is hot-reloaded — edit it while the app runs and the tree rebuilds in place with all state (log buffer, pause, filter) intact, because the viewmodel properties are the durable thing and the tree is disposable. |
| `cmd/pixels` | The pixel-plane demo: an image in a retained, damage-tracked tree, drawn through whichever graphics protocol the terminal speaks. |
| `cmd/prefs` | The three settings the browser wants — last source, keep-recording, auto-restart — persisted through gooey's settings store and bound straight into markup. |
| `cmd/probe` | Probe reports which rendering modes this terminal supports. |
| `cmd/props` | Props shows the dependency-property graph driving the retained tree: the whole scene is one computed property, so frames render only when something the UI actually read has changed. |
| `cmd/reader` | The first multi-UserControl gooey app: a three-pane RSS/Atom reader. |
| `cmd/state` | Click a button, get the app serialized as JSON into a text box. |
| `cmd/sysmon` | A live system monitor over real /proc data — the "better than logs" component-model demo. |
| `cmd/toolkit` | The whole component kit on one page — every shipped component alive at once, organized by a &lt;Tabs> because thirty components on one flat page is a wall, not a demo. |
| `cmd/typeahead` | Typeahead puts &lt;TypeAhead> — Windows Explorer's type-ahead find — on a list whose rows are PICTURES, to find out what Explorer semantics feel like when a row's identity is art rather than a line of text. |

**`grpc/cmd`**, over gRPC, and in a browser

| Program | What it says of itself |
|---|---|
| `grpc/cmd/grpcdemo` | A small gooey app that is also a gRPC control-plane server — and its own client. |
| `grpc/cmd/webdemo` | Webdemo serves two gooey pages to an ordinary browser: a status board that changes by itself, and an order form. |

**`mcp/cmd`**, over MCP

| Program | What it says of itself |
|---|---|
| `mcp/cmd/server` | A small gooey app that is also an MCP server. |

**`handlers/temporal/cmd`**, with a Temporal server

| Program | What it says of itself |
|---|---|
| `handlers/temporal/cmd/temporaldemo` | The handler-namespace demo: two buttons whose behavior is declared entirely in markup. |
| `handlers/temporal/cmd/temporalops` | The Temporal ops dashboard: live visibility data in a gooey TUI, with every Temporal call declared in markup. |
| `handlers/temporal/cmd/wizardui` | A terminal that has no application in it. |

**`paint/cmd`**, with 2D drawing

| Program | What it says of itself |
|---|---|
| `paint/cmd/plates` | Plates draws with paint/ from markup: three pages of plates whose pens, brushes and geometry are all attributes in a .gooey file, and a Go program that supplies nothing but a viewmodel and the registration. |

<!-- /arch:programs -->

The finished code of each tutorial is in `docs/learn/examples`. `cmd/browser`
finds and starts most of these: `go run ./cmd/browser`. What each demo shows
and its keys are in the [demo catalog](../demos.md).

- **In `cmd`**, a demo is part of the root module, so it can't bring a
  dependency with it, and it builds for WASI.
- **In `apps`**, each has its own `go.mod` and brings what it likes, except
  `intro`, which needs nothing. CI vets the modules and does not run their
  tests.

## The designer

`apps/wysiwyg` is the largest user of gooey and the one that leads to most
changes in it. It edits a `.gooey` page by showing it.

```mermaid
flowchart LR
  text["the document's text"] --> model["the document model"]
  model -->|rebuild, after each edit| preview["the preview:<br/>the page, live but frozen"]
  model --> panes["toolbox, outline, properties"]
  catalog["markup's catalog"] --> panes
  preview -->|a click selects an element| model
  panes -->|an edit| model
  model -->|one step for each rebuild| undo["undo"]
  other["another running app"] <-->|"-attach, over gRPC"| preview
  agent["an agent"] -->|"-serve, -mcp"| shell["the designer's own page"]
```

- **It has no table of elements.** The toolbox and the properties come from
  `Context.Catalog()` and `AttrsFor`. An attribute added to `markup` appears
  in the designer.
- **The preview is the real page.** It is built by the same loader and held
  still by `Frozen`, so it paints and does not act. `d` lets it act.
- **Every edit ends in one `rebuild`.** Undo takes its steps there, so an
  edit written later can be undone without knowing that undo exists.
- **It works on itself.** It serves its own control plane, so its page can
  be patched while it runs, and with `-attach` it shows and edits another
  app's page over gRPC.
- **The dock is not part of gooey.** `<DockHost>` and `<DockPane>` are
  registered by this app alone.

## The apps that prove a point

- **`gitui`** has no git command in its Go code. The page runs four commands
  that the app allowed ([Handlers and packs](handlers.md)).
- **`kanban`** and **`introtarget`** are worked by an agent over MCP while
  they run ([The control plane](control.md)).
- **`dynamic-activities`** runs Python that a tool wrote while the app was
  open. That is remote code execution on purpose, and its README says so.
- **`store`** keeps three parties apart: who wrote the app, who uses it, and
  who sells a part of it.
- **`soundboard`** and **`synth`** have a goroutine for audio that never
  touches a property. The page looks at it at its own pace
  ([The rules](rules.md)).

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-15 | [What a click selects is worked out from the tree, and a grid is asked where its cells are](../specs/2026-08-15-designer-selection-and-drag.md) | Built |  |
| 2026-08-11 | [The designer shows a live page that does not act, and edits it by pointing](../specs/2026-08-11-design-surface.md) | Partly built | Not built: what is open is in its own list. [Changed later](../specs/2026-08-15-designer-selection-and-drag.md). [Changed later](../specs/2026-08-14-frozen-observed.md). |
| 2026-08-10 | [The feed reader, and the UserControl that it needed](../specs/2026-08-10-reader-design.md) | Built |  |
| 2026-08-10 | [The demo browser can open the demos of another branch or worktree](../specs/2026-08-10-browser-branches.md) | Built | [Changed later](../specs/2026-08-30-overlay-layer.md). |

<!-- /arch:records -->
