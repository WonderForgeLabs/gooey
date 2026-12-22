# Gooey pack registry (pull packs from a Gooey server) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A document's `<Package Source="gooey://host/name" Digest="sha256:…">` loads its pack from a Gooey server that speaks the read-only OCI distribution API, through a digest-keyed cache that works offline, and `gooey pull` prints the line to paste.

**Architecture:** A Go `http.Handler` in a new nested module (`hosts/registry`) serves `oras push --oci-layout` layouts read-only, with a `gooey-registry` command. Markup and the player accept the `gooey://` form and pass it to the host unchanged. `gooey-host` gains `hosts/rust/gooey-host/src/remote.rs`: the URL form, an `oci-client` client over its own reqwest transport (redirect rule, no credentials, status and size faults), and the cache. The pack load reads the cache through milestone 1's steps 5–7 and fetches on a miss. The `gooey` binary turns it on, reads the environment, and adds `gooey pull` and `--offline`.

**Tech Stack:** Go 1.27.1 or later (measured with 1.27.5), oras-go v2.7.1, Rust 1.100.1, oci-client 0.20.0, reqwest 0.13 (rustls on ring), tokio 1, dirs 7, the oras CLI v1.5.0 (CI only).

**Spec:** `docs/specs/2026-12-22-gooey-pack-registry.md` (the design and its "Calls made for the builder", binding). It builds on `docs/specs/2026-12-21-gooey-packs-wasm.md` (§5 WIT, §6.1, §6.2, §7.1, §7.2, §8.4), which Task 0 extends; executors read all three.

