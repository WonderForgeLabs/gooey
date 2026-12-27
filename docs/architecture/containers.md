# What runs

gooey is a framework, so most of it runs inside somebody's program. This page
shows the pieces that run by themselves or open a door into a running app, and
who talks to which. Each box opens its parts.

<!-- c4:nav -->
**C4 level 2, containers**: [Architecture](../architecture.md) › What runs
<!-- /c4:nav -->

```mermaid
%% c4: container
flowchart TB
  user(["User<br/>[Person]"]):::person
  agent["AI agent, tool or test<br/>[Software System]"]:::external
  services["Services that a page calls<br/>[Software System]<br/>HTTP, Temporal, commands"]:::external

  subgraph gooey["gooey [Software System]"]
    serving["Served pages<br/>[Container: Go, TypeScript]<br/>The same page, drawn by a browser"]:::container
    program["A gooey program<br/>[Container: Go]<br/>An app or a demo, with the framework inside"]:::container
    control["Control plane<br/>[Container: Go]<br/>Lets another program see an app and work it"]:::container
    host["Host program, gooey<br/>[Container: Rust, wasmtime]<br/>Opens a .gooey file, in a terminal or a window"]:::container
    packs["Packs<br/>[Container: WebAssembly]<br/>Functions that a page calls"]:::container
    registry["Registry server<br/>[Container: Go]<br/>Hands packs to other machines"]:::container
  end

  user -->|"Presses, types and points [terminal]"| program
  user -->|"Clicks and types [browser]"| serving
  user -->|"Opens a page [terminal or window]"| host
  agent -->|"Reads the tree, presses, sets [gRPC, MCP]"| control
  control -->|"Runs each call between two frames [same process]"| program
  serving -->|"Builds each page with [same process]"| program
  host -->|"Runs the framework, as the player [WebAssembly]"| program
  host -->|"Calls, once the person allows it [WIT]"| packs
  host -->|"Fetches packs from [OCI]"| registry
  program -->|"Calls what the app registered"| services

  click program "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/framework.md"
  click serving "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/serving.md"
  click control "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/control.md"
  click host "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/hosts.md"
  click packs "https://github.com/WonderForgeLabs/gooey/blob/main/docs/wasm.md"
  click registry "https://github.com/WonderForgeLabs/gooey/tree/main/hosts/registry"
  click services "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/handlers.md"
  %% c4:doc program "programs.md"
  %% c4:doc registry "hosts.md#beside-them"
  class gooey boundary
  classDef person fill:#08427b,stroke:#052e56,color:#ffffff
  classDef external fill:#6b7280,stroke:#4b5563,color:#ffffff
  classDef container fill:#2f7bbf,stroke:#1f5a8f,color:#ffffff
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [A gooey program](framework.md) · [Served pages](serving.md) · [Control plane](control.md) · [Host program, gooey](hosts.md) · [Packs](../wasm.md) · [Registry server](../../hosts/registry) · [Services that a page calls](handlers.md)

Docs: [A gooey program](programs.md) · [Registry server](hosts.md#beside-them)
<!-- /c4:links -->

- **A gooey program** is any Go program that imports gooey: the apps in
  `apps`, the demos in `cmd`, or your own. The framework is a library, so
  there is no gooey server that has to run.
- **The control plane** and **served pages** are libraries too. They are drawn
  apart because each opens a port, or a way in, that an app does not have
  until it asks for it.
- **The host program**, whose command is `gooey`, is for a page without a Go program of its own. The
  framework runs in it as a WebAssembly component, and so do the packs.

[The map](map.md) has the packages behind each box, and what each may import.
