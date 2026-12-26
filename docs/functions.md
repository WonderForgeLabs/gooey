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
(`wait`), started an instance (`start`) and ran (`run`).

A call has 30 seconds, or what its `Gooey-Timeout-Ms` header says, up to 60
seconds, waiting included. A client that goes away does not stop its call.
When gooey is stopped, the calls that run have five seconds to end, and the
programs they started end with it.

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
| 502 | the function broke: a trap, too much fuel or memory, a result too large |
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
twice as long each time after that, up to a minute. An answer ends it.

A pack's compiled code is kept on disk between runs
(`gooey-host` `compiled`), so a restart does not compile it again.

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
