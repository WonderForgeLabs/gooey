# Running a Gooey app under a WASI host

`gooey FILE.gooey` runs a markup-only document in the terminal it is
started from. Below that, a Go program builds for WASI and runs under any
WASI runtime. Both are here.

## `gooey`: run a document

```sh
(cd hosts/player && OUT=$PWD/target ./build.sh)   # the player component
export GOOEY_PLAYER_WASM=$PWD/hosts/player/target/player.wasm
hosts/web/build.sh                                 # the Web engine's page
export GOOEY_WEB_PAGE=$PWD/hosts/web/dist/page.html
(cd hosts/rust && cargo build --release --locked -p gooey)
hosts/rust/target/release/gooey hosts/player/samples/hello.gooey
```

`hosts/player/samples/more` has larger pages to open: a form that checks
itself, an order, a story, a poster and a file reader.
[`hosts/functions`](functions/README.md) has one pack in Rust, TypeScript,
Python, C# and Go, to copy for a pack of your own.

The `gooey` build embeds the player and the page, and fails unless
`GOOEY_PLAYER_WASM` and `GOOEY_WEB_PAGE` are the absolute paths of
`player.wasm` and `page.html`. `hosts/web/build.sh` needs Node 24 and
pnpm. On Linux the build also needs WebKitGTK's development files
(`libwebkit2gtk-4.1-dev` on Debian and Ubuntu). `cargo build -p gooey
--no-default-features` builds a console-only `gooey`, which needs
neither the page nor WebKitGTK.

The build compiles the player to native code for the system it builds for
(`hosts/rust/gooey/build.rs`), so `gooey` starts without compiling it.
Build on a machine of the processor architecture you build for; another
system on that architecture is fine. The compiled player is part of the
executable, not a file `gooey` writes and reads back. The compiler stays in
`gooey`, for a document's WASM packs: it compiles those when they load.

`gooey` is one standalone binary. It embeds the player, a Go component
(`hosts/player`) that exports `wasi:cli/run`, and runs it on the
`wasmtime` crate. The host protocol is the WIT world `gooey:host` in
`hosts/wit` (world `player`: it imports `packs`, `process`, `terminal` and
`view`). The WASI WIT it
depends on is wasmtime-wasi's, in `hosts/wit/deps`.

