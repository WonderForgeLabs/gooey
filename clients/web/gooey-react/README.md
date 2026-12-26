# gooey-react

Draws a `gooey.serve.v1` surface in a browser, with React 19. The app runs
on its server, or in the page itself as WebAssembly; this holds the semantic
tree, draws each node with an ordinary element, and sends back what the
person does. It has no markup parser, no bindings and no property graph.

A Go host needs none of this directory: the page built from it is in
`grpc/web`, embedded (`web.Handler`). Use the library for a page of your
own:

```tsx
import { connectTransport, Gooey } from "@wonderforgelabs/gooey-react";
import "@wonderforgelabs/gooey-react/gooey.css";

const transport = connectTransport({ surface: "status", baseUrl: "/api" }); // web.RPC is under /api

<Gooey
  transport={transport}
  capabilities={{ nfc: async (fn, args) => readTag(args) }}
  image={(ref) => `/blobs/${encodeURIComponent(ref.name)}`}
/>
```

- `transport` carries the surface. `connectTransport` is the one for HTTP,
  and `wasmTransport` the one for an app in the page (below);
  `src/transport.ts` is the interface for another.
- `capabilities` are what the page can do for the markup. The server hears
  their names and refuses markup that needs another.
- The look is `--gooey-*` CSS properties, listed at the top of
  `src/gooey.css`. The role set's style tokens are five of them;
  `success`, `warn` and `fault` also draw a sign.
- A `notification` surface draws as a toast, a `sheet` as a card to close.

## An app in the page

A Go program that calls `browser.Serve` (`serve/browser`) runs in the page,
with no server behind it:

```tsx
import { Gooey, WasmProgram, wasmTransport } from "@wonderforgelabs/gooey-react";

// Once for the page: every surface of the program runs in it.
const program = new WasmProgram({ wasm: "/app.wasm", exec: () => import("./wasm_exec.js") });
const transport = wasmTransport({ surface: "status", program });
```

Build the program with `GOOS=js GOARCH=wasm go build`, and take
`wasm_exec.js` from the same Go release (`$(go env GOROOT)/lib/wasm`). Serve
the program as `application/wasm`, compressed. A page with a
Content-Security-Policy needs `'wasm-unsafe-eval'` in its `script-src`.
`npm run sample` builds a whole page into `dist/sample`, to look at with any
file server. When to run an app here and when on a host is in
`docs/specs/2026-12-25-serve-in-the-page.md`.

### Changing it while it is open

`transport.control` is gooey's control plane for that page, with the names of
`gooey.control.v1`. The program runs on, and what the person typed stays:

```ts
await transport.control.patchMarkup("Title",
  `<Gooey xmlns="wonderforge.io/gooey/2026"><Text Name="Title">Changed while it is open</Text></Gooey>`);
```

`getMarkup` and `listValues` read; `setProperty`, `patchMarkup` and
`swapMarkup` change; `validateMarkup` says beforehand what would be refused.
Opening the page again undoes it all. Nothing outside the page can reach
`control` unless your code passes it on, and whoever has it can say anything
to the person who looks at the page, so ask who they are first. The sample
puts it on `globalThis.gooey`, to try from the browser's console.

## Getting it

Each version is a release of this repository, `gooey-react-v<version>`, with
the npm tarball and its SHA-256. No registry and no token is needed, so a
fork's CI can install it:

```sh
pnpm add https://github.com/WonderForgeLabs/gooey/releases/download/gooey-react-v0.2.0/wonderforgelabs-gooey-react-0.2.0.tgz
```

The lockfile keeps the tarball's hash. React is a peer dependency.

To release, raise `version` in `package.json` (and run `npm install` for the
lockfile) in the pull request that changes the library.
`.github/workflows/release-gooey-react.yml` makes the release when it lands
on `main`, and leaves a version that is released alone.

The decision record is `docs/specs/2026-12-24-serve-web-client.md`.

## Working on it

Needs Node 22.22 or 24.

```sh
npm ci
npm test            # types, the conformance suite, the unit tests; needs Go
npm run build       # writes grpc/web/page: commit it with the change
(cd ../../../grpc && go build -o /tmp/webdemo ./cmd/webdemo)   # after the build: it embeds the page
GOOEY_CHROME=$(command -v google-chrome) GOOEY_WEBDEMO=/tmp/webdemo npm run test:browser
```

`GOOEY_SHOTS=<directory>` makes the browser tests leave pictures there.
After `buf generate`, run `npm ci` again: npm copies the generated client
in `clients/ts/connect` here when it installs.
