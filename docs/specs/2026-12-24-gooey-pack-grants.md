# What a WASM pack may reach

- **Status:** contract for the grants, and for the capabilities `env`,
  `fs`, `net` and `exec`.
- **Builds on:** `docs/specs/2026-12-21-gooey-packs-wasm.md` (the packs
  spec) §1 Rulings 1 and 4, §7 and §11.

## 1. Decisions

1. **A pack reaches nothing until the person who starts the host allows
   it.** The grant is on the command line (`gooey --allow`), or in the
   embedding program (`PackPolicy::grants`). A document cannot grant
   anything, name a grant, or widen one: it is what the grant protects
   against.
2. **Refused at load, not at use.** A pack that imports a capability its
   package has no grant for does not load, and the message says what the
   pack does and the flag that would allow it. Nothing of the pack has run
   by then: the check reads the component's imports.
3. **Asked again at each use.** A grant has a scope (`env:HOME` is one
   variable), and only the use says which resource is wanted.
4. **The decision is a policy's** (Ruling 4): Rego, compiled to WASM, run
   in the host's wasmtime. The default policy allows exactly what was
   granted. An embedding program can put another in its place
   (`PackPolicy::decider`).
5. **What cannot be decided is refused:** a policy that traps, does not
   answer a boolean, or does not compile refuses. A resource longer than
   4096 bytes is refused before any policy is asked, another `decider`
   included: the pack writes it, so the host bounds it.
6. **A grant goes to one package**, named by its `Id` in the document or by
   the digest of its file. By `Id` it goes to whatever file the document
   declares under that `Id`; by digest it goes to those bytes only.
7. **`env` has no whole-environment grant.** The environment is where
   credentials are kept, beside `HOME` and `TERM`
   (`handlers/env/README.md`), so `--allow ID=env` is a usage error. The
   policy holds to it too: a grant that an embedding program makes with an
   empty scope allows nothing.
8. **A document handed to a window that is already open gets no grants.**
   The command line named one document; its grants go with that one.

## 2. The command line

```
gooey --allow PACKAGE=env:NAME[,NAME…] page.gooey
gooey --allow PACKAGE=fs:DIR page.gooey
gooey --allow PACKAGE=net:ORIGIN[,ORIGIN…] page.gooey
gooey --allow 'PACKAGE=exec:NAME=PROGRAM[ ARG…][ ...]' page.gooey
```

`--allow` may be repeated, and works with a run and with `--check`.
`PACKAGE` ends at the first `=` that a capability follows, so an `Id` and a
directory may each hold one. With `--picker` it
is a usage error: no document has been picked yet for it to be about.

```
$ gooey page.gooey
… env.wasm reads environment variables, which this package is not allowed
to do; to allow it, start gooey with --allow gooey.dev/packs/env=env:NAME
```

The `Id` in that message is the document's, and the message is there to be
pasted into a shell. One with a character outside `A-Z a-z 0-9 . _ - / : @ +`
is replaced by the file's digest.

## 3. The policy

`hosts/rust/gooey-host/policy/grants.rego` is the default. `build.sh` tests
it, and compiles it to `grants.wasm`, which is committed and embedded, so
building gooey needs no OPA; CI runs `build.sh` and fails when the
committed file is not what it writes.

| Name | What it holds |
|---|---|
| `input.package` | the package's `Id` |
| `input.digest` | its file's digest, `sha256:<hex>` |
| `input.capability` | `env`, `fs`, `net` or `exec` |
| `input.resource` | what is asked for: the variable's name, the directory as the grant writes it, the origin a request goes to, or the command's name; `null` at load, which asks whether there is any grant |
| `input.arguments` | for `exec`, what the page adds after the command's own arguments; `null` for the rest |
| `data.grants` | `[{package, capability, scope, command}]`; `scope` lists each resource, so an empty one allows nothing; `command` is `{program, args, more}` for `exec` and `null` for the rest |

The entrypoint is `gooey/packs/allow`, a boolean. A policy that needs a
built-in OPA does not compile into WASM cannot run: the host provides none,
and calling one refuses.

`GOOEY_TRACE_PACKS` writes a line per decision, `grant`, with the
capability, the resource and the answer. It never holds a value.

## 4. What a pack imports

The interfaces are in `hosts/wit/capabilities.wit`, package `gooey:host`.
A pack that uses one is built for the world `gooey:host/capable-pack`,
which is `gooey:pack/pack` and those imports; an interface a pack does not
use is not in the component Go links, so `str` still imports none.

`packs::check_imports` returns the capabilities a component's imports need,
or the first import that is neither a runtime import, the types interface
nor a capability's.

### 4.1 `env`: `gooey:host/environment`

```wit
interface environment {
  get: func(name: string) -> result<option<string>, string>;
  names: func() -> list<string>;
}
```

- `get` of a name in scope is the variable, or none when it is unset. Of
  any other name it is an error that lists the names in scope, and does not
  say whether the variable is set.
- `names` is the granted names, sorted, less any the policy refuses.
- Bytes of a value that are not UTF-8 are read as U+FFFD: a WIT string
  holds nothing else.

The pack is `hosts/packs/env`, over the same core as the native
`handlers/env` (`handlers/env/envcore`), so a page changes only its `Id`
and gives the same results. A name outside the grant is a load error in
both; the host words it here. It is read-only:
`env:Set` and `env:Unset` stay native.

