# Gooey pack registry: pull packs from a Gooey server

Status: built, in [PR #682](https://github.com/WonderForgeLabs/gooey/pull/682)
(the owner approved the design on 2026-12-22).
Parent: [packages and WASM functions](2026-12-21-packages-and-wasm-functions.md)
(identifier forms, "adopted, not built"); builds on
[packs as WASM packages](2026-12-21-gooey-packs-wasm.md) (milestone 1,
where `Source` is a file beside the document).

## Intent

A document names a pack that lives on a Gooey server, and `gooey` pulls
it, checks it and runs it, with no copy step by hand. The owner chose the
first form (2026-12-22): "gooey server first. no auth.", "with oras".

## Goals

- `<Package Id="acme:str" Mode="wasm" Source="gooey://packs.lan/acme/str"
  Digest="sha256:…"/>` loads the pack from that server.
- A Gooey server serves packs over the OCI distribution API, so ORAS
  (and any OCI tool) can publish to its store and read from it.
- `gooey pull gooey://host/name:tag` fetches a pack into the cache and
  prints the `Digest` line to paste into a document.
- Pulled packs are cached by digest and work offline.

## Non-goals (this milestone)

- Authentication of any kind. Gooey sends no user's credentials, ever. A
  public registry's guest token (Ruling 5) names no one.
- Pushing over HTTP. The server is read-only on the network.
- `oci://`, `https://` sources, wasm-pkg
  names and `.well-known` discovery, signatures (cosign, Notation): later,
  behind the same resolver.
- Component packages (controls, includes): later, same path.

## Anti-goals

- A document that runs code its author did not pin. The `Digest` stays
  required; a tag in `Source` is refused.
- A network fetch from the player or from a pack. Only the host fetches.
- A server that accepts writes from the network without auth.
- A request to a host the document does not name. A redirect off the
  `Source`'s own origin is a load error, never followed. The one exception
  is Ruling 5's: GitHub's download host, for a `Source` on `ghcr.io`.

## Approaches considered

1. **Gooey server speaking the OCI distribution API, ORAS tooling**
   (chosen by the owner). Packs are OCI artifacts; one layer, the
   component, whose digest is the document's `Digest`. Publishing uses
   `oras` against the server's on-disk OCI layouts. Any OCI client can
   read it, so the same client later reads ghcr.io.
2. A bespoke `GET /packs/<sha256>` endpoint. Simpler, but no tool can
   publish to it and nothing carries over to standard registries.
3. Standard registries first through wasm-pkg-client. Deferred by the
   owner.

## Design

### The document

- `Source` gains one form beside the relative path:
  `gooey://<host>[:<port>]/<name>`, where `<host>` is a DNS name or an IP
  literal, and `<name>` is an OCI repository name (lowercase
  `[a-z0-9]+([._-][a-z0-9]+)*` segments joined by `/`). No userinfo,
  query, fragment, tag (`:tag`) or digest (`@sha256:…`) in it: the
  `Digest` attribute is the pin, and there is one place for it.
- Markup checks the form statically (§6.1 of the packs spec gains it);
  every other `Source` with a scheme stays refused.
- The player passes a `gooey://` `Source` to `gooey:host/packs.load`
  unchanged; it joins only a relative `Source` to the document's
  directory (`path.Join` would turn `gooey://h/a` into `gooey:/h/a`).
  So `load`'s `source` is a path under the player's root or a `gooey://`
  URL, and the host checks the URL's form again.

### Fetching (the Rust host)

- The digest pins the component's bytes, as in milestone 1. The host
  fetches the blob directly: `GET /v2/<name>/blobs/<Digest>`. No
  manifest is read on the load path, so a manifest cannot redirect the
  host to other bytes.
- Client: the ORAS project's Rust `oci-client` crate, anonymous only.
- Transport: `https` by default. `http` only for a loopback host, or for
  a host the user lists in `GOOEY_INSECURE_REGISTRIES` (comma-separated
  `host[:port]`). Redirects (Ruling 3, 2026-12-22): at most 5, and only
  on the `Source`'s own origin: the same scheme, host and port, a default
  port filled in. A redirect to any other origin is a load error. No
  credential is resent: the host adds none.
- **Public registries (Ruling 5, 2026-12-24; the owner: "Use ghcr?").**
  GitHub's registry serves a public package to anyone, but in two steps
  that the rules above refuse: it answers 401 until the client sends a
  token that it gives any guest, and it redirects a blob request to
  another host. `PackPolicy::public_registries` lists the registries that
  get two exceptions, by default `ghcr.io` with the download host
  `pkg-containers.githubusercontent.com`, and an embedder may empty it:
  - After a 401 with a `WWW-Authenticate: Bearer` challenge, the host asks
    the challenge's realm for a token, once per fetch or pull. The realm
    must be on the `Source`'s own origin. The request carries the
    challenge's `service` and the scope `repository:<name>:pull`, which the
    host writes itself, and nothing about the user. The answer is read up
    to 64 KiB. The token goes to the `Source`'s origin only.
  - A blob request, and no other, may be redirected to the download host,
    over the same scheme. The five redirects count as before.

  The digest decides as before: the bytes must equal `Digest`, wherever
  they came from. A package that is not public ends as a 401 does. The
  exceptions are per registry, not for any host that sends a challenge,
  so that a document's `Source` still cannot make `gooey` ask a third host
  for anything.
- Bounds: the download stops past `component_bytes` (a
  `Content-Length` over it is refused before reading); 10 s to connect,
  60 s in all; the bytes are hashed as they arrive and must equal
  `Digest`, or nothing is cached.
- Cache: `<user cache dir>/gooey/packs/sha256/<hex>`, written to a
  temporary file and renamed after the digest matched. A load reads the
  cache through milestone 1's steps 5–7 against the cache root (inside it,
  a regular file, the size cap, the digest) every time,
  so a corrupted cache entry is refetched, not run.
