# The map: what may import what

gooey is built in layers. Each part of the tree has a place in one, and may
import only what this page says. `go test ./...` reads every Go file and
fails when one imports something else, and when a new package has no place
here.

<!-- arch:map -->
```mermaid
flowchart TB
  subgraph layer5["Edges"]
    contracts["contracts"]
    grpc["grpc"]
    grpc_web["grpc/web"]
    mcp["mcp"]
    serve_browser["serve/browser"]
    hosts_player["hosts/player"]
    hosts_packs["hosts/packs"]
    hosts_registry["hosts/registry"]
  end
  subgraph layer4["Services"]
    pack_logic["pack logic"]
    handlers["handlers"]
    handlers_exec["handlers/exec"]
    handlers_temporal["handlers/temporal"]
    packs_temporal__["packs/temporal-*"]
    imagefmt_svg["imagefmt/svg"]
    paint["paint"]
    paint_shapes["paint/shapes"]
    control["control"]
    serve["serve"]
  end
  subgraph layer3["Markup"]
    markup["markup"]
  end
  subgraph layer2["Components"]
    components["components"]
  end
  subgraph layer1["Core"]
    core["core"]
  end
  subgraph layer0["Foundations"]
    prop["prop"]
    input["input"]
    render["render"]
    graphics["graphics"]
    term["term"]
    imaging["imaging"]
    format["format"]
    validate["validate"]
    settings["settings"]
    host["host"]
    leak["leak"]
    viewport["viewport"]
  end
  graphics --> render
  term --> input
  term --> render
  format --> prop
  validate --> prop
  settings --> prop
  core --> graphics
  core --> prop
  core --> term
  core --> viewport
  components --> core
  components --> imaging
  markup --> components
  markup --> validate
  pack_logic -.-> core
  pack_logic -.-> render
  handlers --> markup
  handlers --> pack_logic
  handlers_exec --> markup
  handlers_exec --> pack_logic
  handlers_temporal --> markup
  imagefmt_svg --> imaging
  paint --> render
  paint_shapes --> markup
  paint_shapes --> paint
  control --> markup
  serve --> markup
  grpc --> contracts
  grpc --> control
  grpc --> serve
  grpc_web --> contracts
  mcp --> control
  serve_browser --> serve
  hosts_player --> control
  hosts_player --> handlers
  hosts_player --> host
  hosts_packs --> pack_logic
```
<!-- /arch:map -->

An arrow means "imports". An arrow that a longer way round already implies is
left out, so `markup` to `core` is not drawn: it goes through `components`.
The tables below have every one. A dashed arrow is one package's exception,
listed at the end.

## The rules

1. **Imports only go down, or stay in a layer.** So the core never knows its
   components, markup never knows a client is looking, and no part knows the
   wire that carries it.
2. **Every import is allowed by name.** A new one is a line in
   `internal/arch/map.go`, where a reviewer sees it. An allowance that
   nothing uses any more fails too.
3. **A dependency from outside the tree is allowed per part.** A heavy one,
   such as an SDK or a protocol stack, lives in a nested module, so nobody
   who uses the core compiles it
   ([record](../specs/2026-08-10-pack-distribution.md)). One that only the
   tests need is marked so, since it is in the module's `go.mod` all the same.
4. **Reaching the machine is named.** Only the parts in the last column, and
   the packages in the exceptions table below, open a socket, start a process
   or call JavaScript. The rest compute and draw. Their tests may do more.
5. **Nothing imports a program.** A test may reach up into other parts, since
   the core's own tests drive real components. Not even a test may import
   something with a `main`.

The map covers the Go code. The Rust host and the browser clients are not on
it.

## The parts

<!-- arch:parts -->

### Programs

