# Handlers and packs

What a page can do beyond its app's own code: fetch a URL, read a file, run
a command, start a workflow. A **pack** is a set of such functions under one
URI. The app decides which packs a page has, and that decision is the whole
permission.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **pack logic** | Services | `handlers/pure`, `handlers/env/envcore`, `handlers/exec/execcore`, `handlers/fs/fscore`, `handlers/net/netcore`, `handlers/sets/setscore`, `handlers/str/strcore` | only the standard library | handlers, handlers/exec, hosts/packs, programs |
| **handlers** | Services | `handlers/env`, `handlers/fs`, `handlers/net`, `handlers/prop`, `handlers/sets`, `handlers/str`, `handlers/pure/purenative` | core, markup, pack logic, prop | hosts/player, programs |
| **handlers/exec** | Services | `handlers/exec` | core, markup, pack logic, `github.com/itchyny/gojq` | programs |
| **handlers/temporal** | Services | `handlers/temporal` | core, markup, `go.temporal.io` | programs |
| **packs/temporal-*** | Services | `packs/temporal-batch`, `packs/temporal-history`, `packs/temporal-namespace`, `packs/temporal-operator`, `packs/temporal-schedule`, `packs/temporal-taskqueue`, `packs/temporal-visibility`, `packs/temporal-workflow` | `go.temporal.io`, `google.golang.org/protobuf` | programs |

<!-- /arch:card -->

```mermaid
flowchart TB
  page["a page:<br/>Click=net:Get .Url, into .Body"] -->|prefix, by its xmlns table| uri["URI"]
  uri --> own{"does its own context<br/>have the URI?"}
  own -->|yes| provider["the pack's provider"]
  own -->|no, and it is not sealed| global["what the app registered<br/>for every page"]
  own -->|no, and it is sealed| refused["the page does not load"]
  global -->|found| provider
  global -->|not found| refused
  provider -->|at load| command["a Command, or a value's handle"]
  command -->|on a click| work["the work, off the UI goroutine"]
  work -->|Target.Deliver, through the Dispatcher| prop["the property that into names"]
```

## Registering is granting

```go
markup.RegisterHandlers(nethandlers.URI, nethandlers.New())
```

Without that line, a page that names the URI does not load, and the error
names what was missing. Nothing a page can write registers a pack or widens
one. That is what makes handlers safe in a page the app did not write.

- **For one page only.** `Context.Providers` grants a pack to one context
  and the controls it loads.
- **For a page from outside.** A `Sealed` context has its own `Providers`
  and `ValueProviders` and nothing else: it can't reach what the app
  registered for its own pages.
- **The constructor sets the limit.** `fs` takes the `fs.FS` it may read,
  `exec` the commands it may run, `env` the variables by name, `temporal`
  a task queue, and the workflow namespace one workflow. The pack decides
  nothing about what is allowed; the value it was made with did.
- **Reading and writing are two grants.** `fs` and `env` write only when
  made with `NewWritable`.

`<Companion>` is not covered by this, since it names a program itself:
[Markup](markup.md) and `markup/companion.go` say how to switch it off.

## Two directions

| | An event does something | A value is something |
|---|---|---|
| **In a page** | `Click="{{net:Get .Url \| into .Body}}"` | `<Text>{{str:Upper .User}}</Text>` |
| **Provider** | `HandlerProvider`, gives a `gooey.Command` | `ValueProvider`, gives a `*prop.Property[string]`. `ImageProvider` also gives a picture |
| **Granted with** | `RegisterHandlers` | `RegisterValues` |
| **Arguments are read** | When it runs, on the UI goroutine | Inside the computed, so each read subscribes |
| **The result** | Is sent to the property that `into` names | Is the handle, and repaints what shows it |

The two registries are apart so that an app can grant one half. A call in
the wrong place, such as `{{net:Get .Url}}` in a `Text`, is a load error.

A value's function must read *all* its arguments on each run. One that
returns early goes deaf to the arguments it did not reach.

## How a result comes back

Properties belong to the UI goroutine, and the work does not run there.
`Target.Deliver` posts the result through the context's `Dispatcher`, so a
page that uses a handler without a dispatcher does not load.

- **The last call wins.** Calls end in any order. A provider takes
  `Target.ForCall` each time its command runs, and an answer that comes
  after a later call's answer is dropped. The older call itself runs to its
  end: nothing cancels it.
- **A command ends with the app.** `exec` starts its work with
  `Dispatcher.Go`, and `App.Run` ends and waits for that before it returns.
  The other packs' work ends with the process.