Versions, checked 2026-12-22: crates.io's API (`/api/v1/crates/<name>`) gave `max_stable_version` oci-client 0.20.0, reqwest 0.13.5, tokio 1.55.0, dirs 7.0.0, tower 0.5.3, http 1.6.0, rustls 0.23.49, oci-spec 0.10.0; proxy.golang.org's `oras.land/oras-go/v2/@latest` gave v2.7.1 (its go.mod: `go 1.26.0`, x/sync v0.25.0); `gh release view -R oras-project/oras` gave v1.5.0, whose `oras_1.5.0_checksums.txt` lists `a3f9600ede822fa0eacc1160cb27243c1253f62cf2ddada7bebe203c551e6bb6` for `oras_1.5.0_linux_amd64.tar.gz` and `26a0cc897d9237b828c997b767d096798cdb46184183e20765d623edaf3eba95` for linux_arm64. The `oci-client` 0.20.0 source (the crate tarball) was read for `new_with_transport`, `transport::{Body, EffectiveUrl, NoRedirect}`, `pull_blob_stream`, `pull_manifest_raw`, `ClientProtocol::HttpsExcept` and `DigestError` (public as `oci_client::errors::DigestError`); reqwest 0.13.5's for `rustls-no-provider` (it takes `CryptoProvider::get_default()`); oras-go v2.7.1's for `oci.NewFromFS` (its `Resolve` of a digest falls back to any blob file, so reachability is the handler's own check).

## Global Constraints

- The contract is the three specs. A task that finds a surface wrong stops and reports; it does not change a surface another task consumes.
- File ownership is exclusive: only the task whose **Files** list names a file edits it, and a file two tasks list is edited in task order. Task 0 owns every shared file: both specs' text, `hosts/wit/packs.wit` and the bindings it regenerates, `go.work`, `go.work.sum`, `hosts/registry/go.mod`/`go.sum`, `hosts/rust/Cargo.toml`, both crates' `Cargo.toml`, `hosts/rust/Cargo.lock`, `markup/testdata/gooey-sources.json` and the Rust test server. One exception: Task 1 runs `go work vendor` after it deletes `hosts/registry/deps_test.go`, commits what that changes in `vendor/` (additions or removals), and checks that `(cd hosts/registry && go mod tidy) && git diff --exit-code hosts/registry/go.mod hosts/registry/go.sum` passes; its commit message says so.
- **This plan file is shared, and each task owns its own section and its own Review Focus subsection.** A section carrying the spec-tests "planned" marker names Go tests that do not exist yet; `gooey.TestNoMarkedSectionNamesALandedTest` fails as soon as one does. So in the commit that adds its tests, each task removes the marker from its own section and its Review Focus subsection. Each Go test name there is written qualified by its directory (`registry.`, `markup.`, `packs.`), in backticks, as `specclaims_test.go`'s `testFuncsUnder` matches them, except a test in `hosts/registry/cmd/gooey-registry/`, which is written unqualified (TestServeListensAndPrintsItsAddress): the guard's qualifier pattern takes no `-`. The names in the marked sections are already in that form, so deleting the marker line makes them live as they stand. Root `go test .` passes after every task. Each task deletes only its own marker line, not the blank lines around it, and edits only lines inside its own `### Task N` section and `### Review Focus rows: Task N` subsection. The later of Tasks 1 and 2 rebases on the earlier.
- No credentials, ever: no `Authorization` header, no token request, no `auth()` call. sha256 digests only. No proxy: the reqwest client is built with `.no_proxy()` and without reqwest's default features. TLS is rustls on `ring`: `aws-lc-rs` is not in the graph (`cargo tree -p gooey -i aws-lc-rs --target all` finds no package).
- `gooey-host` reads no `GOOEY_*` variable; with `cache_dir` `None` it asks `dirs::cache_dir`, which reads `XDG_CACHE_HOME` and `HOME` on Linux. Its tests set `cache_dir` and every other field directly. The `gooey` binary reads the `GOOEY_*` variables (Task 4).
- Rust files are cited by their full path (`hosts/rust/gooey-host/src/remote.rs`), never by a bare file name: `TestEveryCitedSymbolResolves` reads a backticked bare `packs` file name as a symbol of the Go package `packs`.
- Tools: `export PATH=$HOME/.cache/componentize-go/bin:$HOME/.local/go/bin:$HOME/go/bin:$HOME/.cargo/bin:$PATH GOTOOLCHAIN=go1.27.5`. Nothing machine-wide: no `go clean -cache`, no `pkill`, no install outside the task's scratch directory.
- Gooey's CLAUDE.md rules hold: `go vet ./...` and `go test ./...` at the root, the nested-module discovery loop, the Rust Verify block, no counts or line numbers in prose, cite a file and a symbol.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never amend.

## Review Focus

Inputs the spec implies and no test above them pins, most likely to bite first. Each task owns the rows in its subsection and makes them live in its own commit.

### Review Focus rows: Task 1

<!-- spec-tests: planned -->

- A publisher runs `oras push` while `gooey-registry` serves: the new tag and its blobs answer at once, with no restart: `registry.TestAPushShowsUpWithoutARestart`.

### Review Focus rows: Task 2

<!-- spec-tests: planned -->

- An author pastes `gooey://packs.lan/acme/str:v1` (a tag) or `…/acme/Str/`: the page fails at load with the shared case's reason, before any fetch: the `:v1`, `Acme` and trailing-slash rows of `markup.TestRemoteSourcesMatchTheSharedCases`.

### Review Focus rows: Task 3

Rust tests (not Go, so no marker):

- A server that sends no `Content-Length` (chunked) and more than `component_bytes`: the fetch stops at the cap and nothing is cached: `an_oversize_chunked_blob_stops_at_the_cap`.
- A warm cache with the server gone and `offline` off: the pack loads and no request is made: `a_cached_pack_loads_without_a_request`.
- A download that breaks off: the cache's `sha256` directory holds no file afterwards, and the next load fetches and succeeds: `a_broken_download_leaves_nothing_in_the_cache`.

---

## File structure

```
docs/specs/2026-12-21-gooey-packs-wasm.md   §5, §6.1, §6.2, §7.1, §7.2, §8.4 gain the remote form, rows and fields (Task 0)
docs/specs/2026-12-22-gooey-pack-registry.md  the pull rows (Task 0); Status (Task 6)
hosts/wit/packs.wit, hosts/player/wit/**     load's, invalid's and not-found's doc comments; regenerated bindings (Task 0)
markup/testdata/gooey-sources.json           the shared URL cases (Task 0)
go.work, go.work.sum, vendor/                + ./hosts/registry (Task 0); vendor/ re-vendored (Task 1)
hosts/registry/go.mod, go.sum, deps_test.go  the module, oras-go v2.7.1 (Task 0; Task 1 deletes deps_test.go)
hosts/registry/registry.go, registry_test.go the handler (Task 0 stub, Task 1)
hosts/registry/cmd/gooey-registry/           the command (Task 1)
.gitignore                                   the generated binaries block (Task 1)
markup/packages.go, markup/packages_test.go, docs/markup-reference.md   the gooey:// form (Task 2)
hosts/player/packs/packs.go, packs_test.go   the Source passed unchanged (Task 2)
hosts/rust/Cargo.toml, */Cargo.toml, Cargo.lock   the new dependencies (Task 0)
hosts/rust/gooey-host/src/remote.rs          surface and stubs (Task 0), body (Task 3)
hosts/rust/gooey-host/src/packs.rs           policy fields (Task 0), the remote load (Task 3)
hosts/rust/gooey-host/src/lib.rs             pub mod remote (Task 0)
hosts/rust/gooey-host/tests/support/         the in-test registry server (Task 0)
hosts/rust/gooey-host/tests/remote.rs        one smoke test (Task 0), the fetch and pull tests (Task 3)
hosts/rust/gooey/src/args.rs, src/main.rs, tests/pull.rs, tests/cli.rs   gooey pull, --offline (Task 4)
hosts/registry/cross-check.sh, .github/workflows/ci.yml   the cross step (Task 5)
hosts/rust/gooey-host/tests/parity.rs, hosts/README.md, CLAUDE.md   integration and docs (Task 6)
```

Order: Task 0 first; Tasks 1–5 in parallel (disjoint files); Task 6 last. Task 5's CI run is green only once Tasks 1–4 have landed; Task 6 runs its script locally.

### Task 0: The contract, the dependencies, and the shared fixtures

**Files:**
- Modify: `docs/specs/2026-12-21-gooey-packs-wasm.md` (§5's WIT and its `load` paragraph, §6.1's `Source` bullet, §6.2's markup and host tables, §7.1's `PackPolicy` and `PackLimits`, §7.2's step 4, and §8.4's `Register` comment and **Source.** bullet: the comment's clause becomes "through h with source path.Join(dir, Source), or Source unchanged when it starts gooey://"; the bullet gains "A `gooey://` `Source` is passed unchanged (docs/specs/2026-12-22-gooey-pack-registry.md)."), `docs/specs/2026-12-22-gooey-pack-registry.md` (the `gooey pull` rows, below)
- Modify: `hosts/wit/packs.wit` (`load`'s comment: `source` is "a slash-separated path relative to the player's root (its `/`), or a `gooey://` URL the host fetches (docs/specs/2026-12-22-gooey-pack-registry.md)"; `invalid`'s comment gains "a fetch that failed"; `not-found`'s comment becomes "No file at source, or, offline, no cached copy of a gooey:// source.", in `hosts/wit/packs.wit` and §5 alike); regenerate with `hosts/player/build.sh` and `hosts/packs/build.sh`, commit whatever they write
- Create: `markup/testdata/gooey-sources.json`
- Create: `hosts/registry/go.mod`, `hosts/registry/go.sum`, `hosts/registry/registry.go` (stub), `hosts/registry/deps_test.go`; Modify: `go.work` (`./hosts/registry`), `go.work.sum`, `vendor/` (`go work vendor`)
- Modify: `hosts/rust/Cargo.toml`, `hosts/rust/gooey-host/Cargo.toml`, `hosts/rust/gooey/Cargo.toml`, `hosts/rust/Cargo.lock`
- Create: `hosts/rust/gooey-host/src/remote.rs` (surface, stub bodies); Modify: `hosts/rust/gooey-host/src/lib.rs`, `hosts/rust/gooey-host/src/packs.rs` (the new fields and defaults only)
- Create: `hosts/rust/gooey-host/tests/support/mod.rs`, `hosts/rust/gooey-host/tests/support/registry.rs`, `hosts/rust/gooey-host/tests/remote.rs`
- This plan: this section

**Interfaces:**
- Produces, spec text (every later task's messages are these, verbatim):
  - §6.1: `Source` is a path as before, or `gooey://<host>[:<port>]/<name>` as the registry spec's "The document" says.
  - §6.2 markup table: the row "`Source` starting with a scheme" becomes two rows, in this order where it stood:
    - A `gooey://` `Source` not of the form → `<Package Id="<id>">: Source "<s>": a gooey:// Source is gooey://<host>[:<port>]/<name>: <reason>`, where `<reason>` is the first that applies, checked in this order on the text after `gooey://` (authority = up to the first `/`, path = the rest): (1) a `?` or `#` anywhere, or an `@` in the authority → `it takes no user, query or fragment`; (2) the host (inside `[…]` when the authority starts with `[`, the whole authority when no `]` follows; else up to the first `:`) is not a DNS name (labels `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?` joined by `.`, at most 253 bytes) or, bracketed, an IPv6 address with no zone → `host "<host>" is not a lowercase DNS name or an IP address`, quoting the host as written, brackets included; (3) a `:` after the host whose port is not `[1-9][0-9]{0,4}` up to 65535 → `port "<port>" is not a number from 1 to 65535`; (4) an `@` or `:` in the path → `it takes no tag or digest; the Digest attribute pins the pack`; (5) the path does not match `^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$` → `repository "<name>" is not lowercase segments of letters and digits joined by "/", with ".", "_" or "-" inside a segment`.
    - `Source` starting with another scheme → `<Package Id="<id>">: Source "<s>": only a file beside the document or a gooey:// URL is supported in this version`.
  - §6.2 host table: after the `digest` row, for a `gooey://` source, in §7.2's new order: `refused("<source>: this host does not fetch packs from a server")`; `refused("<source>: a pack's gooey:// Source must be gooey://<host>[:<port>]/<name>")`; `invalid("<source>: there is no user cache directory to keep packs in")`; `not-found("<source>: <digest> is not in the pack cache, and gooey is offline")`; `invalid("<source>: cannot reach <registry>: <error>")` (connect or TLS; `<registry>` is `host[:port]`, an IPv6 host in brackets); `refused("<source>: the server redirected to <url>; a pack is fetched over https, or over http only from its own loopback or GOOEY_INSECURE_REGISTRIES host")`; `invalid("<source>: the server redirected more than 5 times")`; `refused("<source>: the server asks for credentials; gooey sends none")` (401 or 403); `invalid("<source>: the server answered <code> <reason> for <digest>")` (any other status that is not success); `invalid("<source> is <n> bytes; a pack may be at most <limit>")` (a `Content-Length` over `component_bytes`: the file row's string); `invalid("<source> is more than <limit> bytes; a pack may be at most <limit>")` (streamed past it); `invalid("<source>: the download broke off: <error>")`; `invalid("<source>: the fetch took more than <fetch_time>")` (`<fetch_time>` as `Duration`'s `Debug`: `60s`); `invalid("<source>: cannot write the pack cache: <io error>")`; `invalid("<source>: cannot start a fetch: <error>")` (`Remote::new` fails: the runtime or the reqwest client); a transport refusal of a `NoRedirect` request or of another origin is the credentials row (only a token request does either); any reqwest error before a status line that is not a timeout (connect, TLS, a malformed response) is the `cannot reach <registry>` row; `invalid("<source>: the server answered <code> for <digest>")` (a status with no canonical reason); `invalid("<source>: cannot read the pack cache: <error>")` (step (g): a read of the new entry that fails other than by digest; `read_pack`'s own texts name "the document's root"); and the existing `digest-mismatch({declared, actual})` row covers fetched bytes too, with nothing cached.
  - §7.2 step 4 gains its remote branch: for a `source` starting `gooey://`: (a) `policy.remote`; (b) `SourceUrl::parse`; (c) the cache root; (d) read `<root>/sha256/<hex>` through steps 5–7 against the cache root, and a match goes on to step 8 with those bytes; any other outcome removes the entry; (e) `policy.offline` → the offline row; (f) fetch into the cache; (g) read the new entry through steps 5–7, a mismatch being `digest-mismatch` and any other failure the cache-read row.
  - §7.1: `PackPolicy` and `PackLimits` gain the fields below; §5's WIT comment as above.
  - Registry spec, `gooey pull`: messages on stderr as `gooey: <message>`, exit 1, `<arg>` the reference as given: the load path's fetch rows with `<source>` = `<arg>`, the digest row as `<arg> has digest <actual>; the manifest says <declared>`; `<arg>: the manifest has digest <actual>; the reference says <declared>` (oci-client's `validate_digest` fails against `@sha256:` or against `Docker-Content-Digest`; the error is `oci_client::errors::DigestError::VerificationError { expected, actual }`; for a tag, `<declared>` is the server's `Docker-Content-Digest`, registry spec call 12); a status row ending `for <tag or digest>`; `<arg>: the manifest is more than 4194304 bytes`; `<arg>: the manifest does not parse: <error>`; `<arg>: the manifest is an image index; gooey pull takes a manifest with one pack layer` (an index is a `mediaType` of `application/vnd.oci.image.index.v1+json` or `application/vnd.docker.distribution.manifest.list.v2+json`, or a `manifests` member); `<arg>: the manifest has no layer of type application/vnd.gooey.pack.v1+wasm or application/wasm; its layers are: <media types joined by ", ", or none>`; `<arg>: the manifest has <n> pack layers; gooey pull takes one`; `<arg>: the pack layer's digest <d> is not sha256: and 64 lowercase hex digits`. A malformed reference is a usage error (exit 2): `<arg> is not gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>`; a tag is `[A-Za-z0-9_][A-Za-z0-9._-]{0,127}`.
- Produces `markup/testdata/gooey-sources.json`: `[{"source": "...", "reason": "..."}]`, `reason` empty for a good one. Good: `gooey://packs.lan/acme/str`, `gooey://packs.lan:5000/acme/str`, `gooey://127.0.0.1:5123/acme/str`, `gooey://[::1]:5000/acme/str`, `gooey://h/a`, `gooey://h/a.b_c-d/e`, `gooey://xn--bcher-kva.example/p`, `gooey://[::1]/a`, `gooey://h:65535/a`. Bad, each with its reason: `gooey://u@h/acme/str`, `gooey://h/acme/str?x=1`, `gooey://h/acme/str#f` (1); `gooey:///acme/str` (host `""`), `gooey://Packs.lan/acme/str`, `gooey://-h/a`, `gooey://[::1/a` (host `[::1`), `gooey://[fe80::1%25eth0]:1/a`, `gooey://[127.0.0.1]/a` (host `[127.0.0.1]`), `gooey://::1/a` (host `""`) (2); `gooey://h:0/a`, `gooey://h:65536/a`, `gooey://h:/a`, `gooey://h:x/a`, `gooey://h:080/a` (port `080`) (3); `gooey://h/acme/str:v1`, `gooey://h/acme/str@sha256:` + 64 `a` (4); `gooey://h`, `gooey://h/`, `gooey://h/Acme/str`, `gooey://h/acme//str`, `gooey://h/acme/str/`, `gooey://h/a..b`, `gooey://h/a/../b`, `gooey://h/a__b` (5).
- Produces Go: module `github.com/WonderForgeLabs/gooey/hosts/registry`, `go 1.27.1`, requiring `oras.land/oras-go/v2 v2.7.1` and nothing of this tree (a go.mod header comment says why it is its own module: oras-go is a dependency the root does not take). `registry.go`: package `registry` with its doc comment and `func Handler(root string) http.Handler` returning `http.NotFoundHandler()`. `deps_test.go`: blank imports of `oras.land/oras-go/v2`, `.../content`, `.../content/memory`, `.../content/oci`, `.../errdef`, `.../registry/remote`, `github.com/opencontainers/go-digest`, `github.com/opencontainers/image-spec/specs-go`, `.../specs-go/v1`, so `vendor/` holds every package Task 1 imports.
- Produces Rust dependencies, `[workspace.dependencies]`: `dirs = "7"`, `futures-util = { version = "0.3", default-features = false, features = ["std"] }`, `http = "1"`, `http-body = "1"`, `http-body-util = "0.1"`, `oci-client = { version = "0.20", default-features = false, features = ["rustls-tls-no-provider"] }`, `reqwest = { version = "0.13", default-features = false, features = ["rustls-no-provider", "stream"] }`, `rustls = { version = "0.23", default-features = false, features = ["ring", "std", "tls12"] }`, `tower = { version = "0.5", default-features = false, features = ["util"] }`, `bytes = "1"` (in the lock already, through oci-client and hyper); `tokio` becomes `features = ["sync", "rt", "time", "net"]`. `gooey-host` takes each as `.workspace = true` in `[dependencies]`, moves `tokio` there from its unix table, and moves `serde_json` from `[dev-dependencies]` to `[dependencies]` (pull parses manifests). `gooey` gains `[dev-dependencies] sha2.workspace = true` (its pull test includes the test server).
- Produces Rust, `hosts/rust/gooey-host/src/packs.rs`: `PackPolicy` gains `pub remote: bool` (default `false`), `pub offline: bool` (`false`), `pub insecure_registries: Vec<String>` (empty), `pub cache_dir: Option<PathBuf>` (`None`: `remote::default_cache_dir()`); `PackLimits` gains `pub fetch_connect: Duration` (10 s) and `pub fetch_time: Duration` (60 s). `load` does not change.
- Produces Rust, `hosts/rust/gooey-host/src/remote.rs` (`hosts/rust/gooey-host/src/lib.rs`: `pub mod remote;`), final signatures, bodies stubbed with `unimplemented!("plan Task 3")` (parameters prefixed `_` until Task 3) except the consts:
  - `pub const PACK_MEDIA_TYPES: [&str; 2] = ["application/vnd.gooey.pack.v1+wasm", "application/wasm"];` `pub const MANIFEST_BYTES: usize = 4 << 20;` `pub const REDIRECTS: usize = 5;`
  - `#[derive(Clone, Debug, PartialEq, Eq)] pub struct SourceUrl { pub host: String /* an IPv6 host without brackets */, pub port: Option<u16>, pub name: String }`; `impl SourceUrl { pub fn parse(source: &str) -> Option<SourceUrl>; pub fn registry(&self) -> String /* host[:port], IPv6 bracketed */; pub fn source(&self) -> String /* gooey://<registry>/<name> */ }`
  - `#[derive(Clone, Debug, PartialEq, Eq)] pub enum PullRef { Tag(String), Digest(String) }`; `pub fn parse_pull(arg: &str) -> Option<(SourceUrl, PullRef)>`
  - `pub fn is_loopback(host: &str) -> bool`; `pub fn allows_http(url: &SourceUrl, insecure: &[String]) -> bool`; `pub fn insecure_from_env(value: Option<&str>) -> Vec<String>`. An insecure entry is `host` or `host:port` as `registry()` writes it, an IPv6 host in brackets (`[::1]`, `[::1]:7`); an entry with no port matches any port.
  - `pub fn default_cache_dir() -> Option<PathBuf>` (`dirs::cache_dir()` joined with `gooey/packs`); `pub fn cache_root(policy: &PackPolicy) -> Option<PathBuf>`; `pub fn cache_entry(root: &Path, digest: &str) -> PathBuf` (`<root>/sha256/<hex>`)
  - `#[derive(Clone, Debug, PartialEq, Eq)] pub struct Pulled { pub source: String, pub digest: String }` with `Display` writing `Source="<source>" Digest="<digest>"`
  - `pub struct Remote { /* a current-thread tokio runtime */ }`; `impl Remote { pub fn new() -> std::io::Result<Remote>; pub fn fetch(&self, policy: &PackPolicy, url: &SourceUrl, source: &str, digest: &str, cache: &Path) -> Result<PathBuf, LoadError>; pub fn pull(&self, policy: &PackPolicy, arg: &str) -> Result<Pulled, String> }` (`LoadError` is `crate::player::gooey::host::packs::LoadError`)
- Produces the test server, `hosts/rust/gooey-host/tests/support/registry.rs` (`tests/support/mod.rs` is `#![allow(dead_code)] pub mod registry;`), std and sha2 only: `pub struct Reply { pub status: u16, pub headers: Vec<(String, String)>, pub body: Vec<u8>, pub delay: Duration, pub chunked: bool, pub cut_after: Option<usize> }` with `Reply::ok(body)` (200, `Content-Length`), `Reply::status(code)`, `Reply::redirect(location)` (307), and the builders `.header(k, v)`, `.delayed(d)` (waits before the status line), `.chunked()` (no `Content-Length`), `.cut_after(n)` (the whole body's `Content-Length`, then `n` bytes, then close); `pub struct Seen { pub method: String, pub path: String, pub headers: Vec<(String, String)> }` (names lowercased); `pub struct TestRegistry` with `start(routes: Vec<(String, Reply)>) -> TestRegistry` (on `127.0.0.1:0`), `start_on(addr: &str, routes) -> std::io::Result<TestRegistry>`, `port(&self) -> u16`, `seen(&self) -> Vec<Seen>`, a thread per connection, `Connection: close`, 404 for an unknown path, and `Drop` stopping the accept loop; `pub fn digest_of(bytes: &[u8]) -> String` (`sha256:<hex>`), `pub fn blob_path(name: &str, digest: &str) -> String`, `pub fn manifest_path(name: &str, reference: &str) -> String`, `pub fn manifest(layers: &[(&str, &str, usize)]) -> Vec<u8>` (an OCI image manifest, `mediaType` `application/vnd.oci.image.manifest.v1+json`, the empty config `application/vnd.oci.empty.v1+json`, then each `(media type, digest, size)` layer).

- [ ] **Step 1: The spec text** above, into both specs. Check: `grep -c 'gooey://' docs/specs/2026-12-21-gooey-packs-wasm.md` is non-zero, and every message quoted in this section is in the spec once.
- [ ] **Step 2: The WIT comment** and both `build.sh` runs (`OUT=$PWD/target`); commit what they regenerate.
- [ ] **Step 3: The Go module.** go.mod, `cd hosts/registry && go mod tidy` (with `deps_test.go` and the stub present), the `go.work` line, `go work vendor` at the root. Check: `go list -f '{{.Dir}}' oras.land/oras-go/v2/content/oci` prints a path under `vendor/`; `GOPROXY=off GOMODCACHE=$(mktemp -d) go build ./...` and `(cd hosts/registry && GOPROXY=off GOMODCACHE=$(mktemp -d) go vet ./...)` succeed; the CLAUDE.md nested-module loop prints `all nested modules green`.
- [ ] **Step 4: The URL cases file**, valid JSON, every string valid UTF-8.
- [ ] **Step 5: Rust.** The manifests, the `hosts/rust/gooey-host/src/packs.rs` fields, the `hosts/rust/gooey-host/src/remote.rs` surface, the test server, and in `hosts/rust/gooey-host/tests/remote.rs` one test, `the_test_registry_serves_its_routes` (a `Reply::ok(b"abc")` route is fetched over a raw `TcpStream` GET: status line `HTTP/1.1 200 OK`, body `abc`, and `seen()` holds one `GET` of that path; an unknown path is 404). One `cargo build --tests` writes `Cargo.lock`; every later command takes `--locked`. Check from `hosts/rust`: `cargo fmt --all --check`; `cargo clippy --workspace --all-targets --locked -- -D warnings`; `GOOEY_PLAYER_WASM=… GOOEY_PACKS_DIR=… CI=true cargo test --workspace --locked` PASS; `cargo tree -p gooey -i aws-lc-rs --target all` finds no package; `cargo tree -p gooey -i ring` finds one.
- [ ] **Step 6: Verify** root `go vet ./...` and `go test ./...` PASS, and **commit** `feat(registry): the gooey:// contract, the registry module, the fetch dependencies and the test server`.
- [ ] **Step 7: Push and read the `gooey-binaries` job:** both `cargo zigbuild` targets build and both binary checks pass. If `ring` fails under zigbuild, stop and report before Tasks 1–5 start; do not switch the TLS provider. The msvc build (cargo-xwin, on `feat/gooey-web`) is not measured here; the PR says so, and the owner runs it when the stacks meet.

### Task 1: The Go registry handler and `gooey-registry`

<!-- spec-tests: planned -->

**Files:**
- Modify (replace the stub): `hosts/registry/registry.go`
- Create: `hosts/registry/registry_test.go`, `hosts/registry/cmd/gooey-registry/main.go`, `hosts/registry/cmd/gooey-registry/main_test.go`
- Delete: `hosts/registry/deps_test.go` (once the tests import those packages)
- Modify: `.gitignore` (regenerate the generated block with the command in its comment; it gains `/hosts/registry/gooey-registry`)
- Modify: `vendor/` (the exception above)
- This plan: this section and "Review Focus rows: Task 1"

**Interfaces:**
- Consumes: Task 0's module and vendored oras-go.
- Produces: `func Handler(root string) http.Handler` (registry spec "The server", call 10), mountable at `/v2/`. Behaviour the spec leaves to the builder, decided here:
  - The method is checked first: anything but `GET` and `HEAD` is 405 with `Allow: GET, HEAD`.
  - Routes on `r.URL.Path` (decoded): `/v2/` → 200 `{}`; `/v2/<name>/tags/list`; `/v2/<name>/manifests/<ref>`; `/v2/<name>/blobs/<digest>` (a path ending `/tags/list` is the tags route; otherwise the last `/manifests/` or `/blobs/` splits name from reference, and a reference holding `/` is 404 `NAME_UNKNOWN`); any other path 404 `NAME_UNKNOWN`.
  - A name not matching markup's repository regex (Task 0, reason 5) is 400 `NAME_INVALID`. The name resolves under `os.OpenRoot(root)` (so no symlink leaves the root): a proper prefix holding `oci-layout`, or a final directory without one, is 404 `NAME_UNKNOWN`. The store is `oci.NewFromFS(ctx, sub.FS())`, opened per request; a layout it refuses is 404 `NAME_UNKNOWN`.
  - Reachable = each descriptor in the layout's `index.json` and, recursively, its `content.Successors`. A digest not `sha256:` and 64 lowercase hex digits is 400 `DIGEST_INVALID`; an unreachable blob is 404 `BLOB_UNKNOWN`; a manifest by digest must be reachable with a manifest or index media type, by tag (`[A-Za-z0-9_][A-Za-z0-9._-]{0,127}`) must `Resolve`, else 404 `MANIFEST_UNKNOWN`. A manifest reference holding `:` that is not `sha256:` and 64 lowercase hex digits is 400 `DIGEST_INVALID` (call 7).
  - Headers: `Docker-Distribution-API-Version: registry/2.0` on every response; `Content-Length` and `Docker-Content-Digest` on a manifest or blob; `Content-Type` the descriptor's media type for a manifest, `application/octet-stream` for a blob, `application/json` for `/v2/`, `tags/list` and errors. No CORS header; `Range` is ignored. `HEAD` sends the headers and no body.
  - Errors: `{"errors":[{"code":"<CODE>","message":"<text>"}]}`.
  - `tags/list` → `{"name":"<name>","tags":[…]}` (`[]` when none), `last` starting after that tag, `n` capping the count; an `n` that is not a non-negative integer is 400 `PAGINATION_NUMBER_INVALID`.
- Produces: `gooey-registry [-addr ADDR] ROOT` (default `127.0.0.1:5000`; a usage error exits 2), through `func serve(ctx context.Context, addr, root string, stderr io.Writer) error`, which listens, writes `gooey-registry: serving <root> on http://<listener addr>/v2/` and a newline to stderr, serves `Handler(root)` at `/v2/` with `ReadHeaderTimeout` 10 s, and returns nil once `ctx` ends. Task 5's script reads that line.

- [ ] **Step 1: Write the failing tests** (package `registry_test`; each layout written with oras-go exactly as `oras push --oci-layout` does: `oci.New(dir)`, `oras.PushBytes` of the layer with media type `application/vnd.gooey.pack.v1+wasm`, `oras.PackManifest(ctx, store, oras.PackManifestVersion1_1, "application/vnd.gooey.pack.v1", oras.PackManifestOptions{Layers: …})`, `store.Tag(ctx, desc, "v1")`; served by `httptest.NewServer(Handler(root))`):
  - `registry.TestOrasPullsAPackFromTheHandler`: `remote.NewRepository(host + "/acme/str")` with `PlainHTTP = true`; `oras.Copy(ctx, repo, "v1", memory.New(), "v1", oras.DefaultCopyOptions)` succeeds, and the layer fetched from the memory store equals the pushed bytes.
  - `registry.TestAPushShowsUpWithoutARestart`: after a first request, tag `v2` in the same layout; `repo.Resolve(ctx, "v2")` succeeds on the same server.
  - `registry.TestTagsListHonoursNAndLast`: tags `a`, `b`, `c` → `?n=2` gives `["a","b"]`, `?last=a&n=1` gives `["b"]`, `?n=x` is 400 `PAGINATION_NUMBER_INVALID`.
  - `registry.TestTheBaseEndpointAnswersEmptyJSON`: `GET /v2/` → 200, body `{}`, the API-version header, no `Access-Control-Allow-Origin`.
  - `registry.TestEveryOtherMethodIs405`: `PUT`, `POST`, `DELETE`, `PATCH` on each route → 405 with `Allow: GET, HEAD`.
  - `registry.TestABadNameIs400AndAMissingOneIs404`: `/v2/acme/../str/blobs/<d>`, `/v2/%2e%2e/blobs/<d>`, `/v2/Acme/str/manifests/v1`, `/v2//acme/manifests/v1` → 400 `NAME_INVALID`; a name with no layout, `acme` above the `acme/str` layout, and `acme/str/blobs` (into it) → 404 `NAME_UNKNOWN`; on unix a symlink in the root to a layout outside it → 404.
  - `registry.TestABadDigestIs400AndAnUnnamedBlobIs404`: `sha512:`+128 hex and `sha256:ABC` → 400 `DIGEST_INVALID`; a file placed in `blobs/sha256/` that no manifest names → 404 `BLOB_UNKNOWN`; the config, the layer and the manifest by digest → 200, `application/octet-stream`, `Content-Length` and `Docker-Content-Digest`; `HEAD` of the layer → those headers and an empty body.
  - `registry.TestManifestsCarryTheirMediaTypeAndDigest`: by tag and by digest → `Content-Type: application/vnd.oci.image.manifest.v1+json`, `Docker-Content-Digest` the manifest's; tag `nope` → 404 `MANIFEST_UNKNOWN`; the layer's digest as a manifest reference → 404 `MANIFEST_UNKNOWN`.
  - `registry.TestARangeHeaderGetsTheWholeBlob`: `Range: bytes=0-1` → 200 with every byte.
  - `main_test.go`: `TestServeListensAndPrintsItsAddress`: `serve` on `127.0.0.1:0` writes the line, `GET /v2/` at its address is 200 `{}`, and `serve` returns nil within 5 s of the cancel.
  Run `cd hosts/registry && go test ./...`: FAIL.
- [ ] **Step 2: Implement** `Handler`, `serve` and `main`; delete `deps_test.go`; run `go work vendor` at the root and commit what it changes in `vendor/`; check that `(cd hosts/registry && go mod tidy) && git diff --exit-code hosts/registry/go.mod hosts/registry/go.sum` passes; regenerate `.gitignore`'s block.
- [ ] **Step 3: Verify** `cd hosts/registry && go vet ./... && go test ./...` PASS; `go build -o "$(mktemp -d)/" ./hosts/registry/...` from the root; root `go test .` PASS (the `.gitignore` and module guards).
- [ ] **Step 4: Make this section's and its Review Focus rows' citations live** (delete the two marker lines) and **commit** `feat(registry): a read-only OCI distribution handler over oras layouts, and gooey-registry`; the message says that `vendor/` was re-vendored after `deps_test.go` went.

### Task 2: The `gooey://` Source in markup and the player

<!-- spec-tests: planned -->

**Files:**
- Modify: `markup/packages.go`, `markup/packages_test.go`, `docs/markup-reference.md` (the `<Gooey.Packages>` paragraph: `Source` is a path, or `gooey://<host>[:<port>]/<name>` with no tag or digest, linking the registry spec)
- Modify: `hosts/player/packs/packs.go` (`Register` passes a `Source` starting `gooey://` to `Host.Load` unchanged and joins any other to `dir`; its doc comment says so), `hosts/player/packs/packs_test.go`
- This plan: this section and "Review Focus rows: Task 2"

**Interfaces:**
- Consumes: Task 0's §6.2 markup rows and `markup/testdata/gooey-sources.json`.
- Produces: `markup.Packages` and the page's build refuse a bad `gooey://` Source with the first reason, and accept a good one (Ruling 7's order: the new row sits where the scheme row stood). `markup.PackageDecl.Source` holds the URL as written. The player's `Load` gets it unchanged.

- [ ] **Step 1: Write the failing tests.**
  - `markup.TestRemoteSourcesMatchTheSharedCases`: per case of the shared file (a subtest per source), a page with one `wasm` entry carrying it: an empty `reason` → `markup.Packages` returns it as `Source`; otherwise `markup.Packages` and `markup.Build` fail containing `Source "<s>": a gooey:// Source is gooey://<host>[:<port>]/<name>: <reason>`.
  - `markup.TestAnotherSchemeNamesBothForms`: `https://h/a`, `data:x`, `a+b:x` → `only a file beside the document or a gooey:// URL is supported in this version`; the old message's rows in TestPackagesRefusesEachBadEntry take the new one.
  - TestTheFirstFaultInRowOrderIsReported gains: a reserved-prefix Id with a bad `gooey://` Source → the reserved-prefix message; a bad `gooey://` Source with a bad Digest → the Source message.
  - `packs.TestARemoteSourceReachesTheHostUnchanged` (`hosts/player/packs`): `dir` `sub`, `Source` `gooey://h/acme/str` → the fake's `Load` got `gooey://h/acme/str`; a digest-mismatch `LoadError` from it gives `package "acme:a" (gooey://h/acme/str): gooey://h/acme/str has digest sha256:bb…; the document says sha256:aa…`.
  Run `go test ./markup -run 'Remote|Scheme|Package|FirstFault'` and `cd hosts/player && go test ./packs`: FAIL.
- [ ] **Step 2: Implement** one Go function in `markup/packages.go`, `remoteSourceReason(rest string) string` (empty when good), in Task 0's order; and the player's branch.
- [ ] **Step 3: Verify** `go test ./markup/...`, `cd hosts/player && go vet ./... && go test ./...`, `OUT=$PWD/target hosts/player/build.sh` builds, root `go test ./...` PASS (it checks `docs/markup-reference.md`'s citations).
- [ ] **Step 4: Make this section's and its Review Focus rows' citations live** (delete the two marker lines) and **commit** `feat(markup): a wasm package's Source may be gooey://host/name, passed to the host unchanged`.

### Task 3: Fetch, cache and offline in `gooey-host`

**Files:**
- Modify (replace the stubs): `hosts/rust/gooey-host/src/remote.rs`
- Modify: `hosts/rust/gooey-host/src/packs.rs` (`load`'s remote branch; `PackHost` gains `remote: Option<Remote>`, made at the first remote load)
- Modify: `hosts/rust/gooey-host/tests/remote.rs` (after Task 0)

**Interfaces:**
- Consumes: Task 0's surface, rows, fields, test server and `markup/testdata/gooey-sources.json`; `fixture.wasm` from `GOOEY_PACKS_DIR` (a test needing it skips with a note, and fails when `CI` is set).
- Produces: every Task 0 host row and pull row; `Remote::fetch` and `Remote::pull` as below. Decisions the spec leaves open:
  - `Remote::new` builds a current-thread tokio runtime (`enable_all`) and installs `rustls::crypto::ring::default_provider()` as the process default, ignoring an error that one is installed. Each fetch or pull runs `block_on` on a `std::thread::scope` thread of its own, so a caller inside a tokio runtime never nests one, and is wrapped in `tokio::time::timeout(policy.limits.fetch_time, …)`. `Remote` keeps the runtime in an `Option`; its `Drop` takes it and calls `shutdown_background()`.
  - The client is `oci_client::Client::new_with_transport(ClientConfig { protocol, ..Default::default() }, transport)`, `protocol` being `ClientProtocol::HttpsExcept(vec![url.registry()])` when `allows_http` holds, else `Https`. The reference is `Reference::with_digest(url.registry(), url.name, digest)` (pull: `with_tag` or `with_digest`). A blob is pulled with the digest as `&str`, never a manifest's `OciDescriptor`, so no `urls` alternate is tried.
  - The transport is a `tower::service_fn` over a `reqwest::Client` built for each `fetch` and `pull`, with `default-features` off, `.no_proxy()`, `connect_timeout(fetch_connect)`, and `redirect::Policy::custom`: a hop is followed when it is `https`, or `http` to the source's own host when `allows_http` holds for the hop's host and port; past `REDIRECTS` hops it errors. Redirect hops use the same host and port comparison as the request check below for "the source's own host". The transport refuses, as an error of its own (`Fault`, crate-private), a request carrying `NoRedirect`, a request whose host is not the reference's `resolve_registry()` host, or whose port (`port_or_known_default()` of its URL) is not the source's port (the scheme's default when the source names none), a 401 or 403, any other status that is not success, a manifest response whose `Content-Length` passes `MANIFEST_BYTES` (and wraps manifest bodies in `http_body_util::Limited` at it), and a connect, TLS or redirect error, keeping the text of reqwest's error and its sources joined by `: `. It records `EffectiveUrl`, and wraps each blob body so it marks when the body ended. The fetch code finds a `Fault` (or `http_body_util::LengthLimitError`) by walking `source()` and, at each link, also `downcast_ref::<std::io::Error>().and_then(std::io::Error::get_ref)`. It captures the `SourceUrl`, `policy.insecure_registries` and an `Arc<AtomicBool>` that the blob body sets when it ends. A refused hop and the sixth hop call `attempt.error(Fault::…)`, never `attempt.stop()`. It removes `Docker-Content-Digest` from every blob response before `oci-client` sees it; the host's own sha2 decides.
  - The bytes stream into `<cache>/sha256/.<hex>.<pid>.<n>.part` (created with the directories it needs), hashed with sha2 and counted as they arrive; a `content_length` over `component_bytes` is refused before reading, a count past it stops the read. A stream error after the body ended is the digest mismatch when sha2's digest differs from `Digest` (`actual` is sha2's), and is ignored when it equals `Digest`; one before is "broke off". Success renames the part file to the entry; every failure removes it. `fetch` returns the entry's path. `<n>` is a process-wide `static AtomicU64`. The part file is opened with `OpenOptions::new().write(true).create_new(true)`. When the rename fails and the entry then reads through steps 5–7 with `Digest`, the fetch succeeds and the part file is removed; otherwise it is the cache-write row.
  - `PackHost::load` for a `gooey://` source follows Task 0's step 4 (a)–(g), using milestone 1's `read_pack` and `sha256` for (d) and (g) with the cache root as the root. The `digest-mismatch` of (g) and of the fetch carry the declared and the sha2 digests.
  - `pull`: `parse_pull`, then `pull_manifest_raw` with `RegistryAuth::Anonymous` and the accepted types `application/vnd.oci.image.manifest.v1+json` and `application/vnd.oci.image.index.v1+json`; the index check on the JSON (`serde_json::Value`) before `serde_json::from_slice::<oci_client::manifest::OciImageManifest>`; the layer by `PACK_MEDIA_TYPES`; then `fetch` with `<source>` = the argument; it returns `Pulled { source: url.source(), digest }`.

- [ ] **Step 1: Write the failing tests.**
  - Unit, in `hosts/rust/gooey-host/src/remote.rs`: `source_urls_agree_with_markup` (each case of the shared file: an empty reason ↔ `SourceUrl::parse` is `Some`); `registry_brackets_an_ipv6_host` (`gooey://[::1]:5000/a` → host `::1`, `registry()` `[::1]:5000`, `source()` `gooey://[::1]:5000/a`); `allows_http_for_loopback_and_listed_hosts` (`localhost`, `127.0.0.1`, `127.9.9.9`, `::1` → true with no list; `::ffff:127.0.0.1`, `10.0.0.1`, `reg.lan` → false; `reg.lan:5000` with `["reg.lan"]` and `["reg.lan:5000"]` → true, with `["reg.lan:5001"]` → false); `insecure_from_env_parses_the_list` (`" A.lan , b.lan:5000,,[::1]:7 "` → `["a.lan", "b.lan:5000", "[::1]:7"]`; `None` → empty); `pull_references_parse` (`gooey://h/a:v1` → `Tag("v1")`; `gooey://h:5/a/b@sha256:`+64 hex → `Digest`; `gooey://h/a`, `gooey://h/a:`, `gooey://h/a:-x`, `gooey://h/a@sha512:`+128 hex → `None`); `same_origin_fills_default_ports` (`gooey://h:443/a` and `https://h/x` same; `gooey://h/a` and `https://h:8443/x` not).
  - `hosts/rust/gooey-host/tests/remote.rs` (each with its own temp `cache_dir`, `remote: true`, and the source `gooey://127.0.0.1:<port>/acme/fx` unless it says otherwise):
    - `a_pack_is_fetched_cached_and_loaded`: the fixture at its blob path → `load` returns the fixture's functions; the entry equals the fixture's bytes; the server saw one `GET` of the blob path, no manifest request and no `authorization` header.
    - `a_cached_pack_loads_without_a_request`: a second `PackHost` on the same cache, the server dropped → loads; `offline_uses_a_good_entry`: the same with `offline: true`.
    - `an_offline_miss_names_the_source`: `offline: true`, an empty cache → the offline `not-found` row, and no request.
    - `a_corrupted_entry_is_refetched`: garbage in the entry → loads, one request, the entry holds the fixture.
    - `a_wrong_digest_is_a_digest_mismatch_and_nothing_is_cached`: other bytes served → `DigestMismatch { declared, actual: digest_of(served) }`; the `sha256` directory holds no file.
    - `an_oversize_content_length_is_refused_before_reading` (`component_bytes: 8`, a 100-byte body → `<source> is 100 bytes; a pack may be at most 8`) and `an_oversize_chunked_blob_stops_at_the_cap` (chunked → `<source> is more than 8 bytes; a pack may be at most 8`, nothing cached).
    - `a_digest_header_does_not_decide`: the fixture served with `Docker-Content-Digest: sha256:` + 64 `0`, and again with `Docker-Content-Digest: x` → both load.
    - `a_broken_download_leaves_nothing_in_the_cache`: `cut_after(10)` → the "broke off" row; no file in `sha256`; then a good server → loads.
    - `a_401_asks_for_credentials_and_no_token_is_fetched`: 401 with `WWW-Authenticate: Bearer realm="http://127.0.0.1:<port>/token"`, and 403 → the credentials row; the server saw exactly the one blob request.
    - `another_status_names_it`: 404 → `<source>: the server answered 404 Not Found for <digest>`; 500 likewise.
    - `a_redirect_to_http_on_another_host_is_refused`: a redirect to `http://localhost:<port B>/x` → the redirect row naming that URL; server B saw nothing. `a_redirect_on_the_same_host_is_followed`: to `http://127.0.0.1:<port B>/<blob path>` → loads, and B's request has no `authorization`. `six_redirects_are_too_many`: the blob path redirects to `/r1`, `/rk` to `/r(k+1)`, `/r5` to `/ok`, which serves the blob: six redirects → the "more than 5 times" row. The same with `/r4` redirecting to `/ok`: five redirects → loads.
    - `a_slow_server_times_out`: `fetch_time` 300 ms, `delayed(5 s)` → `<source>: the fetch took more than 300ms`, returned within 2 s.
    - `a_closed_port_cannot_be_reached`: a bound-then-dropped port → starts `<source>: cannot reach 127.0.0.1:<port>: `.
    - `remote_sources_are_refused_unless_the_policy_allows_them`: `remote: false` → the "does not fetch" row, no request. `a_bad_url_is_refused`: each bad case of the shared file → the form row.
    - `an_ipv6_literal_is_fetched`: the server on `[::1]:0` → loads from `gooey://[::1]:<port>/acme/fx` (skipped with a note where `::1` cannot be bound).
    - `two_hosts_fetching_one_digest_both_succeed`: two threads, two `PackHost`s, one cache → both load; one entry, no part file.
    - Pull: `pull_reads_the_manifest_and_caches_the_layer` (`manifest_path("acme/fx", "v1")` serves `manifest(&[(gooey type, d, n)])` → `Pulled` whose `to_string()` is `Source="gooey://127.0.0.1:<port>/acme/fx" Digest="<d>"`; the entry exists; the config blob was never requested); `pull_takes_application_wasm_too`; `pull_by_digest_asks_for_that_digest`; `pull_refuses_an_image_index`; `pull_needs_exactly_one_pack_layer` (none, with a `tar` layer listed; two); `pull_refuses_a_manifest_over_4_mib`; `pull_refuses_a_layer_digest_that_is_not_sha256`; `pull_of_a_missing_tag_names_it` (404 → `<arg>: the server answered 404 Not Found for v1`); `pull_of_a_manifest_that_asks_for_credentials_fetches_no_token`: the manifest path answers 401 with `WWW-Authenticate: Bearer realm="http://127.0.0.1:<port>/token",service="x"` → the credentials row with `<source>` = `<arg>`; `seen()` holds exactly the one manifest `GET` and no `/token` request. Each error equals its Task 0 pull row.
  Run `GOOEY_PACKS_DIR=… GOOEY_PLAYER_WASM=… cargo test -p gooey-host --test remote` and `cargo test -p gooey-host --lib remote::`: FAIL.
- [ ] **Step 2: Implement** `hosts/rust/gooey-host/src/remote.rs` and the `load` branch as decided above.
- [ ] **Step 3: Verify** from `hosts/rust`: `cargo fmt --all --check`; `cargo clippy --workspace --all-targets --locked -- -D warnings`; `GOOEY_PACKS_DIR=… GOOEY_PLAYER_WASM=… CI=true cargo test --workspace --locked` PASS (milestone 1's `tests/packs.rs` and `tests/parity.rs` unchanged and green); root `go test .` PASS.
- [ ] **Step 4: Commit** `feat(hosts): fetch gooey:// packs by digest into a cache, offline-first, with no credentials`.

### Task 4: `gooey pull` and `--offline` in the `gooey` binary

**Files:**
- Modify: `hosts/rust/gooey/src/args.rs`, `hosts/rust/gooey/src/main.rs`, `hosts/rust/gooey/tests/cli.rs` (only where it asserts the usage text)
- Create: `hosts/rust/gooey/tests/pull.rs` (Linux only; it includes the test server with `#[allow(dead_code)] #[path = "../../gooey-host/tests/support/registry.rs"] mod registry;`)

**Interfaces:**
- Consumes: Task 0's `remote` surface and pull rows (Task 3 makes them work; the tests here pass once it has landed).
- Produces: `Cmd::Pull { reference: String }`; `Cmd::Run { file, allow_process, offline }` and `Cmd::Check { file, offline }`. `pull` is a subcommand only as the first argument (`gooey -- pull` names a file); it takes exactly one more argument, checked with `remote::parse_pull`. `USAGE` becomes:
  ```
  usage: gooey [--allow-process] [--offline] FILE.gooey
         gooey --check [--offline] FILE.gooey
         gooey pull gooey://HOST[:PORT]/NAME:TAG
         gooey --version
  ```
  `fn pack_policy(offline: bool, get: impl Fn(&str) -> Option<String>) -> PackPolicy` in `hosts/rust/gooey/src/main.rs`: `remote: true`; `offline` when the flag is given or `GOOEY_OFFLINE` is set, not empty and not `0`; `insecure_registries` from `remote::insecure_from_env(get("GOOEY_INSECURE_REGISTRIES").as_deref())`; the rest default. `pull` uses `pack_policy(false, std::env::var)` with `offline` then set to `false`: a pull reads the server whatever `GOOEY_OFFLINE` says, and takes `GOOEY_INSECURE_REGISTRIES`. A run and `--check` pass it with `std::env::var`; `pull` prints `Pulled` and a newline to stdout and exits 0, or `gooey: <message>` and exits 1.

- [ ] **Step 1: Write the failing tests.**
  - `hosts/rust/gooey/src/args.rs`: `pull_form` (`["pull", "gooey://h/a:v1"]` → `Pull`); `pull_mistakes` (`["pull"]` and `["pull", "a", "b"]` → `pull takes one reference, gooey://<host>[:<port>]/<name>:<tag> or gooey://<host>[:<port>]/<name>@sha256:<hex>`; `["pull", "gooey://h/a"]` → Task 0's malformed-reference message); `offline_forms` (`["--offline", "a.gooey"]` → `Run { offline: true, .. }`; `["--check", "--offline", "a.gooey"]` → `Check { offline: true, .. }`; `["--", "pull"]` → `Run` of the file `pull`).
  - `hosts/rust/gooey/src/main.rs`: `pack_policy_reads_the_environment` (a closure map: `GOOEY_OFFLINE` `1` → offline, `0` and empty → not, the flag → offline; `GOOEY_INSECURE_REGISTRIES` `a.lan` → `["a.lan"]`; `remote` true always).
  - `hosts/rust/gooey/tests/pull.rs` (each child with `XDG_CACHE_HOME` set to a temp directory): `gooey_pull_prints_the_source_and_digest` (stdout exactly `Source="gooey://127.0.0.1:<port>/acme/fx" Digest="<d>"` and a newline, exit 0); `gooey_pull_of_a_missing_tag_exits_one` (stderr `gooey: <arg>: the server answered 404 Not Found for v1`); `a_bad_pull_reference_exits_two`; `gooey_pull_ignores_gooey_offline` (`GOOEY_OFFLINE=1` set on the child → exit 0, the same stdout); `gooey_check_fetches_a_remote_pack` (a page with `xmlns:fx="acme:fx"`, the fixture as a `gooey://` wasm entry, ``{{fx:Echo `a`}}`` → `--check` exits 0; needs `GOOEY_PACKS_DIR`); `an_offline_check_with_an_empty_cache_names_the_source` (`--check --offline` → exit 1, stderr names the Source and `is not in the pack cache, and gooey is offline`).
  Run `GOOEY_PLAYER_WASM=… GOOEY_PACKS_DIR=… cargo test -p gooey --locked`: FAIL.
- [ ] **Step 2: Implement** the grammar, `pack_policy`, and the `pull` arm.
- [ ] **Step 3: Verify** from `hosts/rust`: fmt, clippy and `CI=true cargo test --workspace --locked` as in Task 3 PASS (once Task 3 has landed; before that, `cargo test -p gooey --lib` PASS and the pull tests fail only on Task 3's stubs).
- [ ] **Step 4: Commit** `feat(gooey): gooey pull prints a pack's Source and Digest; --offline and GOOEY_OFFLINE use the cache only`.

### Task 5: CI runs the cross step

**Files:**
- Create: `hosts/registry/cross-check.sh` (POSIX `sh`, executable)
- Modify: `.github/workflows/ci.yml` (the `rust` job)

**Interfaces:**
- Consumes: Task 1's `gooey-registry` and its stderr line; Task 4's `gooey pull`, `--check` and `--offline`; `GOOEY_PACKS_DIR`'s `str.wasm` and `digests.txt`.
- Produces: `cross-check.sh`, run from the repo root with `GOOEY_PACKS_DIR` and `GOOEY_BIN` (the `gooey` binary) set and `oras` on `PATH`, in a `mktemp -d` work directory: (1) in `$GOOEY_PACKS_DIR`, `oras push --oci-layout "$work/root/gooey/str:v1" str.wasm:application/vnd.gooey.pack.v1+wasm`, the spec's publishing command; (2) `go build -o "$work/bin/" ./hosts/registry/cmd/gooey-registry`, start it on `127.0.0.1:0` in the background (a trap kills it by its pid), and read its port from the line within 10 s; (3) `XDG_CACHE_HOME=$work/c1 $GOOEY_BIN pull gooey://127.0.0.1:$port/gooey/str:v1` must print `Source="gooey://127.0.0.1:$port/gooey/str" Digest="<str.wasm's line in digests.txt>"`; (4) a page with `xmlns:str="gooey.dev/packs/str"`, that `wasm` entry, and ``{{str:Upper `ok`}}``: `XDG_CACHE_HOME=$work/c2 $GOOEY_BIN --check` exits 0; (5) the server stopped, the same cache and `--offline --check` exits 0; (6) `XDG_CACHE_HOME=$work/c3 … --offline --check` exits 1 with `is not in the pack cache, and gooey is offline` on stderr; then it prints `cross-check: ok`. Each failure prints what it expected and what it got, and exits 1.
- Produces, in the `rust` job after "Test": "Install oras v1.5.0" (as the componentize-go step: `ORAS_SHA256: a3f9600ede822fa0eacc1160cb27243c1253f62cf2ddada7bebe203c551e6bb6`, `curl -fsSL` of `https://github.com/oras-project/oras/releases/download/v1.5.0/oras_1.5.0_linux_amd64.tar.gz`, `sha256sum -c`, extract `oras` into `$RUNNER_TEMP/oras`, add it to `GITHUB_PATH`); "Pull a pack from gooey-registry" (`cargo build --locked -p gooey` in the job's default `hosts/rust`, then, with `working-directory: .`, `GOOEY_BIN=hosts/rust/target/debug/gooey hosts/registry/cross-check.sh`).

- [ ] **Step 1: Write** the script and the steps; keep the job's timeout unless a measured run needs more (record the step times in the commit message if it changes).
- [ ] **Step 2: Verify** `sh -n hosts/registry/cross-check.sh` and `shellcheck hosts/registry/cross-check.sh` clean; `actionlint .github/workflows/ci.yml` clean; root `go test .` PASS (the workflow guards). On the PR, after Tasks 1–4, the `rust` job prints `cross-check: ok`.
- [ ] **Step 3: Commit** `ci: publish a pack with oras, serve it with gooey-registry, and pull and check it with gooey`.

### Task 6: Integration through the player, and the docs

**Files:**
- Modify: `hosts/rust/gooey-host/tests/parity.rs`
- Modify: `hosts/README.md` (a "Pack registry" section: `gooey-registry`, publishing with `oras push --oci-layout`, `gooey pull`, the `gooey://` Source, `--offline` and `GOOEY_OFFLINE`, `GOOEY_INSECURE_REGISTRIES`, the cache's place, and that `gooey` sends no credentials), `CLAUDE.md` (after the Rust Verify block: `hosts/registry/cross-check.sh` with `oras` on `PATH`; the discovery block is not touched), `docs/specs/2026-12-22-gooey-pack-registry.md` (Status: built, with the PR)

**Interfaces:**
- Consumes: everything above; `str.wasm`, `sets.wasm`, `fixture.wasm` and the player, as milestone 1's parity tests do; the test server through `mod support;`.

- [ ] **Step 1: Write the failing tests** in `hosts/rust/gooey-host/tests/parity.rs`: `the_parity_page_renders_the_same_from_a_server` (the test server serves `str.wasm` at `blob_path("gooey/str", d1)` and `sets.wasm` at `blob_path("gooey/sets", d2)`; the parity page with its two prefixes rewritten as milestone 1's test does and their entries' `Source` `gooey://127.0.0.1:<port>/gooey/str` and `…/gooey/sets`; `run_player` with `PackPolicy { remote: true, cache_dir: Some(temp), .. }` and `--snapshot 80x8` → exit 0 and stdout equals `parity-page.txt`); `a_warm_cache_checks_offline_through_the_player` (then, the server dropped and `offline: true`, `--check` exits 0); `a_remote_digest_mismatch_fails_the_check_naming_the_url` (a wrong `Digest` → exit 1, stderr holds `gooey://127.0.0.1:<port>/gooey/str has digest`).
  Run them: FAIL until the player built from Task 2's tree is in `GOOEY_PLAYER_WASM`, then PASS.
- [ ] **Step 2: Write the docs.**
- [ ] **Step 3: Verify** everything in CLAUDE.md's Verify section with both variables set and `CI=true`; the nested-module loop prints `all nested modules green`; root `go test ./...` PASS; with the arm64 oras v1.5.0 (sha256 `26a0cc897d9237b828c997b767d096798cdb46184183e20765d623edaf3eba95`) unpacked in a scratch directory on `PATH`, `hosts/registry/cross-check.sh` prints `cross-check: ok`.
- [ ] **Step 4: Commit** `test(registry): the parity page renders the same from a Gooey server; docs`.
