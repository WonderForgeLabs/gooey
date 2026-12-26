# A served page whose engine is in the page

**Issue:** [#813](https://github.com/WonderForgeLabs/gooey/issues/813)
**Date:** 2026-12-25
**Status:** decided.

## What was asked for

A `gooey.serve.v1` page needs a host that runs it: the engine is in the
host's process, and the browser asks for the tree
([web client](2026-12-24-serve-web-client.md)). The owner wants gooey pages
in a web app, and the same pages in its phone app, with the engine in the
browser as WebAssembly.

## What there is now

| Part | Where |
|---|---|
| What a program calls to serve its page | `serve/browser`: `browser.Serve`, `View.SetValues`, `browser.Get` |
| The transport that loads the program | `clients/web/gooey-react`, `src/wasm.ts`: `WasmProgram`, `wasmTransport` |
| A page to try it with | `serve/browser/sample`, and `npm run sample` in `clients/web/gooey-react` |

The program is an ordinary Go `main` for `GOOS=js GOARCH=wasm`. The page is
static files: the page's script, the program, and the `wasm_exec.js` of the
Go release that built it.

## Decisions

**Package `serve`, not the player.** The runner's player (`hosts/player`)
is a WASI component for wasmtime. It draws cells, and its page
(`hosts/web`) shows those cells in a window. A browser runs no component, so
it would have to be taken apart first, and what came out would be a grid of
characters on a phone. `serve` compiles for a browser with no change, and
its client draws the browser's own controls. The markup, the role set and
the renderer are then one thing, wherever the engine is.

**The transport is all that differs.** `gooey-react` had an interface for
what carries a surface, so this is a second implementation of it. A page
moves between a host and the browser with no change to its markup, because
both build it with `serve.Open`, sealed, from the same role set.

**`gooey.serve.v1` in the proto JSON mapping, written by hand.** The
messages are the contract's own, so there is no second one to keep. The
generated Go messages would bring the protobuf runtime, and with `grpc/web`
as it is the whole of gRPC. Measured on 2026-12-25 with Go 1.27.5 and
`-trimpath -ldflags="-s -w"`, brotli at quality 6 but for the first row,
which is at 11:

| The program | Size | With brotli |
|---|---|---|
| `grpc/cmd/webdemo` compiled for the browser: `ServeServer` and Connect | 31.2 MB | 4.8 MB |
| `serve/browser/sample` with one read through `net/http` | 15.3 MB | 3.2 MB |
| `serve/browser/sample` | 8.3 MB | 1.8 MB |

`grpc/browserwire_test.go` is what holds it to the contract: for every
server case of the conformance suite, and for the ops and values the suite
does not make, protojson reads the JSON back as the very message the gRPC
server sends.

**`browser.Get`, because of the same table.** `net/http` works in a browser,
over the page's fetch, and costs about as much again as the engine. A page
mostly reads JSON from its own origin, so there is a function for that and
no more. A program that needs the rest imports `net/http`.

**The program pushes, and nothing polls.** `View.SetValues` sends the diff at
once. After an act and after a `SetValues` alike, the view compares the tree
it has with the tree the page was sent, and sends the difference. It does
not pass on the ops that each call returns, because a command may call
`SetValues` while its act is under way, and the two then end in the other
order than they began.

**One program for many views.** A page that opens three surfaces loads one
program. Each view has its own session, its own goroutine, and a context
that ends when the page closes it.

**A crash is the end of every view of the program.** A panic in a Go program
ends the program. The page says so and offers a reload, and the next open
starts the program again. A page that cannot be loaded says that too.

**The control plane reaches an open page through the page (2026-12-26).**
`gooey.control.v1` changes an app that runs: its values, its markup. It needs
a `gooey.App` and a listener, and a program in a page has neither, so an open
page could only be changed by a new build. `serve.Session` now has the markup
verbs (`Markup`, `ValidateMarkup`, `SwapMarkup`, `PatchMarkup`), a view
answers requests with the contract's names, and `wasmTransport` returns them
as `transport.control`. New markup passes what `serve.Open` asks of the
host's own, the values and the program stay, and a refusal leaves the page as
it was. `SetProperty` sets text, numbers and booleans; a list is the
program's to set. Keys, pointers and screens are not there, because a served
page has none.

**No `eval`, one word in the policy.** A page with a
`Content-Security-Policy` needs `'wasm-unsafe-eval'` in its `script-src`. It
lets WebAssembly compile and does not allow `eval`. The browser test runs
under such a policy.

## Who is trusted

The host of a served page keeps its values and commands to itself, and the
browser gets the semantic tree. Here the visitor has all of it: the program,
the markup, the values and the commands are files their browser downloaded.
So a program in the page has the visitor's rights and no others. What
decides who may do what stays on a server that checks each call, as it is
for any script on a page. Put nothing secret in a program.

The session is sealed as it is on a host. That still matters for a program
that is given markup from somewhere else: the markup reaches the `serve`
commands and the capabilities the page listed, and nothing more.

The control over an open page has no address and no global name: it is the
object that the page's own code got from `wasmTransport`. So the engine asks
nobody who they are, and the page decides whom it answers. What it hands on
is worth a decision. Whoever has it can make the page say anything to the
person who looks at it, and can put any of the page's commands on any button,
under any words. It gives no right that the page's own scripts did not have,
and a page opened again is the program's own.

## When to use which

| | Engine on a host | Engine in the page |
|---|---|---|
| Needs a process that runs the page | yes | no, only files |
| The first page | small | about 2 MB more to download, once |
| A click | a round trip | a function call |
| Somebody else, an agent or a second device, on the same page | yes, the state is on the host | only if the page passes its `control` on to them |
| A notification with no page open | yes | no |
| Values the visitor may not see | possible | not possible |

## Limits

- Each view holds its state in the page. A reload starts anew, unless the
  program keeps something itself. It also undoes what `control` changed.
- A value that `control` sets lasts until the program sets it again.
- The engine runs on the page's one thread, so a command that computes for
  long holds up the page. One that waits, for a read say, does not.
- WASM packs (`<Gooey.Packages>`) do not run here. The host that runs them
  is `gooey-host`, on wasmtime. Served markup takes no packages anyway.
- The player still does not run in a browser.

## Tests

`serve/browser/view_test.go` drives a view natively, under the race
detector. `clients/web/gooey-react/test/wasm.test.tsx` runs the compiled
sample in Node against the real transport and renderer, and
`test/wasm.browser.ts` does it in Chrome, from a server that only sends
files. `gooey.TestTheBrowserProgramCompiles` compiles it from the root
suite.
