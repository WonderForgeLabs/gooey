# Functions that start on a request and stay warm

- **Status:** the first step of §12 is being built, on `gooey-host`, as the
  owner asked on 2026-12-25: `packs::node`
  ([#809](https://github.com/WonderForgeLabs/gooey/issues/809)) and
  [`gooey serve`](../functions.md)
  ([#810](https://github.com/WonderForgeLabs/gooey/issues/810)). The rest is design, and the owner decides §11 first. Epic
  [#785](https://github.com/WonderForgeLabs/gooey/issues/785), this part
  [#788](https://github.com/WonderForgeLabs/gooey/issues/788).
- **Builds on:** [WASM in gooey](../wasm.md), which says who may call whom
  today; the [packages design](2026-12-21-packages-and-wasm-functions.md) §7
  (the router); the [grants spec](2026-12-24-gooey-pack-grants.md).
- **Asked for** (owner, 2026-12-24): a system that scales, in which a request
  comes in over an event bus, the caller does not know where a function runs (as
  with Orleans), a warm function answers, and one is started from its WASM when
  none is warm.

## 1. The shape

```mermaid
graph LR
    R[a request: page, HTTP, timer, workflow step, another function] --> D{dispatch}
    B[the bus: events, and calls to other machines] --> D
    D -- "warm here" --> W[a running instance]
    D -- "not warm" --> S[start one from the compiled WASM] --> W
    D -- "another machine's" --> B
    W -- "needs something" --> G[grants, OPA] --> C[files, network, state, other functions]
```

- **A function** is a function of a gooey pack: the same file, digest, WIT,
  registry and grants. A pack that draws on a page today can be called here
  unchanged.
- **A call** names a package, a function, an optional **key**, and carries its
  arguments, a deadline, the chain of callers, an id and when it was first
  sent. It never names a machine. That is the location transparency.
- **Dispatch** is one library in `gooey-host`, and it is the router of
  [#637](https://github.com/WonderForgeLabs/gooey/issues/637): allow, refuse,
  or send elsewhere. A page uses it in its own process, a server as a node of
  many. Nothing that calls knows which.

Two kinds of function, by whether a call has a key:

| | No key | With a key |
|---|---|---|
| Example | price this order | order 4711 |
| Instances | as many as the load needs, on any node | one per key, on one node |
| Calls at once | one per instance | one at a time, in order |
| Memory between calls | none, as for packs today | yes, and saved through §5 |
| In Orleans | a stateless worker | a grain |

## 2. What warm is worth

Measured on 2026-12-24 on four x64 cores with wasmtime 52, one small pack in each
language:

| Built with | Compile, once | Load compiled code | Start an instance | A call |
|---|---|---|---|---|
| Rust | 110 ms | 0.11 ms | 0.02 ms | 1 µs |
| TypeScript, QuickJS | 2.1 s | 0.34 ms | 0.05 ms | 9 µs |
| Go, TinyGo | 92 ms | 0.23 ms | 0.10 ms | 2 µs |
| C#, Mono | 0.9 s | 0.56 ms | 0.18 ms, and 17 ms in the first call | 22 µs |
| Python | 9.3 s | 3 ms | 0.32 ms | 8 µs |
| Go | 1.2 s | 0.46 ms | 0.55 ms | 5 µs |

Three things follow.

1. **Compiling is the cold start, and it does not belong in a request.** A node
   compiles a function when it is deployed to it, and keeps the result
   (#799). A request never waits for a compiler.
2. **With compiled code in memory, "nothing warm" costs under a millisecond**
   in every language but C#. So a function that has run lately and one that has
   not differ by less than a network hop.
3. **What is kept warm is therefore first the compiled code**, for every
   function on a node, and second a few instances, for the functions whose start
   is slow or whose load is steady.

## 3. An instance's life

| State | Holds | Moves on when |
|---|---|---|
| Known | its digest and grants | the node loads it |
| Loaded | compiled code in memory | a call finds no free instance, or the function is below its minimum |
| Starting | the function's start budget | it answers `describe`, or fails |
| Warm | one instance's memory (0.4 to 50 MB, by language) | a call takes it, or it is idle too long |
| Busy | one call | the call ends: warm again; or discarded, after a trap, and always for a function that starts clean |

- **Warming.** A minimum number of instances a function, 0 by default. Above it,
  one starts when a call has to wait, up to a maximum for the function and for
  the node.
- **Eviction.** An instance idle for 15 minutes ends (Orleans' default age). When
  the node passes its memory limit, the longest idle ends first, whatever its
  age. Nothing is asked of it first: a keyed one saved inside the calls that
  changed its state (§5).
- **Reuse.** An instance only ever serves one package's grants and, where callers
  must not meet, one tenant. A function that must start clean each time says so,
  and gets a new instance for every call.
- **Deploying a new version** loads the new digest beside the old one, sends new
  calls to it, and lets the old instances finish. A key moves over between two
  calls, and the new version loads what the old one saved (§5).

## 4. Where a call runs

- **Without a key:** here, if this node has the function and room. Otherwise the
  bus gives it to any node of the group that has.
- **With a key:** on the node the key belongs to. Every node computes that from
  the list of live nodes (rendezvous hashing), so there is no directory to look
  up or lose. When a node joins or leaves, only its share of the keys moves.
- **One instance per key is nearly always true, and never assumed.** While nodes
  disagree about who is alive, two can hold a key for a moment. Orleans' default
  directory has the same gap. The state store closes it: a save names the version
  it read, and the second of two saves is refused. That instance is discarded,
  and its call fails with an error that says a retry is safe for the state. The
  host never runs a call again by itself, because the function may have
  reached something else before it saved (§6). An event is delivered again, as
  after any failure.
- **Calls stay in process when they can.** One pack calling another through the
  host takes about 1.4 µs beside the packs' own work: measured on §2's machine
  with two hand-written packs that pass a short text, on the branch of
  [#801](https://github.com/WonderForgeLabs/gooey/pull/801). The bus is for calls
  that leave the machine.

## 5. State

An instance's memory is a cache, not the record. A function with a key reads and
saves through an interface it has to be granted:

```wit
interface state {
  record saved {
    bytes: list<u8>,
    version: u64,
    /// The digest of the pack that saved them.
    by: string,
  }
  variant save-error {
    /// Another save came first: this instance's state is old (§4).
    stale,
    /// The store is down, full, or refused it: why, for a person.
    failed(string),
  }
  /// This key's saved bytes and their version; none when nothing is saved.
  load: func() -> result<option<saved>, string>;
  /// Saves over exactly the version it read, 0 for none, and gives the new one.
  save: func(bytes: list<u8>, over: u64) -> result<u64, save-error>;
}
```

A function saves inside the call that changes its state, before it answers. So an
answer means the change is kept, and an instance can end between two calls, by
eviction, a new version or a node that dies, with nothing lost. There is no hook
that runs at the end of an instance, because a node that dies would not run it.

**The bytes outlive the version that wrote them.** What they mean is the
function's business, so a new version has to read what earlier ones saved; `by`
tells it who wrote them. One that cannot read them answers with an error and saves
nothing. Going back to an older version follows the same rule: it works for the
keys the newer one has not saved, and for the others only if the older one can
read them.

It sees its own key only, and cannot name another. Files, tables and queries are
not this interface's work: a function that needs a database is granted one.

## 6. The bus

The bus does two jobs, and they promise different things:

| | A call | An event |
|---|---|---|
| Who waits | the caller, until the deadline | nobody |
| Delivered | at most once, so the caller decides on a retry | at least once, until a function says it is done |
| When it keeps failing | the caller gets the error | after 5 tries it goes to a list of failed events, to look at and send again |
| Twice? | only if the caller retries | possible |
| Its id | the caller's own; for a call made inside another, the host's (below) | the event's |

**Three things are fixed when a call or an event is first sent:** its id, the
caller it came from (§9) and the time. They travel with it, and a retry, a
delivery after a failure, and sending it again from the failed ones change none of
them. Whoever sends an event again is asked whether they may (§9), and does not
become its caller.

The host does not look for repeats. It tells a function what it is running,
through an import of its own. A repeat is the same id from the same caller, so two
callers that both start at 1 do not meet, and none can stop another's call.

- **A function that must not do its work twice** has a key, and keeps each id
  it has seen with the answer it gave, in its state, saved together with what the
  work changed. A repeat gets that answer. It keeps them for as long as a repeat
  may still come, a time that is part of the deployment, and the host refuses
  anything first sent longer ago than that. To run such an event anyway is a
  person's decision, and makes it a new event.
- **Any other** must be safe to repeat.
- **A call made inside a call or an event** gets its id from the host: the running
  one's caller and id, and how many calls it has made before. So when a step is run
  again, the calls it leads to carry the same ids, all the way down, and two
  workflows whose steps are both called 1 still do not meet. A function that does
  not always make its calls in the same order gives each a name, which takes the
  place of the count. The time it was first sent is the running one's.

Dispatch sees an interface, with two implementations: one in the process, for a
page, tests and a single node; and one over the network (§11, choice 3).

## 7. When something fails

- **A trap, or a limit passed,** ends that instance and that call. The next call
  gets a new one. A function that fails 3 times in a row is paused, first for a
  second and then for longer, up to a minute. A page's rule, off until the page
  closes, does not suit a server that runs for months.
- **A node that dies** is missing from the list once its lease runs out, a few
  seconds. Its keys move, and load their state where they land. Its calls end at
  their deadlines; its events are delivered again.
- **Too much work.** Each function and each key has a queue with a length. Past
  it, a call is refused at once with "busy", and an event waits on the bus.
- **Calls in a circle.** A key runs one call at a time, so one that leads back to
  it would wait for itself. The chain of callers travels with each call, so that
  is refused with an error that names the circle, and so is a chain past 8.
- **One deadline** covers the whole chain. Each step gets what is left. Fuel and
  memory are shared by a chain inside one process, and are each node's own
  limits when a call crosses to another.

## 8. Several machines

Every node is the same program with the same settings. It joins the bus, says
which functions it has loaded and how much room it has, and takes work. There is
no leader. A function's file comes from the registry by digest, so each node runs
the same bytes; WASM does not care about the processor.

More load is more nodes. In Kubernetes that is one Deployment, scaled on waiting
calls and memory. A function that needs a place, such as one machine's files,
names a label, and only nodes with it take the call.

## 9. Who may do what

Three questions, each answered by the policy that decides a pack's grants today:

1. **May this caller call this function?** The caller is a person, a page, a
   workflow or another function, known from how it connected and never from what
   the call says. This is new.
2. **May this function reach that?** The pack's grants, as today, asked at each
   use.
3. **May it reach it for this caller?** In a chain, something is reached only if
   every function in the chain may reach it. So nobody gains access by calling a
   function that has more. The exception is lending: a separate grant, made by
   whoever runs the system, that lets one named function use its own access for
   its callers. The [grants spec](2026-12-24-gooey-pack-grants.md) has the same
   rule for packs on a page, where lending is not built either
   ([#792](https://github.com/WonderForgeLabs/gooey/issues/792)).

Grants are part of the deployment, held for a digest, and the same on every node.
A node that does not have them, or cannot read its policy, refuses. Strict mode
holds here as well: no function calls another.

## 10. What it is not, and what it meets

- **Not a workflow engine.** It does not remember the steps of something that runs
  for days. A workflow engine such as Temporal does, and calls functions here as
  its steps, with the step's id as the call's id. When it retries a step, §6 says
  how the function notices. A serverless workflow meets it at the same place: a step names a
  function, and dispatch finds it.
- **[#638](https://github.com/WonderForgeLabs/gooey/issues/638), remote function
  hosts,** is a node with an HTTP door. It should not be built apart from this.
- **[#639](https://github.com/WonderForgeLabs/gooey/issues/639), the microVM
  route,** is one more place dispatch can send a call.

### What exists already

| | Fits | Does not |
|---|---|---|
| **[Golem](https://github.com/golemcloud/golem) 1.6** | Closest by far: actors by key, one call at a time, state that survives a crash, scale to zero, permissions narrowed from caller to caller, on your own machines | Its own SDKs in place of gooey's packs and grants; its docs list TypeScript, Rust, Go, Scala and MoonBit, and not .NET or Python; Business Source License, which bars selling it on as a platform; several services and PostgreSQL to run |
| **[wasmCloud](https://github.com/wasmCloud/wasmCloud) 2** | Standard components, on Kubernetes, Apache 2.0 | No keyed functions; version 2 took calls between components off the network, so where one runs is no longer hidden |
| **Orleans** | The model, and years of finding out where it breaks | .NET only |

## 11. The owner's choices

1. **Build it on `gooey-host`, or adopt Golem?** *Suggested: build steps 1 and 2
   below, and try the same two functions on Golem before step 3.* The first two
   steps reuse what gooey has and are useful by themselves. Step 3 is where a
   system of several machines has to be owned for good.
2. **Functions without a key first, or with one from the start?** *Suggested:
   without.* That is most requests, and it needs neither state nor placement.
3. **What carries the bus and the state?** *Suggested: NATS with JetStream*: one
   small program that has requests, durable events, groups of workers and a store
   with versions. PostgreSQL can hold the state, and serves badly as the bus.

## 12. Order of work, once decided

1. **One node, no key.** Dispatch as a library, HTTP in, the pool of §3, grants,
   traces and metrics. *Shows:* a function in each language answering over HTTP,
   its first call after a restart under 5 ms (C# 20), and the same pack on a page.
2. **Keys and state** on that node, with the store behind an interface. *Shows:* a
   counter by key that keeps its count when the program is killed.
3. **The bus and more nodes.** *Shows:* the same two functions on three nodes while
   one is killed under load, with no event lost and no count wrong.
4. **Workflow steps**, and scaling on Kubernetes.
