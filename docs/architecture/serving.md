# Served pages

The same `.gooey` page, drawn by a browser or a phone with its own controls.
Package `serve` builds the page without a terminal and turns it into a tree
that says what each part *is*: a button, a field, a list. The client draws
that tree and sends back what the person does.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **serve** | Services | `serve` | components, core, markup, prop, render | grpc, serve/browser, programs |
| **grpc/web** | Edges | `grpc/web` | contracts, `connectrpc.com/connect`, `google.golang.org/grpc` | programs |
| **serve/browser** | Edges | `serve/browser` | core, serve | programs |

<!-- /arch:card -->

<!-- c4:nav -->
**C4 level 3, components**: [Architecture](../architecture.md) › [What runs](containers.md) › Served pages
<!-- /c4:nav -->

```mermaid
%% c4: component
flowchart TB
  user(["User<br/>[Person]"]):::person

  subgraph serving["Served pages [Container: Go, TypeScript]"]
    react["gooey-react<br/>[Component: TypeScript, React]<br/>Draws the roles with a browser's own controls"]:::component
    native["A native client<br/>[Component: any language]<br/>Draws them on a phone"]:::component
    web["grpc/web<br/>[Component: module grpc]<br/>The page, and its session over HTTP"]:::component
    wire["ServeServer<br/>[Component: module grpc]<br/>The session as gooey.serve.v1"]:::component
    local["serve/browser<br/>[Component: WebAssembly]<br/>The session inside the web page itself"]:::component
    session["Session<br/>[Component: serve.Session]<br/>The page, built with no terminal, as a tree of roles"]:::component
  end

  store[("The app's store<br/>[Container: the host's own]<br/>Markup and values")]:::container
  program["A gooey program<br/>[Container: Go]<br/>Markup, components, properties"]:::container

  user -->|"Clicks and types"| react
  user -->|"Taps"| native
  react -->|"Acts, and gets what changed [HTTP]"| web
  react -->|"The same [a function call]"| local
  native -->|"The same [gRPC]"| wire
  web -->|"Hands both on [same process]"| wire
  wire -->|"invoke, set"| session
  local -->|"invoke, set"| session
  session -->|"Resolves a page from"| store
  session -->|"Builds it with"| program

  click react "https://github.com/WonderForgeLabs/gooey/tree/main/clients/web/gooey-react"
  click web "https://github.com/WonderForgeLabs/gooey/blob/main/grpc/web/web.go"
  click wire "https://github.com/WonderForgeLabs/gooey/blob/main/grpc/serve.go"
  click local "https://github.com/WonderForgeLabs/gooey/tree/main/serve/browser"
  click session "https://github.com/WonderForgeLabs/gooey/blob/main/serve/session.go"
  click program "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/framework.md"
  class serving boundary
  classDef person fill:#08427b,stroke:#052e56,color:#ffffff
  classDef container fill:#2f7bbf,stroke:#1f5a8f,color:#ffffff
  classDef component fill:#85bbf0,stroke:#4a8fd0,color:#000000
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [gooey-react](../../clients/web/gooey-react) · [grpc/web](../../grpc/web/web.go) · [ServeServer](../../grpc/serve.go) · [serve/browser](../../serve/browser) · [Session](../../serve/session.go) · [A gooey program](framework.md)
<!-- /c4:links -->

## Two ways to look at a running page

[The control plane](control.md) works an *app*: it sees components, bounds
and cells, and can press keys. This page is about showing a *page* to a
person who has no terminal. The client learns roles and never a component's
type, and it can only do what a node says it offers.

| | `gooey.control.v1` | `gooey.serve.v1` |
|---|---|---|
| **For** | agents, tools, tests | a client that draws for a person |
| **Sees** | the component tree, properties, the frame | roles, names, values, states |
| **Can do** | keys, `Set`, new markup | `invoke` and `set` on a node that offers them |
| **Sends markup** | yes, that is one of its tools | never: it names a surface, and the host has the markup |

Both take a component's meaning from one place, `gooey.SemanticsOf`.

## The role set

A client must draw every role, so there are few, and the set has a version
(`serve.RoleSetVersion`). A new role, hint or style name is a new version,
and the server refuses a client with an older one. The
[built-in components](components.md) list which role each has.

`serve.Validate` refuses markup that a client could not draw, before it is
shown: an element with no role, such as a `Canvas`, a handler that was not
granted, or a notification with more than its few parts. The Go constants,
the client's code and `conformance/` say the same things, and the
conformance cases are run on both sides.

## A session

`serve.Open` builds a surface for one client:

1. It checks the client's role set and the namespaces the page declares.
2. It builds the page in a **sealed** context. The page reaches
   `serve:Command`, which calls the host, and the device functions that this
   client offers, and the value namespaces that the host grants it
   (`Config.Values`). What the process registered for its own pages is out of
   reach ([Handlers and packs](handlers.md)).
3. It sends the whole tree once, as revision N.
4. Each act runs, and the answer is the difference from what the client has.
   An act on a node that has gone gets the whole tree again.

A node's id comes from its `Name`, a row's key or its place, so the same
page and values give the same ids.

**A device function goes the other way.** When a page calls something only
the phone can do, such as reading a tag, the answer to the act holds a
request. The client does it and sends the result as its next act.

**One lock for all sessions.** The property graph has no lock of its own
([Properties](properties.md)), so all sessions of a process take turns on
one. A terminal app and served sessions can't share a process
([#607](https://github.com/WonderForgeLabs/gooey/issues/607)). The host's
`OnCommand` runs outside the lock and must not read a property.

## The three carriers

**`grpc.ServeServer`** has the sessions: who may open which surface
(`authorize`, asked on each call), how many there are, and when an unused
one ends. A session's id can't be guessed. The host keeps the state: with
`WithOnChange` it hears of each change, and stores values and revision
together.

**`grpc/web`** gives the same service to an ordinary browser over HTTP, and
the page that draws it, from one binary with no Node. It has no login. The
host puts its own in front of the handler.

**`serve/browser`** runs the app *in* the page, as WebAssembly. There is no
server, and the transport is a function call. A page can move between this
and a host with no change to its markup. What changes is trust: everything in
the page is in the visitor's hands, so what decides about their rights stays
on a server.

The client's half is `clients/web/gooey-react`. It has no markup parser, no
bindings and no property graph: it holds the tree, applies differences and
draws. It asks again when nothing has happened for a while, since the server
does not push.

## The Android app

[`clients/android`](../../clients/android/README.md) is one app for every
page: the servers that a person adds, and `.gooey` files on the phone. A
server's page opens as the server sends it. A file runs in the app, on
`serve/browser`, so it may use what a served page may, and its declared
properties are its values, and it is granted the namespaces that only
compute.

## Changing it

- **A role, a hint or a style name**: raise `RoleSetVersion`, add
  conformance cases, and draw it in `gooey-react` in the same change.
- **The contract** is `proto/gooey/serve/v1/serve.proto`. The Go,
  TypeScript and Python code is generated from it and committed, and CI
  fails when they differ or when a change would break a client.
- **The page in `grpc/web/page`** is built from `gooey-react` and
  committed. Build it again with each change there.

[Read what your app means](../learn/11-semantic-tree.md) shows the tree.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-25 | [The same page with the engine inside the browser](../specs/2026-12-25-serve-in-the-page.md) | Built |  |
| 2026-12-24 | [A browser draws the page with its own controls, over plain HTTP](../specs/2026-12-24-serve-web-client.md) | Built |  |
| 2026-12-24 | [A node also says how the thing that it shows is doing](../specs/2026-12-24-role-set-v2.md) | Built |  |
| 2026-12-19 | [The client opens a page by its id and sends acts. It never sends markup or values](../specs/2026-12-19-serve-contract.md) | Built |  |
| 2026-12-19 | [A served page uses a fixed set of roles, and markup that needs more is refused](../specs/2026-12-19-role-set-v1.md) | Built | [Changed later](../specs/2026-12-24-role-set-v2.md). |

<!-- /arch:records -->