- `gooey [--allow-process] FILE` runs the document. `--allow-process`
  grants the `process` import to `host.Run`. It is no sandbox: the player
  may run any program on this machine with any arguments, and nothing
  contains the child. The child runs as your user, with `gooey`'s whole
  environment (not only the player's variables), and can reach any file
  you can. The host checks only the child's starting directory, a path
  under the document's directory with no `..`, and does not resolve
  symlinks, so even that directory can be outside it
  (`hosts/rust/gooey-host/src/process.rs` `ProcessHost`). It is off by
  default, and Windows refuses it with a usage error: the terminal cannot be handed
  to a child there, because the host has no stdin reader it can pause
  (`hosts/rust/gooey-host/src/terminal.rs` `process_grant`). No markup
  document in milestone 1 can call `host.Run`, so the flag grants nothing
  a document can use yet (#656).
- `gooey --check FILE` loads the document and prints its load errors, with
  no terminal needed. `gooey --version` prints the version.
- `gooey serve FILE` draws nothing: it answers web requests of this machine
  with the functions of the document's WASM packages, and keeps them warm
  ([docs/functions.md](../docs/functions.md)).
- The document's directory is preopened read-only as `/`, so the document
  reads files beside it and nothing outside. A symlinked document resolves
  to its target's directory (`hosts/rust/gooey/src/args.rs` `document`).
  The page's `<x:Property>` declarations are its state
  (`hosts/player/load` `Document`). The `str`, `sets`, `env`, `fs` and
  `net` namespaces are granted. The player has no network, so a `net`
  call fails when it runs, with the namespace's `ERROR: …` result; the
  document still loads.
- A console run follows the terminal's size. WASI has no resize notice,
  so the running app asks the host for the size ten times a second
  (`terminal.size`) and lays the page out again when it changed.
- The player's environment is `COLUMNS`, `LINES`, `TERM`, and those of
  the colour variables that `term/color.go` `colorDepthFrom` reads and
  that are set (`gooey-host` `terminal::color_env`): the value where it
  names a terminal or a version, and only `1` where it is a path or an
  identifier. So a 24-bit terminal draws in 24-bit colour. When `TERM` is unset, `gooey` passes
  `TERM=xterm-256color`, so the app still picks 256 colours: Windows
  consoles set no `TERM`. `gooey-host` passes `TERM` only when it is set.
- Before a console run starts, `gooey` asks the terminal what it can draw,
  for at most half a second (`gooey-host` `terminal::probe`): the player
  cannot ask, because WASI gives it no read with a deadline. The answer
  reaches the player as `GOOEY_GRAPHICS` (`kitty` or `sixel`),
  `GOOEY_CELL` (a cell's pixels, `10x20`) and `COLORTERM`. With a graphics
  protocol a page's pictures are drawn in pixels, and else in half blocks.
  Keys pressed before the answer comes are lost.
- Exit codes: 0 on a normal run; 1 when the document fails to load, the
  player exits non-zero for any reason, or the terminal cannot enter raw
  mode (the error prints after the terminal is restored); 2 for a usage
  error, a missing file, or no terminal on stdin or stdout; 128 plus the
  signal's number when SIGTERM, SIGHUP, SIGINT or SIGQUIT ends it on unix
  (the terminal is restored first). A SIGINT or SIGQUIT that comes while a
  child has the terminal is the child's, and `gooey` goes on. The player's own non-zero code does not
  reach `gooey`. The component imports `wasi:cli/exit`'s `exit`, which
  carries only success or failure, and not `exit-with-code` (measured
  2026-12-21 with componentize-go v0.5.4: the names in the built
  `player.wasm`, and a player that called `os.Exit(3)`, and one that
  panicked, both made `gooey --check` exit 1).
- What the player writes to stderr in a console run prints after the
  terminal is restored, its controls escaped. `gooey` keeps the last
  1 MiB of it; when there was more, a line before it says how many bytes
  were dropped (`gooey-host` `terminal::held_stderr`). A panic of `gooey`
  itself prints last, and when it ends the run the exit code is 101
  (`terminal::RawTerminal`). With stderr sent somewhere other than a
  terminal, the panic is written there at once.

`hosts/player/build.sh` needs componentize-go on `PATH` and Go 1.27.1 or
later, which every build in this Go workspace needs
([ADR-001](../docs/ADR/001-wasm-core-and-rust-host.md), Consequences).
CI builds the artifacts in Surface 7 of the Web engine spec
(`docs/specs/2026-12-21-gooey-web-engine.md`): Windows (MSVC, with the
Web engine), Linux with the Web engine (WebKitGTK linked dynamically),
Linux console-only (musl, static) and macOS (arm64). The jobs are
`gooey-binaries`, `gooey-linux` and `gooey-macos` in
`.github/workflows/ci.yml`. Each result opens a sample with `--check` on
its own system; `gooey-windows` does that for the Windows one.

## Engines, the picker and `register`

The surfaces are in `docs/specs/2026-12-21-gooey-web-engine.md`, which
refines the runner design, `docs/specs/2026-12-21-gooey-runner-design.md`.

`gooey` has two engines:

- **Console**, the default from a shell: the document runs in the
  terminal `gooey` started in, as above.
- **Web**: `gooey --engine web FILE.gooey` opens a desktop window (`wry`
  and `tao`, crate `hosts/rust/gooey-web`) and draws the running app in
  it. The player runs the App as in the console, on a 120 × 40 grid into
  a sink, and publishes a JSON mirror of its tree (`gooey.view.v0`). The
  page (`hosts/web`, embedded in `gooey`) draws that tree and sends the
  window's keys, clicks and pastes back. Closing the window ends the run.
  A page with controls has a "Native controls" switch at the window's
  lower edge, F9 on the keyboard: it changes between the terminal's cells
  and a desktop's buttons, boxes and fields while the page runs.
  The Web engine needs a desktop. On Linux, when `DISPLAY` and
  `WAYLAND_DISPLAY` are both unset or empty, or GTK cannot reach the
  display, `gooey` says so, names `--engine console` and exits 2.

**The picker.** `gooey --picker FILE.gooey` is the command a file
manager runs for a double-clicked document. It shows a window with the
document's name and the two engines. Web turns that window into the
app's window. Console opens a terminal that runs `gooey FILE.gooey`.
When that run exits non-zero, the terminal stays open, shows the exit
code and waits for Enter (on Windows, for any key). The terminal is, on
Linux, the first that exists of `$TERMINAL` (only when its name is one
`gooey` knows), `x-terminal-emulator`, `gnome-terminal`, `ptyxis`,
`kgx`, `konsole` and `xterm`; on Windows, a new `cmd.exe` console; on
macOS, Terminal. "Always use this for .gooey files" remembers the
engine, and the next double-click uses it with no picker. `gooey
settings --forget` clears it. The remembered engine is one line,
`console` or `web`, in `gooey/engine` under the user's config directory:
`$XDG_CONFIG_HOME` or `~/.config` on Linux, `%APPDATA%` on Windows,
`~/Library/Application Support` on macOS. Finder starts an app bundle
with no file name and sends the document as an event, so on macOS
`gooey --picker` with no file waits for the document. On other systems
`--picker` with no file is a usage error.

**The grants.** A window run, from `--engine web` or from the picker,
gets the grants of a shell run without flags: the document's directory
read-only as `/`, no processes and no network. `--allow-process` is for
the console engine only; with `--engine web` it is a usage error. The
page loads only from `gooey`'s own URL (`gooey://localhost/`, on Windows
`http://gooey.localhost/`), and `gooey` serves it with a content policy
that blocks every network request.

**`gooey register`** makes `gooey` the handler for `.gooey` files, for
the current user, with no root or admin. A second `register` changes
nothing. `gooey unregister` undoes `register` as each system's item
below says, and is not an error when nothing is registered.

- **Linux:** `register` writes `~/.local/share/mime/packages/gooey.xml`
  (type `application/x-gooey`, glob `*.gooey`) and
  `~/.local/share/applications/gooey.desktop` (`Exec=<gooey> --picker
  %f`), under `$XDG_DATA_HOME` when it is set. Then it runs
  `update-mime-database`, `update-desktop-database` and `xdg-mime
  default gooey.desktop application/x-gooey`. A missing tool is reported
  and skipped. `unregister` removes the two files by name, without a
  check that `register` wrote them, and runs the first two tools again.
  It leaves the `application/x-gooey=gooey.desktop` line that `xdg-mime
  default` wrote in `mimeapps.list`; once the desktop entry is gone, that
  line names nothing.
- **Windows:** under `HKEY_CURRENT_USER\Software\Classes`, `.gooey`
  names `Gooey.Document`, whose `shell\open\command` is
  `"<gooey.exe>" --picker "%1"`. `unregister` deletes the
  `Gooey.Document` tree. It clears the value of `.gooey` only when that
  value is still `Gooey.Document`, and deletes `.gooey` only when nothing
  else is in it.
- **macOS:** `register` writes the app bundle `~/Applications/Gooey.app`
  (a copy of `gooey`, and an `Info.plist` that declares the `.gooey`
  document type), signs it ad hoc with `codesign`, registers it with
  LaunchServices and makes it the default handler. `unregister`
  unregisters the bundle and removes it. The bundle is not notarized.

Surface 5 of the Web engine spec has each system's details, the
registry values and the plist keys included. A console-only `gooey`
(built with `--no-default-features`) refuses `register`: a registered
document opens with `--picker`, which needs the window.

**Exit codes of a window run:**

- 0 when the window is closed after a normal run, or when the App quits
  (the App's own non-zero code cannot reach `gooey`, as above). A pick of
  Console ends the picker's process with 0; the console run's code shows
  in its terminal.
- 1 when the document fails to load or the player fails, and for Cancel
  or a closed picker. The error shows in the window, and the exit comes
  when the window is closed.
- 2 for a usage error: no desktop, `--engine web --allow-process`,
  `--picker` with no file outside macOS, or no document within five
  seconds on macOS.

A double-clicked document has no stderr that anyone reads, so its errors
show in the window. On Windows, an error from before the window shows in
a message box.

`demo/` is a page to type into whose results all come from WASM packs, and
a script that checks that they do ([demo/README.md](demo/README.md)).

## WASM packs

How the page, the host and the packs fit together, which languages can
write a pack, and what may call what is [docs/wasm.md](../docs/wasm.md);
this section is how to build and run them.

A document can run a pack as a WASM component instead of the host's
native copy. It names the component in `<Gooey.Packages>` by a path
beside the document (or by a `gooey://` URL, "Pack registry" below) and
its sha256 digest, and points its `xmlns` prefix
at the package's Id; the body does not change
([the contract](../docs/specs/2026-12-21-gooey-packs-wasm.md) §6):

```xml
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:str="gooey.dev/packs/str">
  <Gooey.Packages>
    <Package Id="gooey.dev/packs/str" Mode="wasm"
             Source="str.wasm" Digest="sha256:…"/>
  </Gooey.Packages>
  <Text>{{str:Upper `hi`}}</Text>
</Gooey>
```

A `wasm` Id may not name a native package: an Id holding
`gooey.dev/handlers/` or `wonderforge.io/gooey/` is refused, and so is
one the host registered natively.

- **The pack module** is `hosts/packs`, a Go module of its own (as
  `hosts/player` is). Each pack's logic is the pure Go core its native
  provider wraps (`handlers/str/strcore`, `handlers/sets/setscore`), so
  the two builds give the same results; `packrt` turns a core into the
  `gooey:pack/functions@0.1.0` export (`hosts/wit/deps/gooey-pack`).
  `fixture/` is the tests' pack, one function per way a pack can fail.
  `math/`, `chart/`, `dates/` and `cipher/` are samples of a pack of your
  own: each is a pure Go core with its tests and a `main.go` that
  registers it, and nothing in `gooey` knows them. `stocks/` is a larger
  one, which also draws pictures.
- **`build.sh`** builds one `.wasm` per pack, and `digests.txt` (the digests of all but the fixture) into
  `$OUT` (default `target/`), with the sample pages of
  `hosts/player/samples/modules` beside them, their digests filled in. It regenerates the
  committed bindings in `hosts/packs/wit` first. It needs what
  `hosts/player/build.sh` needs:

  ```sh
  (cd hosts/packs && OUT=$PWD/target ./build.sh)
  cat hosts/packs/target/digests.txt   # the Digest values to declare
  gooey hosts/packs/target/budget.gooey
  ```

  The pages are `budget`, `diner`, `trip` and `secret`; `folder`, which asks
  to read the folder it is in; `tampered`, which
  `gooey` refuses because its digest is not its pack's; and `download`,
  whose pack comes from GitHub's registry (see Pack registry, below), so
  it pins a published digest and not your build's. Whoever changes
  `hosts/packs/dates` moves that pin once the change is on `main`: the
  `packs-publish` job warns that it is behind, and
  `gooey pull gooey://ghcr.io/wonderforgelabs/gooey-packs:dates` prints
  the new one. The `gooey-windows` job loads the page as it is committed,
  so a digest that nothing published shows red there. That check is not
  required, and auto-merge does not wait for it, so look at it before you
  merge. A change that the published pack cannot load under, such as one to
  its WIT world, is red there until `main` has published new packs: merge
  it, then move the pin in a pull request of its own. Until then
  `packs-publish` stays green and warns that the page is behind.

  `stocks` is a play-money game of buying low and selling high over live
  prices from CoinGecko. No real trade can be placed. It opens only when you
  allow it that one address, which it asks you for, or you can say so
  yourself:

  ```sh
  gooey --allow gooey.dev/packs/net=net:https://api.coingecko.com hosts/packs/target/stocks.gooey
  ```

- **What a pack may import:** the type-only `gooey:pack/types@0.1.0`
  and the WASI interfaces Go's runtime imports, `gooey-host`
  `packs::RUNTIME_IMPORTS`, at any `0.2` version, and the capabilities
  below. Any other import is a
  load error naming it (`packs::check_imports`). The WASI interfaces reach
  nothing: no arguments, environment, preopened directory or network,
  an empty stdin, stdout discarded, and a clock that never waits, so
  `time.Sleep` runs the call out of fuel instead of blocking. Only
  `utf8` string encodings load.
- **A function called for an event may wait** (a file, a server): it runs on
  an instance and a thread of its own, where the clock waits too, for up
  to `event_time`, and its result comes to the page when it ends. The page
  goes on meanwhile, and up to `events` calls of one pack run at once.
- **What a pack may reach** is only what you allow when you start
  `gooey` ([the contract](../docs/specs/2026-12-24-gooey-pack-grants.md)).
  A page cannot allow itself anything. A pack that wants something it was
  not allowed does not load, and the error gives the flag:

  ```sh
  gooey --allow gooey.dev/packs/env=env:USER,TERM page.gooey
  gooey --allow gooey.dev/packs/fs=fs:docs page.gooey
  gooey --allow gooey.dev/packs/net=net:https://api.example.com page.gooey
  gooey --allow 'gooey.dev/packs/exec=exec:status=git status --short' page.gooey
  gooey --allow acme:invoice=pack:acme:words page.gooey
  ```

  A page can also ask: a `<Want Access="fs:docs"/>` in its `<Package>` says
  what the pack wants, in the same words. Opened with no `--allow`, by a
  double click say, `gooey` shows that before anything of the page runs, and
  opens it once you allow it. It remembers a yes for that page until a pack
  or what it wants changes; `gooey settings --forget-access` forgets them all.

  In `--allow` the package is named by its `Id` in the document, or by its
  `sha256:…` digest to allow those bytes only. `env` lets a pack read the
  variables named, and there is no way to allow them all; `fs` lets it read
  the files under one directory, and change nothing; `net` lets it send
  requests to the addresses named, and a server cannot send it on to
  another; `exec` lets it run the command you wrote, by the name you gave
  it, and add arguments only if the command ends in `...`; `pack` lets it
  call another package of the page, which goes above it in
  `<Gooey.Packages>` and, for now, may reach nothing itself. With
  `--strict` (or `GOOEY_STRICT=1`, for a double click) no package calls
  another, and a page can ask for the same with
  `<Gooey.Packages Strict="true">`. An Open Policy
  Agent policy decides (`gooey-host/policy/grants.rego`), at the load and
  again at each use; `gooey-host/policy/build.sh` compiles it to the
  committed `grants.wasm`.
- **`GOOEY_TRACE_PACKS=FILE`** makes `gooey` write one line per load,
  check, grant decision and call to FILE, with the arguments, the answer and the fuel used
  (`packs::PackEvent`). It holds what the document passes, typed text
  included, so it is off unless set.
- **The limits** are `gooey-host` `PackLimits::default`; its fields are
  the full list. Among them, per pack: fuel per call, a wall-clock
  deadline per call, a total of call time per run, the memory of one
  instance and of the packs it called, the store's instance, memory and
  table counts, how many packs deep a call may go, the file's
  size, and the size of a result, message and random read; and per run,
  the number of packages a document may load, which also bounds the
  components compiled, a failed load's included. A trap, or a call past
  its fuel, memory or deadline, renders as
  `ERROR: <prefix>:<Fn>: <message>` where the value goes, and the next
  call gets a new instance. After `failures` failing calls, or
  past its total call time, the pack is disabled for the run. A load
  error stops the document, as any load error does.
- **Parity.** The player's `--snapshot COLSxROWS` mode (its argv, not
  `gooey`'s) prints a document's first frame on stdout.
  `hosts/packs/testdata/parity-page.gooey` is rendered that way natively
  (`load.TestTheParityPageRendersNatively`) and through `str.wasm` and
  `sets.wasm` (`gooey-host/tests/parity.rs`), and both must equal
  `parity-page.txt`.

## Pack registry

A `Source` can also name a pack on a Gooey server:
`gooey://<host>[:<port>]/<name>`, where `<name>` is an OCI repository
name ([the design](../docs/specs/2026-12-22-gooey-pack-registry.md); the
form and its errors are the packs spec's §6.1 and §6.2). The URL holds no
tag, digest, userinfo, query or fragment. The `Digest` attribute stays
the pin:

```xml
<Package Id="gooey.dev/packs/str" Mode="wasm"
         Source="gooey://packs.lan/gooey/str" Digest="sha256:…"/>
```

- **The server** is `gooey-registry` (`hosts/registry`, a Go module of
  its own). It serves a directory that holds one OCI image layout per
  name, over the read-only OCI distribution API. `-addr` defaults to
  `127.0.0.1:5000`. Any Go server can mount the same handler,
  `registry.Handler(root)`, at `/v2/`. It accepts only `GET` and `HEAD`,
  and sends no CORS headers.

  ```sh
  (cd hosts/registry && go run ./cmd/gooey-registry -addr 0.0.0.0:5000 /srv/packs)
  ```

- **Publishing** is `oras push --oci-layout` into that directory, on the
  server's machine:

  ```sh
  (cd hosts/packs/target &&
    oras push --oci-layout /srv/packs/gooey/str:v1 \
      str.wasm:application/vnd.gooey.pack.v1+wasm)
  ```

- **`gooey pull gooey://HOST[:PORT]/NAME:TAG`** (or `…/NAME@sha256:<hex>`)
  reads the manifest, fetches its one pack layer into the cache, and
  prints the two attributes to declare:
  `Source="gooey://HOST[:PORT]/NAME" Digest="sha256:…"`. Only a pull reads
  a tag; a load reads no manifest. A pull always reads the server.
- **A load** on a cache miss sends one `GET /v2/<name>/blobs/<Digest>`
  to the host the `Source` names, hashes the bytes as they arrive, and
  caches them only when they equal `Digest`. It uses `https`, or `http`
  for a loopback host or a host in `GOOEY_INSECURE_REGISTRIES`
  (comma-separated `host[:port]`, an IPv6 host in brackets and matched
  by address; an entry with no port matches every port). A redirect must stay on the `Source`'s scheme, host and port, at
  most 5 times. A load error names the `Source`.
- **GitHub's registry** works too, for a public package:
  `gooey://ghcr.io/OWNER/NAME`. It gives any guest a token and sends the
  bytes from `pkg-containers.githubusercontent.com`; `gooey` allows both
  for `ghcr.io` only (`gooey-host` `PackPolicy::public_registries`).
- **Pack stores** are directories of packs that came with the machine, for
  an image or an appliance that ships `gooey`. `GOOEY_PACK_STORES` lists
  them, separated as `PATH` is (a relative one is left out). `gooey` looks
  for a `gooey://` source in each store, then in the cache, and only then
  asks the server. A store is laid out as the cache is, one file
  `sha256/<hex>` for each pack:

  ```sh
  mkdir -p /srv/gooey-packs/sha256
  while read -r digest file; do
    cp "hosts/packs/target/$file" "/srv/gooey-packs/sha256/${digest#sha256:}"
  done < hosts/packs/target/digests.txt
  GOOEY_PACK_STORES=/srv/gooey-packs gooey --offline page.gooey
  ```

  `gooey` only reads a store. An entry whose bytes are not its digest's is
  passed over and stays there.
- **`--offline`**, or `GOOEY_OFFLINE` set to a value that is not empty
  and not `0`, reads the stores and the cache only. A miss is a load error:
  `<source>: <digest> is not in the pack cache, and gooey is offline`. With
  stores it says `is not in a pack store or the pack cache`, and names each
  store whose entry it passed over, with the reason. A machine with no user
  cache directory has the stores alone: there it says
  `is not in a pack store`.
  `gooey pull` ignores `GOOEY_OFFLINE` and takes no `--offline`: given
  one, it exits 2 with its usage error.
- **The cache** is `gooey/packs/sha256/<hex>` under the user cache
  directory that the `dirs` crate's `cache_dir` gives: `$XDG_CACHE_HOME`
  or `~/.cache` on Linux, `~/Library/Caches` on macOS, `%LOCALAPPDATA%`
  on Windows. Each load checks the entry's digest again, so `gooey`
  fetches a corrupted entry again and does not run it.
- **Compiled packs** are in `gooey/compiled`, beside it, whichever way the
  pack came. A pack is compiled the first time `gooey` meets its bytes.
  Measured on four x64 cores, `str` takes 1.0 s to load then and 0.03 s
  after that, and `net` 3.4 s and 0.17 s. Each file has a checksum, and a
  damaged one is compiled again. `gooey` keeps the directory below about
  512 MB, and it may be deleted at any time.
- **Our own packs** are at `gooey://ghcr.io/wonderforgelabs/gooey-packs`,
  all in one package, which `ci.yml`'s `packs-publish` job fills from
  `main` with `hosts/packs/publish.sh`. `gooey pull` gives the line for a
  page:

  ```sh
  gooey pull gooey://ghcr.io/wonderforgelabs/gooey-packs:str
  ```

  The tag `str` is the newest one. A page pins the digest, and each
  published digest keeps a tag of its own, so an older page keeps loading.
  `hosts/packs/check-published.sh` loads them all as a guest.
- **No credentials.** `gooey` sends none of yours. A 401 or 403 is a load
  error: `<source>: the server asks for credentials; gooey sends none`.
- **An embedder** opts in: `gooey-host` `PackPolicy::remote` is `false`
  by default, and the `gooey` binary sets it. `gooey-host` reads no
  `GOOEY_*` variable; the `gooey` binary fills `offline`, `stores` and
  `insecure_registries` from them.
- **Tests.** `gooey-host/tests/remote.rs` and `gooey/tests/pull.rs` run
  the fetch, the cache and `gooey pull` against an in-test server, and
  `gooey-host/tests/parity.rs` renders the parity page from one.
  `hosts/registry/cross-check.sh` runs the real path: `oras` publishes
  `str.wasm`, `gooey-registry` serves it, and `gooey` pulls and checks it.

# Running a Gooey app as a WASI module

A Gooey terminal app builds for WASI with the standard Go toolchain and
runs under any WASI runtime:

```sh
GOOS=wasip1 GOARCH=wasm go build -o /tmp/state.wasm ./cmd/state
(cd hosts/rust && cargo build --release --locked -p gooey-host)
hosts/rust/target/release/gooey-host /tmp/state.wasm cmd/state
```

## What the host does

WASI gives a module stdin, stdout and stderr, arguments, environment
variables, preopened directories and clocks, but no terminal control. So
the program that launches the module does that part:

- **Raw mode.** The host puts the terminal in raw mode (no echo, no line
  buffering) before the module starts. `term` does not try on `wasip1`.
- **Size.** The host passes it in `COLUMNS` and `LINES`. WASI has no
  resize notice, so a module sees a resize only when its host gives it
  something to ask: the module registers that with `term.SetSizeSource`,
  as `gooey`'s player does over `gooey:host/terminal`. A Preview 1 module
  under `gooey-host` has no such import, and keeps the size it started
  with.
- **Cleanup.** When the app ends, the host turns off mouse tracking,
  bracketed paste, the alternate screen and the hidden cursor, then
  restores the terminal. An app that is killed never runs its own
  cleanup. On unix, `gooey` and `gooey-host` also do this when SIGTERM,
  SIGHUP, SIGINT or SIGQUIT ends them, then exit with 128 plus the signal's
  number (`terminal::restore_on_signal`). SIGKILL leaves the terminal as
  the app left it. What the host prints while the app is on the
  alternate screen is erased with it, so `gooey` and `gooey-host` print
  the report of a panic of their own only once the terminal is restored.
- **Files.** The app's own files (for `cmd/state`, `state.gooey`) come
  from a preopened directory mapped to the module's `/`.

`term` on `wasip1` reads stdin and writes stdout (`term.FromFiles`), and
waits for input with WASI's `poll_oneoff` instead of a blocking read: a
WASI module runs on one thread, and a blocking read of stdin would stop
every goroutine until a key arrived.

## The hosts here

- `rust/` (`gooey-host`, the library and the Preview 1 CLI; `gooey`, the
  standalone runner): the reference host, on the `wasmtime` crate.
  `gooey-host APP.wasm [DIR]` does the steps above itself: raw mode and
  the size through `crossterm`, the reset when the module returns, on a
  panic and on the signals under Cleanup, DIR read-only as `/`, and only
  `COLUMNS`, `LINES`, `TERM` (when it is set) and the colour variables
  as `gooey` passes them (above) in the module's environment.
  - `gooey-host` takes no `--allow-process`: a Preview 1 module has no
    process import. `host.Run` on `wasip1` calls the runner registered
    with `host.SetRunner`, and the player component registers one that
    uses the `gooey:host` `process` import (see `gooey` above).
  - The commands CI's `rust-inputs` and `rust` jobs run are in the root
    `CLAUDE.md`, Verify.
- `wasmtime/run.sh`: the Wasmtime CLI with the steps above.
- `dotnet/WasmHost`: a demo host in .NET on the Wasmtime NuGet package.
  It does the same steps from C#. .NET's console writes its own
  keypad-mode sequences at start and exit; they are harmless to Gooey.

The Rust host is where the rest of Gooey's own imports (the
network, `$HOME`, a process whose output is captured) land (#633).

## Which demos run

Measured 2026-12-21 on linux/arm64 with `gooey-host`: every `cmd/*` and
`apps/*` builds with `GOOS=wasip1`. These start, take keys and quit
cleanly: `cmd/` browser, cards, colors, finder, logview, markuplog,
pixels, probe, props, reader, state, sysmon, toolkit, typeahead, and
`apps/` intro, introdeck, introtarget, scene, soundboard, store, synth,
wysiwyg. `cmd/browser` and `cmd/markuplog` look for files from the repo
root, so DIR is the root for them. `cmd/browser` launches each demo with
`go run` through `host.Run`. Under `gooey-host` that call has no runner,
so the browser lists the demos but cannot launch one until it builds as a
component (#652).

The rest stop at start on something a WASI module does not have:

- `cmd/prefs`: no `$HOME` or `$XDG_CONFIG_HOME` (the host passes neither).
- `apps/gitui`: runs `git` through the `exec` pack, which captures the
  output; `host.Run` hands over the terminal instead, so gitui waits for a
  capturing process import.
- `apps/kanban`, `apps/dynamic-activities`: reach Temporal over the network
  (kanban also starts a companion process).