Apps, commands, demos and examples. Nothing imports them.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **programs** | Everything with a main, and what only those share | `apps/...`, `cmd/...`, `docs/learn/examples/...`, `tools`, `grpc/cmd/...`, `handlers/temporal/cmd/...`, `handlers/temporal/internal/...`, `handlers/temporal/workers/...`, `hosts/player/samples/...`, `hosts/registry/cmd/...`, `mcp/cmd/...`, `paint/cmd/...`, `serve/browser/sample`, `clients/android/...` | everything |  |  |

### Edges

Wires and hosts: what carries those calls in, and what runs gooey elsewhere.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **contracts** | Go code generated from proto/ | `grpc/gen/...` |  | `google.golang.org/grpc`, `google.golang.org/protobuf` |  |
| **grpc** | Control and serve, over gRPC | `grpc` | contracts, control, core, imaging, input, markup, render, serve | `google.golang.org/grpc`, `google.golang.org/protobuf` | `net` |
| **grpc/web** | A served page over HTTP, and the page that draws it | `grpc/web` | contracts | `connectrpc.com/connect`, `google.golang.org/grpc` | `net/http` |
| **mcp** | Control, over the Model Context Protocol | `mcp` | control, core, imaging, input, markup, render | `github.com/modelcontextprotocol/go-sdk` | `net` |
| **serve/browser** | Serve, inside the web page itself | `serve/browser` | core, serve |  | `syscall/js` |
| **hosts/player** | Gooey as a WebAssembly component that plays a .gooey file | `hosts/player/...` | components, control, core, graphics, handlers, host, imaging, input, markup, prop, render, term | `go.bytecodealliance.org/pkg` |  |
| **hosts/packs** | The packs a page can load as WebAssembly components | `hosts/packs/...` | pack logic | `go.bytecodealliance.org/pkg` |  |
| **hosts/registry** | A server that hands packs out by digest | `hosts/registry` |  | `github.com/opencontainers`, `oras.land/oras-go` | `net/http` |

### Services

What an app opts into: behavior for a page, drawing, and the calls a client may make.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **pack logic** | What a pack computes, as functions on text. The native pack and the WASM pack share it | `handlers/pure`, `handlers/env/envcore`, `handlers/exec/execcore`, `handlers/fs/fscore`, `handlers/net/netcore`, `handlers/sets/setscore`, `handlers/str/strcore` |  |  |  |
| **handlers** | The packs an app can register with no heavy dependency: net, fs, env, str, sets, prop | `handlers/env`, `handlers/fs`, `handlers/net`, `handlers/prop`, `handlers/sets`, `handlers/str`, `handlers/pure/purenative` | core, markup, pack logic, prop |  |  |
| **handlers/exec** | Commands from an allowlist, for a page to run | `handlers/exec` | core, markup, pack logic | `github.com/itchyny/gojq` | `os/exec` |
| **handlers/temporal** | Temporal workflows and activities, for a page to start | `handlers/temporal` | core, markup | `go.temporal.io`; only in tests: `google.golang.org/grpc`, `google.golang.org/protobuf` |  |
| **packs/temporal-*** | Activities over Temporal's own API, one module per domain. They know nothing of gooey | `packs/temporal-batch`, `packs/temporal-history`, `packs/temporal-namespace`, `packs/temporal-operator`, `packs/temporal-schedule`, `packs/temporal-taskqueue`, `packs/temporal-visibility`, `packs/temporal-workflow` |  | `go.temporal.io`, `google.golang.org/protobuf`; only in tests: `google.golang.org/grpc` |  |
| **imagefmt/svg** | SVG files, for apps that ask for them | `imagefmt/svg` | imaging | `github.com/srwiley` |  |
| **paint** | 2D drawing into pictures | `paint` | render | `github.com/fogleman/gg` |  |
| **paint/shapes** | Drawn shapes as markup elements | `paint/shapes` | core, graphics, markup, paint, render | `github.com/fogleman/gg` |  |
| **control** | Every call a client may make on a running app, once | `control` | components, core, imaging, input, markup, prop, render, viewport |  |  |
| **serve** | A page as a tree of roles, and sessions that apply a client's acts | `serve` | components, core, markup, prop, render |  |  |