- Pack stores (#832, 2026-12-26): local first, then remote.
  `PackPolicy::stores` is a list of read-only directories laid out as the
  cache is (`sha256/<hex>`), for packs that ship with a machine. The host
  looks for a `gooey://` source in each store in order, then in the cache,
  then on the server. The digest decides in a store too: an entry with
  other bytes is not run, not removed and not fatal, and the load goes on.
  Nothing is written to a store. `gooey` fills the list from
  `GOOEY_PACK_STORES`, separated as `PATH` is; a relative directory is left
  out. A store does not need `Source`'s server to exist, and a page is the
  same whether its packs came with the machine or not.
- `GOOEY_OFFLINE=1` (and `gooey --offline`) uses the stores and the cache
  only; a miss is a load error naming the `Source`.
- Policy: `PackPolicy` gains `remote` (default `false`); the `gooey`
  binary sets it `true`. An embedder opts in. It also gains `offline`,
  `insecure_registries` and `cache_dir`, and `PackLimits` gains the two
  fetch timeouts. The `gooey` binary fills them from `--offline`,
  `GOOEY_OFFLINE` and `GOOEY_INSECURE_REGISTRIES`; `gooey-host` reads no
  `GOOEY_*` variable; with `cache_dir` `None` it asks `dirs::cache_dir`, which
  reads `XDG_CACHE_HOME` and `HOME` on Linux. Its tests set `cache_dir` and
  every other field directly.
- A 401 or 403 is a load error: "<Source>: the server asks for
  credentials; gooey sends none". For a public registry it is one after
  the guest token was refused, or did not suffice.
- Load-error rows (§6.2 host table) for: bad URL form, refused scheme or
  insecure host, connect or TLS failure, HTTP status, too large, digest
  mismatch (the existing row), timeout, offline miss, a fetch that cannot
  start, a redirect to another origin, a host the client would rewrite
  (call 5), and a cache that cannot be written or read.
- What a document can cause: on a cache miss, `gooey` sends a `GET` of
  `/v2/<name>/blobs/<digest>` (no body, no credentials) to the host its
  `Source` names: any https host, or a loopback or
  `GOOEY_INSECURE_REGISTRIES` host over http. That server may redirect it
  up to 5 times, on the same origin only, so a document reaches only the
  host it names (and, for `ghcr.io`, GitHub's download host). Nothing of
  the answer reaches the document. An embedder that does not want this
  leaves `PackPolicy::remote` false.

### `gooey pull`

- `gooey pull gooey://host/name:tag` (or `@sha256:…`) reads the
  manifest, takes the single layer whose media type is
  `application/vnd.gooey.pack.v1+wasm` (or `application/wasm`), fetches
  and caches it under the same bounds, and prints
  `Source="gooey://host/name" Digest="sha256:…"`. The tag is read here
  only, by a person, never on the load path.
- A pull always reads the server: `GOOEY_OFFLINE` does not apply to it.
  It takes `GOOEY_INSECURE_REGISTRIES` as a load does.

`gooey pull`'s errors go to stderr as `gooey: <message>`, and it exits
1. `<arg>` is the reference as given. The fetch rows of the packs spec's
§6.2 host table apply with `<source>` = `<arg>`
([packs spec](2026-12-21-gooey-packs-wasm.md) §6.2), and a status row on
the manifest request ends `for <tag or digest>`. Its own rows:

| Input | Message |
|---|---|
| The pack layer's bytes differ from its digest | `<arg> has digest <actual>; the manifest says <declared>` |
| oci-client's `validate_digest` fails against the `@sha256:` reference or against `Docker-Content-Digest` (`oci_client::errors::DigestError::VerificationError { expected, actual }`; for a tag, `<declared>` is the server's `Docker-Content-Digest`, call 12) | `<arg>: the manifest has digest <actual>; the reference says <declared>` |
| Any other `oci_client::errors::DigestError` from the manifest response | `<arg>: the server's Docker-Content-Digest for <tag> does not parse: <error>` |
| A manifest over `MANIFEST_BYTES` | `<arg>: the manifest is more than 4194304 bytes` |
| A manifest that is not JSON of an image manifest | `<arg>: the manifest does not parse: <error>` |
| An image index: a `mediaType` of `application/vnd.oci.image.index.v1+json` or `application/vnd.docker.distribution.manifest.list.v2+json`, or a `manifests` member | `<arg>: the manifest is an image index; gooey pull takes a manifest with one pack layer` |
| No layer of either pack media type | `<arg>: the manifest has no layer of type application/vnd.gooey.pack.v1+wasm or application/wasm; its layers are: <media types joined by ", ", or none>` |
| More than one pack layer | `<arg>: the manifest has <n> pack layers; gooey pull takes one` |
| The pack layer's digest is not sha256 | `<arg>: the pack layer's digest <d> is not sha256: and 64 lowercase hex digits` |

A malformed reference is a usage error, and `gooey pull` exits 2:
`<arg> is not gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>`.
The host and name are as in "The document"; a tag is
`[A-Za-z0-9_][A-Za-z0-9._-]{0,127}`.

### The server (Go)

- A Go `http.Handler`, `registry.Handler(root string)`, that serves the
  read-only OCI distribution API from `<root>/<name>/`, each an OCI image
  layout (what `oras push --oci-layout` writes): `GET`/`HEAD` on
  `/v2/`, `/v2/<name>/manifests/<tag|digest>`,
  `/v2/<name>/blobs/<digest>`, and `/v2/<name>/tags/list`. Built on
  `oras-go` v2's OCI layout store. Every other method is 405.
- Any Gooey server can mount it at `/v2/`; a small `gooey-registry`
  command serves a directory on its own.
- Publishing: `oras push --oci-layout <root>/<name>:<tag>
  pack.wasm:application/vnd.gooey.pack.v1+wasm` on the server's machine.
- It checks names and digests before touching the disk (no `..`, no
  absolute paths, the layout's own index decides what exists), sets
  `Docker-Distribution-API-Version: registry/2.0`, and sends no CORS.
- A name is at most 255 bytes (the distribution clients' limit) and 16
  segments; a longer one is 400 `NAME_INVALID` (Task 1 review,
  2026-12-22: an uncapped name made the prefix walk take seconds).

## Tests that prove it

- A Go test serves a temp layout with the handler; `oras` (the Go
  library) pulls from it; path-traversal names and bad digests get 400/404.
- Rust: an in-process server (the Go handler's fixture layout served by a
  small Rust test server, or the Go binary started by the test) serves a
  pack; the parity page loads `str` from `gooey://127.0.0.1:<port>/…`
  and renders the same golden; a wrong digest, an oversize blob, a 401,
  a redirect to another origin, a timeout and an offline miss each give
  their row.
- The cache: a corrupted entry is refetched; offline uses a good entry.

## Calls made for the builder (the controller's, 2026-12-22; correct any)

Checked against the libraries: `oci-client` 0.20 (rustls by default;
`pull_blob_stream` returns a `SizedStream` with `content_length` and a
digest-verifying stream; no size cap, no total timeout, no redirect
setting; `new_with_transport` takes a custom transport), and oras-go v2's
`oci.ReadOnlyStore` (`NewFromFS`: `Fetch`, `Exists`, `Resolve`, `Tags`).

1. **Transport.** `oci-client` through `new_with_transport`, with a
   reqwest client whose redirect policy is the rule above (at most 5, on
   the `Source`'s own origin only, Ruling 3; it sees each hop's URL). Used on both the load path and `gooey pull`.
2. **Size cap.** Host code: refuse a `content_length` over
   `component_bytes` before reading, count bytes while streaming into the
   cache's temporary file, abort past the cap. The descriptor passed to
   `pull_blob_stream` carries the digest; its size is not trusted. The sha2
   digest must equal `Digest` before the rename, and the load then reads
   the cached file through milestone 1's steps 5–7 against the cache
   root, so the bytes hashed are the bytes compiled. The host hashes the
   bytes itself (sha2) as they arrive: `oci-client` reports a mismatch as
   an `io::Error` around `oci_client::errors::DigestError`, which compares
   against the `Docker-Content-Digest` header too; the host does not read
   it. The transport removes that header from every blob response, so a
   server's wrong or malformed header neither fails a good download nor
   decides a bad one. The transport marks a response body that
   ended, so a mismatch at the end is told from a download that broke
   off.
3. **Timeouts.** `connect_timeout` 10 s, and a `tokio::time::timeout` of
   60 s around each whole fetch, on the load path and in `gooey pull`.
4. **Insecure hosts.** `GOOEY_INSECURE_REGISTRIES` entries are
   `host[:port]`; one without a port matches any port. Loopback is
   `localhost`, `127.0.0.0/8` and `::1`. The client's protocol is
   `HttpsExcept` with the source's host when it qualifies.
5. **References.** Built with `Reference::with_digest(registry, repo,
   digest)` from the parsed `gooey://` URL, never by parsing a string, so
   no Docker Hub defaulting applies. IPv6 literals in brackets are
   allowed and tested once. `oci-client`'s `resolve_registry` would send
   a `docker.io` host's requests to `index.docker.io`, so the host refuses
   a `Source` whose `resolve_registry()` differs from its `host[:port]`,
   before any cache read or request (Ruling 4, 2026-12-22). The resolved
   host then always equals the `Source`'s, and the transport's origin
   check and the redirect row's `<origin>` name that host.
6. **No credentials.** `auth()` is never called; a 401 or 403 is the load
   error above, and `oci-client` fetches no token from a
   `WWW-Authenticate` realm (a public registry's guest token is the
   transport's own request, Ruling 5). Not calling `auth()` is not enough
   for that: in `oci-client` 0.20, `pull_manifest_raw` stores the
   `RegistryAuth` it is given, even `Anonymous`, and with one stored,
   `RequestBuilder::send` answers a 401's bearer challenge with a token
   request (read in its `client/request.rs` and `client/auth.rs`). So the
   transport turns a 401 or 403 into an error before `oci-client` sees the
   response, and refuses a request that carries `oci-client`'s
   `NoRedirect` extension (a token request) or that goes to another origin
   than the source's.
7. **Digests.** `sha256` only, as milestone 1's markup already requires;
   the server refuses any other algorithm with 400.
8. **`gooey pull`.** An image index is refused (naming it); exactly one
   layer must have one of the two media types, else an error lists what
   the manifest holds; the config blob is ignored; a manifest over 4 MiB
   is refused.
9. **Cache.** The OS user cache directory (`dirs::cache_dir`:
   `~/.cache` on Linux, `~/Library/Caches` on macOS, `%LOCALAPPDATA%` on
   Windows), then `gooey/packs/sha256/<hex>`. Two processes fetching one
   digest each write their own temporary file and rename; the content is
   the same, so the last rename is harmless. On Windows a rename onto an
   entry another process holds open fails; the fetch then succeeds when
   the entry reads back with `Digest`, and is the cache-write error
   otherwise. No eviction in this milestone.
10. **Server.** A name maps to nested directories under the root and
    resolves only to a directory holding an `oci-layout` file; a name
    that crosses into or past a layout is 404. The store is opened per
    request (or reopened when `index.json` changes), so an `oras push`
    shows up without a restart. A blob is served only if a manifest
    reachable from that layout's `index.json` names it (config, a layer,
    or the manifest itself). Responses carry `Content-Length`,
    `Docker-Content-Digest` and the manifest's media type
    (`application/octet-stream` for blobs). No `Range` support.
    `tags/list` honours `n` and `last`. `GET /v2/` answers 200 `{}`.
11. **Proof of the wire format.** The Rust tests serve fixture blobs
    from a small in-test HTTP server (no Go build needed). The Go tests
    pull from the handler with oras-go. One CI step starts the Go
    `gooey-registry` on a fixture layout and runs the Rust `gooey pull`
    and a `gooey --check` of a page that names it.
12. **A manifest's digest header** (contract reviews 1 and 2,
    2026-12-22). Blob responses lose `Docker-Content-Digest`, and so does
    the manifest response of a pull by digest. On a pull by digest,
    `oci-client` checks the manifest against the `@sha256:` reference; on
    a pull by tag, against the server's `Docker-Content-Digest`. A
    mismatch, or a header that does not parse, fails the pull with
    `gooey pull`'s manifest-digest rows.

## Left to the builder

- The exact `oci-client` version (rustls stays its TLS backend, so the
  binaries stay standalone). The plan
  (`docs/plans/2026-12-22-gooey-pack-registry.md`) takes 0.20 with
  rustls on `ring`: reqwest 0.13's `rustls` feature brings `aws-lc-rs`,
  whose build under the `gooey-binaries` cross-build is not measured,
  and `rustls-no-provider` with `ring` keeps the C compiler Zig
  already provides as the only native build.
- Whether `gooey-registry` is its own module under `cmd/` or a
  subcommand of an existing Gooey server binary.
- Exact message wording, written into the packs spec's §6.2 table in the
  same style as its rows.
