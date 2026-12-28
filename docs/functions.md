# Packs that answer web requests

`gooey serve` runs the WASM packages of a page as functions: a web request
comes in, a warm instance answers it, and when none is warm one is started
for it. The same file opens as a page and is served, with the same digests,
grants and limits.

This is one machine, for functions that keep nothing between two calls. It is
the first step of the [functions design](specs/2026-12-24-functions-runtime.md);
keys and state, a bus and more machines are later steps, and not built. What a
pack is, and how to write one, is in [wasm.md](wasm.md).

## Try it

A page that names one pack, `shout.gooey`, beside the pack's file:

```xml
<Gooey xmlns:str="gooey.dev/packs/str">
  <Gooey.Packages>
    <Package Id="gooey.dev/packs/str" Mode="wasm" Source="str.wasm" Digest="sha256:…"/>
  </Gooey.Packages>
  <Text>{{str:Upper `hello`}}</Text>
</Gooey>
```

```console
$ gooey serve shout.gooey
The functions of shout.gooey are at http://127.0.0.1:7373/functions
  gooey.dev/packs/str
    Upper
    …
Try one:
  curl --json '["hello"]' http://127.0.0.1:7373/functions/gooey.dev/packs/str/Upper
Only programs on this machine can call them. ctrl+c stops this.
```

`Source` can also be on a [pack server](specs/2026-12-22-gooey-pack-registry.md),
`gooey://HOST/NAME`: then the page is the only file you need.

## A call

`POST /functions/PACKAGE/FUNCTION`, with the arguments as a JSON array and
`Content-Type: application/json`. `PACKAGE` is the package's `Id` in the page,
its slashes as they are or as `%2F`. The answer's body is the result.

| Kind | In a request | In an answer |
|---|---|---|
| text | a string; a number or a boolean becomes its text | a string |
| int | a whole number, or a string of one | a number |
| boolean, float | as JSON has them | the same |
| duration | a whole number of nanoseconds | the same |
| color | `"#rrggbb"`, or `null` for none | the same |
| JSON | any JSON | the same, not in a string |
| image | the base64 of the file, as a string | the file, with its own content type |

A function whose pack says nothing of its kinds takes text. `GET /functions`
lists every package, what its functions take and give, and how many instances
are warm and busy.

Two headers of an answer say how the call went: `Gooey-Instance` is `warm` or
`started`, and `Server-Timing` has the milliseconds it waited for its turn
(`wait`), started an instance (`start`) and ran (`run`, the check of its
arguments included). All three are 0 for a call that did not get as far as that.

A call has 30 seconds, or what its `Gooey-Timeout-Ms` header says, up to 60
seconds, waiting included. A client that goes away does not stop its call.
When gooey is stopped, the calls that run have five seconds to end, those whose
client went away among them, and the programs they started end with it.

### When there is no result

The body is then a problem in JSON (`application/problem+json`, RFC 9457),
whose `detail` says what happened.

| Status | Why |
|---|---|
| 400 | the arguments are not what the function takes; `detail` can be the pack's own words |
| 403 | the grants do not allow the call, or it came from a page in a browser |
| 404 | no such package or function |
| 405, 408, 413, 415 | it is no `POST`, came too slowly, is over 4 MiB, or is not JSON |
| 422 | the function ran, and says that it failed; `detail` is its own words |
| 500 | `gooey` itself failed; it says why on stderr |
| 502 | the function broke: a trap, too much fuel or memory, a result too large, or a float that JSON does not have (NaN, infinity) |
| 503 | too many calls wait already, or the package is paused; `Retry-After` says how long |
| 504 | the time was over |

## What is kept warm

An instance answers one call at a time and is then kept for the next. An idle
one ends after 15 minutes, or before that when all of them together hold more
than 1 GiB. One that failed is not used again.

- `--most [PACKAGE=]N`: calls of one package that run at once, 8 without it.
  Up to 64 more wait for their turn, and the next one gets a 503. All packages
  together run 64, or the largest `--most` when that is more.
- `--warm [PACKAGE=]N`: instances that are started before a call needs them
  and stay. None without it: a first call starts its own.
- `--clean PACKAGE`: every call gets an instance that has answered no other.
  With `--warm`, one is ready and waiting for it.

A package that fails three times in a row is paused for a second, and for
twice as long each time after that, up to a minute. An answer ends it. A call
that runs out of its time counts as a failure only when it had 20 seconds or
more: a caller in a hurry says nothing about the package.

A pack's compiled code is kept on disk between runs
(`gooey-host` `compiled`), so a restart does not compile it again.

### A pack saved already started

Some languages bring a runtime that has to start before the first call, and C#'s
takes far longer than the call. `wasmtime wizer` starts a pack while it is
built, runs some of its functions, and writes the pack as it then is, so that an
instance goes on from there.
[build.sh](../hosts/functions/build.sh) does it for C# and Go.
`componentize-qjs` and `componentize-py` do it themselves, and Rust has nothing
to start.

What a pack works out at its start is then the same in every instance: a random
number, the time, a seed, a secret. So are the runtime's own seeds, like the one
of Go's maps. Work such a thing out in the call. Run a
function that changes nothing, and expect other bytes, so another digest, from
each build.

