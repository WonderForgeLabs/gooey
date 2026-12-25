# A browser client for gooey.serve.v1, and the HTTP side it calls

**Issue:** [#600](https://github.com/WonderForgeLabs/gooey/issues/600)
**Date:** 2026-12-24
**Status:** decided.

## What was asked for

A Go program on a server has a page: markup and values. An ordinary
browser opens it, on a computer or a phone, and draws the text, the bars
and the controls itself. The program keeps running where it is. The
browser holds the semantic tree and nothing else.

Two things were missing. `gooey.serve.v1`
([contract](2026-12-19-serve-contract.md)) had no client that draws, and
no way for a browser to call it: the reference server speaks gRPC, which a
page cannot.

## What there is now

| Part | Where |
|---|---|
| The calls over HTTP, and the page | `grpc/web`: `web.RPC` and `web.Handler` |
| The renderer, a React 19 library | `clients/web/gooey-react` |
| A host to try it with | `grpc/cmd/webdemo` |

A host mounts one handler per page, behind its own login:

```go
srv := grpc.NewServeServer(resolve, authorize)
page := web.Handler(srv, web.Page{Surface: "status", Title: "Status"})
mux.Handle("/status/", login(http.StripPrefix("/status", page)))
```

A host with a React page of its own mounts `web.RPC(srv)` alone and uses
the library.

## Decisions

**The Connect protocol, on plain `net/http`.** `connect-go` answers
Connect, gRPC-Web and gRPC on the same paths, so one handler serves a
browser and any gRPC client. It was in the tree's `vendor/` already, for
buf. It is a requirement of the `grpc` module only, where grpc-go is.
The three handlers are written by hand over the generated messages: a
second code generator would save three lines.

**No login here.** The handler is an `http.Handler`, so a login check
wraps it, and a call's context is the request's, so `authorize` reads who
is asking from there. gooey has no token of its own for this: that is the
runner's `--serve` endpoint, a different thing
([runner design](2026-12-21-gooey-runner-design.md), section 4.4).

**Another origin's page is refused.** The login in front is usually a
cookie, and a browser sends it whoever asks. `web.RPC` therefore wraps
the calls in `http.CrossOriginProtection`. A client that is no browser
sends neither header it looks at, and passes.

**A login that ends is told apart from a server that is gone.** A login
proxy answers a signed-out call with a redirect to another origin. The
page does not follow it. It stops asking, says so, and offers a reload,
which is what signs a person in.

**The built page is committed**, in `grpc/web/page`, and embedded. The
served-UI design ships the libraries as release assets
([#602](https://github.com/WonderForgeLabs/gooey/issues/602)), and that
stays right for a host with its own frontend build. A Go host has none:
`go get` is all it does, so what it embeds has to be in the module. CI
builds the page again and fails on a difference, as it does for the
generated clients. The cost: a pull request that moves one of the page's
dependencies, Dependabot's included, is red until somebody runs
`npm run build` in `clients/web/gooey-react` and commits the result.

**The page polls.** `ServeService` has no streaming call. The transport
asks `Get` for what changed since its revision, every two seconds. An
act's answer carries its own diff, so it needs no question after it. A
page nobody looks at asks nothing. The poll is inside the transport, so a streaming
call added later changes no renderer. One loop makes every call, one at a
time, so answers arrive in revision order and a diff always fits.

**The transport interface has one more callback than the runner design's.**
Section 4.5 there gives `open(hello, onTree)`, `act` and `close`. A status
page that quietly shows ten-minute-old values is worse than none, and an
interface that only delivers trees cannot say that it stopped. So `open`
takes an optional `onNotice`: a session started, the server answered, it
does not answer, it never will, an act was not done. And `onTree` returns
whether the tree fitted, so that a renderer which cannot apply a diff gets
a snapshot from the same session.

**An act is never sent twice, and never kept for later.** When an answer
does not come, the page says that the act may not have gone through. While
it is not connected, it refuses to act. A button pressed into a dead
connection must not fire when the connection is back.

**A client that cannot draw a role draws nothing**, as the conformance
suite asks, and names the role.

## How it draws

- Each node is one element, or a small group, with its id in
  `data-gooey-id`. The controls are the browser's own: radio buttons for a
  `choice`, a checkbox for a `check`, a text input for a `field`.
- A `list` nobody can act on is a `ul`. One whose rows can be picked or
  run is an ARIA grid of one column, because a `listbox` may hold no
  button and a row may.
- A `field` keeps its own text while a person types, and sends it on a
  pause of 300 ms, on Enter, on leaving the field, and before any command.
- `TextBox` and `Segmented` report no name. The text just before one is
  its label, which is what a person who looks reads. Its markup `Name` is
  the last resort.
- `Tabs` with no `Selected` binding has no act that turns it, and the tree
  holds every tab's content. The page turns it by itself.
- A cell of the terminal is `1ch` in a column's width and half a rem in a
  gap. A grid that needs more than 36 cells, or that has two columns
  sharing the width, is taken apart on a phone: a sharing cell gets a
  line, and the narrow ones follow it.
- The first text of a page is drawn as its title. This is the page's
  stylesheet, not the library's: the role set has no heading.
- The five style tokens are CSS properties. `success`, `warn` and `fault`
  also have a sign and a spoken word, so color is never all there is
  ([role set v2](2026-12-24-role-set-v2.md)).

## Limits

- Images: the library takes a function that turns a reference into an
  address. The page of `web.Handler` has none, and shows an image's name.
- A value the host changes by itself (`ServeServer.SetValues`,
  [contract](2026-12-19-serve-contract.md)) shows at the page's next
  question, so up to two seconds later.
- Each open page is a session, and a surface holds
  `DefaultMaxSessionsPerSurface` of them. Past that, the oldest is dropped
  and opens again, no more often than every five seconds. A page many
  people watch needs `WithMaxSessionsPerSurface`.
- `clients/web/gooey-react` is a release asset of this repository since
  2026-12-25 (its README, "Getting it"). `Gooey.Maui`, the other half of
  #602, does not exist yet.

## Tests

`grpc/web/web_test.go`: `TestABrowserOpensReadsAndActs`,
`TestErrorsKeepTheirCodeAndNoHostDetail`,
`TestAnotherOriginsPageIsRefused`, `TestARequestHasALimit`,
`TestThePageNamesItsSurfaceAndIsLockedDown` and
`TestAnAssetIsSentOnceWhileItIsTheSame`.

`clients/web/gooey-react/test`: `conformance.test.tsx` runs the client
half of the conformance suite against the drawn DOM, `gooey.test.tsx` and
`connect.test.ts` cover the drawing and the transport, and
`page.browser.ts` drives the built page in Chrome against `webdemo`, at a
computer's and a phone's width. CI's `contract` job runs them all.