WASI's own `wasi:cli/environment` stays empty for every pack. Go's runtime
imports it whatever the pack does, so it can tell the host nothing about
which packs want the environment.

### 4.2 `fs`: `gooey:host/files`

```wit
interface files {
  root: func() -> result<string, string>;
}
```

The files come through WASI: the granted directory is preopened, read-only,
as the pack's `/`, and `root` answers `/`. WASI keeps the pack inside it,
links included. The interface is there because every Go program imports
WASI's file system, so that import cannot say which packs want files. A
pack that does not import `files` gets no directory, whatever it was
granted.

- A grant names one directory, relative to where `gooey` was started. A
  package with two is refused at the load, and so is one whose directory
  cannot be read.
- The directory is decided at the load and again at each event call.
- **Only an event call reads files** (packs spec §7.5). For any other call
  `root` is an error and there is no directory: a file can make its reader
  wait (a slow disk, a FIFO), and the page waits for those calls.

The pack is `hosts/packs/fs`, over the same core as the native
`handlers/fs` (`handlers/fs/fscore`): `Read`, `List`, `Stat` and `Glob`,
with the same results, less that bytes which are not UTF-8 are read as
U+FFFD, and that `List`, `Stat` and `Glob` give `json`, so a page can put
a directory straight into the rows of a list
(``{{fs:List `.` | into .Files}}``, packs spec §4). `Write` and `Append`
stay native.

### 4.3 `net`: `wasi:http/outgoing-handler`

The standard interface, so a pack in any language can use its own WASI HTTP
client. The host's sender is wasmtime-wasi-http's, with the TLS
configuration of the pack registry's fetches (rustls on ring, the
platform's certificate verifier).

- **A resource is an origin**, `scheme://host[:port]`, http or https, with
  the host in lower case and a default port left out. A grant that is more
  than an origin (a path, a query, a user name) is a usage error, not a
  wider or narrower grant than it reads.
- **Every request is decided**, by the origin the host is about to connect
  to. The address connected to is taken from that same origin, so no second
  parser can read the pack's text another way. The host follows no
  redirect. A pack that follows one makes a new request, which is decided
  like any other.
- A name is granted, not the machine behind it: `https://a.example` reaches
  whatever `a.example` resolves to at that moment.
- A refused request is wasi:http's `HTTP-request-denied`.
- **Only an event call sends one** (packs spec §7.5). In any other call
  every request is refused.
- No timeout a pack asks for outlasts its call.
- The host uses no proxy settings and keeps no cookies or connections
  between requests.

The pack is `hosts/packs/net`, over the same core as the native
`handlers/net` (`handlers/net/netcore`): `Get`, with the same results, less
that bytes which are not UTF-8 are read as U+FFFD and that the text of a
failed connection is the host's. `hosts/packs/wasihttp` is the
`http.RoundTripper` it needs: Go's own transport opens sockets.

### 4.4 `exec`: `gooey:host/commands`

```wit
interface commands {
  record command { name: string, takes-arguments: bool }
  allowed: func() -> list<command>;
  record output {
    stdout: list<u8>,
    stderr: list<u8>,
    ended: result<s32, string>,
  }
  run: func(name: string, arguments: list<string>, combined: bool) -> result<output, string>;
}
```

It is not `gooey:host/process`: that one gives a program the terminal, and
is the player's.

- **The person names each command and writes what it runs.** A page and a
  pack know the name and can name no program:
  `exec:status=git status --short` is `` {{sys:Run `status`}} ``.
- **No shell.** The command is split at spaces, and each argument a page
  adds is one argument. A program that needs more goes in a script.
- **A page adds arguments only where the command ends in `...`**
  (`exec:log=git log ...`). What they can make the program do is then the
  page's choice, so it is written out in the grant.
  They are at most 64 KiB in all; the policy is asked about them.
- Two commands of one name are refused at the load.
- The program starts in the directory `gooey` was started in, with an empty
  stdin, no terminal, and only the variables in `commands.rs`
  `ENVIRONMENT` (its search path, home, user, language and time zone, and
  what Windows programs need to start). The rest of the environment can
  hold secrets.
- It may take 30 seconds. Then its process group is asked to stop, and
  killed 2 seconds later. The first `result_bytes` of each stream are kept
  and the rest is read and dropped.
- **It ends with the page:** when the host closes, every group is killed.
  A `gooey` that is itself killed cannot do that. On Windows only the
  program is killed, and not what it started.
- **Only an event call runs one** (packs spec §7.5).

The pack is `hosts/packs/exec`, over the same core as the native
`handlers/exec` (`handlers/exec/execcore`): `Run`, with its `capture=` and
`jq=` options. One rule is the pack's own: a page writes `` `--` `` before a
bound first argument, because a call carries values and not which of them
the page wrote as literals, so without it a value could be read as an
option. Without the `--` the site is a load error that says so.

## 5. Left open

- **A page opened with no command line** (a double click, the picker): it
  gets no grants, and a page that needs one shows §2's message. Whether the
  host may ask the person, and remember the answer, was the owner's
  decision: it asks (2026-12-24, "Make them ask"; #793, not built yet). A
  remembered answer would have to be kept by digest: an `Id` is
  whatever the next document says it is.