- **A failure is a result.** In a text target it shows as `ERROR: …`. A
  target of another type can't show that, so the page declares a second
  property with `Error` after the name (`Target.Errors`).
- **`into` is the only stage.** Retry, progress and several targets are
  designed and not built
  ([#38](https://github.com/WonderForgeLabs/gooey/issues/38)).

## The packs

| Pack | Direction | What it gives a page | Needs |
|---|---|---|---|
| `handlers/net` | event | HTTP GET | an `http.Client`, or the default |
| `handlers/fs` | event | read, list, stat, glob; write and append with `NewWritable` | a root |
| `handlers/exec` | event | commands, with their output through `jq` if asked | the list of commands |
| `handlers/temporal` | event | an activity (`URI`), or a signal to one workflow (`WorkflowURI`) | a connected client |
| `handlers/prop` | event | set, toggle and add on the page's own properties | nothing: the context is the limit |
| `handlers/env` | value, and event with `NewWritable` | environment variables | their names |
| `handlers/str` | value | upper, pad, cut and others on text | nothing |
| `handlers/sets` | value | joins and differences of name sets, as `<Frozen Allow>` takes | nothing |

`exec` and `temporal` are modules of their own, so an app that does not use
them does not build their dependencies. The functions and arguments of each
are in the [markup reference](../markup-reference.md#handler-namespaces).

`packs/temporal-*` are something else: activities for a Temporal worker,
one module for each part of Temporal's API. They import nothing of gooey, so
any Go worker can have them. A page reaches them through
`{{temporal:Activity …}}`.

## Written once, run natively or as WebAssembly

What a pack computes is apart from how it is called:

- **`…core` packages** (`strcore`, `fscore`, `netcore` and the others) take
  text and give text. `handlers/pure.Pack` is their shape: the names, the
  check at load, and the function.
- **The native pack** wraps that in a provider. `purenative` does it for
  packs of pure functions.
- **The WebAssembly pack** in `hosts/packs` builds the same core into a
  component. A tool that loads it asks the user for each permission.
  [WASM in gooey](../wasm.md) has that half.

A load error therefore reads the same from both. For `str` and `sets`, one
file of cases (`testdata/parity.json`) is run through the native pack by the
Go tests and through the WebAssembly pack by the host's tests.

## Add one

1. Put what it computes in a `…core` package that imports no markup.
2. Write the provider. Check everything that can be known at load in
   `NewCommand` or `NewValue`, and take the limit in the constructor.
3. Read bound arguments in the command, on the UI goroutine, then take
   `Target.ForCall`, then start the work.
4. End the work by a timeout. Start it with `Dispatcher.Go` if it would
   outlive the process, as a command does, and otherwise list its goroutine in
   [the jobs](rules.md#goroutines).
5. A dependency that not every app wants makes it a module of its own.

How to use the packs in an app is in
[Handlers](../learn/howto/howto-handlers.md).

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-12 | [A function in a binding is a computed property, and reading is a grant of its own](../specs/2026-08-12-value-namespaces.md) | Built |  |
| 2026-08-10 | [An activity pack is a thin wrapper of Temporal's own messages, and knows nothing of gooey](../specs/2026-08-10-temporal-visibility-stdlib.md) | Built |  |
| 2026-08-10 | [An xmlns names a provider, and an event can call it with no code in the app](../specs/2026-08-10-remote-handlers-design.md) | Built | [Changed later](../specs/2026-08-10-pipeline-grammar-v2.md). |
| 2026-08-10 | [Errors, progress, several targets and retry, as stages after a handler's call](../specs/2026-08-10-pipeline-grammar-v2.md) | Not built | Not built: all of it ([#38](https://github.com/WonderForgeLabs/gooey/issues/38)). |
| 2026-08-10 | [Importing gooey never brings an SDK, and registering a pack is the grant](../specs/2026-08-10-pack-distribution.md) | Built |  |
| 2026-08-10 | [The root that the host gives is all that a page can read, and writing is a grant of its own](../specs/2026-08-10-fs-pack.md) | Built |  |
| 2026-08-10 | [A page runs only commands that the host listed, and never through a shell](../specs/2026-08-10-exec-pack.md) | Built |  |
| 2026-08-10 | [Panels served by Temporal activities, with no workflow and the state in the client](../specs/2026-08-10-activity-islands.md) | Not built | Not built: all of it ([#107](https://github.com/WonderForgeLabs/gooey/issues/107)). |

<!-- /arch:records -->