### Markup

XML to a tree of components.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **markup** | The loader, bindings, controls, declared properties, styles, and the two kinds of namespace | `markup`, `markup/internal/catalogen` | components, core, imaging, input, prop, render, validate |  | `os/exec` |

### Components

The built-in components, with no privilege an app's own lack.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **components** | Text, buttons, lists, grids, menus, tabs, toasts and the rest | `components` | core, graphics, imaging, input, prop, render |  | `os/exec` |

### Core

The contracts and the runtime.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **core** | Package gooey: components, layout, the Composer, input routing, App | `.` | graphics, input, prop, render, term, viewport | only in tests: `gopkg.in/yaml.v3` | `os/exec` |

### Foundations

One job each, and nothing about components.

| Part | What it is | Folders | May import | From outside | Reaches |
|---|---|---|---|---|---|
| **prop** | The property graph: lazy values that know who read them | `prop` |  |  |  |
| **input** | Key, mouse and paste events, and the decoder that makes them from bytes | `input` |  |  |  |
| **render** | The cell buffer, display width, and the ANSI that puts a frame on screen | `render`, `internal/clusterseam` |  | `github.com/rivo/uniseg` |  |
| **graphics** | Pictures on a terminal: kitty, sixel, iTerm2, and half blocks in cells | `graphics`, `graphics/internal/encoderfixture` | render | `golang.org/x/image` |  |
| **term** | The terminal: raw mode, its size and what it can do | `term` | input, render | `golang.org/x/term` |  |
| **imaging** | The registry of image file formats | `imaging` |  | `golang.org/x/image` |  |
| **format** | Values as text: sizes, counts, durations, relative times | `format` | prop |  |  |
| **validate** | Form rules, as computed properties | `validate` | prop |  |  |
| **settings** | One JSON document of settings, as bindable properties | `settings` | prop |  |  |
| **host** | The calls gooey makes into the program that runs it | `host` |  |  | `os/exec` |
| **leak** | A test helper that finds goroutines left running | `leak` |  |  |  |
| **viewport** | The one hook the control plane needs to resize a running app | `internal/viewport` |  |  |  |
| **arch** | This map, and the tests that hold the code to it | `internal/arch` |  |  |  |

<!-- /arch:parts -->

## One package, one more import

These packages may import something that the rest of their part may not.

<!-- arch:exceptions -->

| Package | May also import | Why |
|---|---|---|
| `handlers/sets/setscore` | `core` | Sets:Group expands gooey.AllowGroups, the framework's own names |
| `handlers/str/strcore` | `render` | Padding and cutting count columns, not runes |
| `handlers/net/netcore` | `net/http` | It builds the request. The caller brings the client that sends it |
| `handlers/exec/execcore` | `github.com/itchyny/gojq` | A command's JSON output goes through a jq filter |
| `handlers/net` | `net/http` | Net:Get sends the request |
| `hosts/packs/net` | `net/http` | The net pack's requests, sent through wasihttp |
| `hosts/packs/wasihttp` | `net/http` | An http.RoundTripper over wasi:http. The host opens the socket |

<!-- /arch:exceptions -->

## Changing it

The page and the test read one table, `Parts` in `internal/arch/map.go`. To
add a package, give it to a part there. To allow an import, add it to that
part's `Uses`, `ThirdParty`, `ForTests` or `Powers`, or as an `Only`
with its reason when a single package needs it. Then write this page again:

```sh
go test ./internal/arch -update
```

A test that fails on an import is a question about the design. If the answer
is that the import is wrong, the usual ways out are to move the shared piece
down a layer, or to let the lower part take an interface that the upper one
fills in. `markup.RegisterHandlers`, `imaging.Register` and `host.SetRunner`
are all that second shape.