### How fast

[One small pack in five languages](../hosts/functions/README.md), measured on
2026-12-27 with a release build on a Linux machine with 4 cores, by
[first-calls.py](../hosts/functions/first-calls.py): the time of a whole request
from a program on the same machine, over 20 restarts.

| Language | First call after a restart, median | The slowest of 20 | First call with `--warm 1`, median | Warm call, median |
|---|---|---|---|---|
| Rust | 0.30 ms | 1.28 ms | 0.19 ms | 0.17 ms |
| TypeScript | 0.61 ms | 1.12 ms | 0.36 ms | 0.21 ms |
| Go | 0.77 ms | 5.37 ms | 0.30 ms | 0.21 ms |
| C# | 0.78 ms | 1.42 ms | 0.35 ms | 0.25 ms |
| Python | 1.56 ms | 2.05 ms | 0.43 ms | 0.23 ms |

Not saved already started, C# took 20 ms and Go 1.5 ms. On a server with a
processor from 2013 that first call took 112 ms in C#, and 2.4 ms in Rust, 5.8
in TypeScript, 6.5 in Go and 11.4 in Python; the saved packs were not timed
there.

The traces say where a first call's time goes: into code that runs for the first
time, and into pages of memory touched for the first time, which are copied one
by one from the pack's image. In none of these five does the thread wait. So a
slower machine is slower at all of it, and `--warm 1`, which starts an instance
before the first call comes, takes away the start.

`gooey serve` itself was ready 0.3 s after its start with these five packs, and
7.7 s the first time, when it compiled them.

## Traces and metrics

They go to an [OpenTelemetry](https://opentelemetry.io) collector, by the
standard variables, and nowhere when none names one:

```console
$ OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318 gooey serve shout.gooey
```

They are sent over HTTP (`http/protobuf`), not gRPC. The service is `gooey`
unless `OTEL_SERVICE_NAME` or `OTEL_RESOURCE_ATTRIBUTES` says otherwise. If the
collector cannot be reached, `gooey` says so once and goes on answering.

**A trace of each call.** A request with a `traceparent` joins its caller's
trace. The call is one span, `PACKAGE/FUNCTION`, with `faas.coldstart` true
when an instance was started for it. Below it are its parts:

| Span | What it is |
|---|---|
| `wait` | the time until its turn, when it had to wait |
| `hand over` | until a thread has it |
| `start` | an instance is started, when none was idle |
| `check` | the pack checks the arguments. The first one runs the pack's code for the first time |
| `run` | the function, with a `call package` below it for each call to another pack |

On Linux, `start`, `check` and `run` say what their thread used:

- `gooey.cpu_time_us`: processor time, in microseconds. A part that took much longer was waiting. <!-- symbols: not-go gooey.cpu_time_us -->
- `gooey.page_faults`: pages of memory that it touched and that were not there yet. <!-- symbols: not-go gooey.page_faults -->

| Metric | What it counts |
|---|---|
| `faas.invocations`, `faas.errors`, `faas.timeouts` | calls that were answered, failed, or ran out of time |
| `faas.coldstarts` | calls that started an instance |
| `gooey.function.refused` | calls that did not run, by `gooey.reason`: `unknown`, `refused`, `busy`, `paused`, `waited`, `bad_arguments` <!-- symbols: not-go gooey.reason --> |
| `faas.invoke_duration`, `faas.init_duration`, `gooey.function.wait_duration` | seconds inside the function, to start an instance, and until the call's turn |
| `gooey.function.instances`, `gooey.function.waiting`, `gooey.node.memory` | instances by `gooey.state` (`idle`, `busy`), calls that wait, and bytes, as they are now |

A call that is stuck where its deadline cannot reach it is answered with a 504
two seconds after its time, and counted by how it ends. The spans of its parts
then end after the span of the request.

A panic of `gooey` itself in a call is answered with a 500, and is in
`faas.errors` with `crashed` as its `error.type`.

The function is in `faas.name`. No argument, no result and no name that only a
caller made up is in a trace or a metric.

## Who may call, and what a function may do

**Only programs on this machine.** Nothing here says who a caller is yet, so
`--listen` takes a loopback address and refuses any other; without it, that is
`127.0.0.1:7373`. Every user and program of the machine can call.

**No page in a browser.** Any site can make a browser on this machine send
requests to it, so a request with an `Origin` is refused, and so is one whose
`Host` is not this machine's own name or address, or that has a body which is
not sent as JSON.

**A function may do what the package was granted**, by the same `--allow` as
for a page ([grants](specs/2026-12-24-gooey-pack-grants.md)): `gooey serve
--allow gooey.dev/packs/env=env:HOME page.gooey`. A page with a `<Want>` is
asked about in the terminal, once. What it was allowed when it was opened does
not count here: then only you could have it do that, and now every user of the
machine can. Web requests are a caller like any other to
the policy, named `http`, and starting `gooey serve` grants them the packages
of the page.

A page in strict mode is served too: strict mode is about packs that call
packs.
