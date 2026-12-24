# gooey-react

Draws a `gooey.serve.v1` surface in a browser, with React 19. The app runs
on its server; this holds the semantic tree, draws each node with an
ordinary element, and sends back what the person does. It has no markup
parser, no bindings and no property graph.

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

- `transport` carries the surface. `connectTransport` is the one for HTTP;
  `src/transport.ts` is the interface for another.
- `capabilities` are what the page can do for the markup. The server hears
  their names and refuses markup that needs another.
- The look is `--gooey-*` CSS properties, listed at the top of
  `src/gooey.css`. The role set's style tokens are five of them;
  `success`, `warn` and `fault` also draw a sign.
- A `notification` surface draws as a toast, a `sheet` as a card to close.

The package is not published yet
([#602](https://github.com/WonderForgeLabs/gooey/issues/602)). The decision
record is `docs/specs/2026-12-24-serve-web-client.md`.

## Working on it

Needs Node 22.22 or 24.

```sh
npm ci
npm test            # types, the conformance suite, the unit tests
npm run build       # writes grpc/web/page: commit it with the change
(cd ../../../grpc && go build -o /tmp/webdemo ./cmd/webdemo)   # after the build: it embeds the page
GOOEY_CHROME=$(command -v google-chrome) GOOEY_WEBDEMO=/tmp/webdemo npm run test:browser
```

`GOOEY_SHOTS=<directory>` makes the browser tests leave pictures there.
After `buf generate`, run `npm ci` again: npm copies the generated client
in `clients/ts/connect` here when it installs.
