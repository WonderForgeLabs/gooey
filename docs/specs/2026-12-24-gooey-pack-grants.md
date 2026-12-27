# What a WASM pack may reach

- **Status:** contract for the grants, for the capabilities `env`, `fs`,
  `net` and `exec`, for asking on the screen, and for one pack calling
  another.
- **Builds on:** `docs/specs/2026-12-21-gooey-packs-wasm.md` (the packs
  spec) §1 Rulings 1 and 4, §7 and §11.

## 1. Decisions

1. **A pack reaches nothing until the person who starts the host allows
   it.** The grant is on the command line (`gooey --allow`), or in the
   embedding program (`PackPolicy::grants`). A document cannot grant
   anything or widen a grant: it is what the grant protects against. It can
   ask (§5).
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
gooey --allow PACKAGE=pack:PACKAGE page.gooey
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
| `input.capability` | `env`, `fs`, `net`, `exec` or `pack` |
| `input.resource` | what is asked for: the variable's name, the directory as the grant writes it, the origin a request goes to, the command's name, or the `Id` or the digest of the package to call; `null` at load, which asks whether there is any grant |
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

- A grant names one directory, relative to where `gooey` was started (to the
  page, for a `<Want>`, §5). A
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
  wider or narrower grant than it reads. So is one with a `*`, here and in the
  name of a variable (§4.1): nothing is matched by a pattern.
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
- The program starts in the directory `gooey` was started in (the page's, for
  a grant given on the screen, §5), with an empty stdin, no terminal, and only the variables in `commands.rs`
  `ENVIRONMENT` (its search path, home, user, language and time zone, and
  what Windows programs need to start). The rest of the environment can
  hold secrets.
- It may take 30 seconds. Then its process group is asked to stop, and
  killed 2 seconds later. The first `result_bytes` of each stream are kept
  and the rest is read and dropped.
- **It ends with the page:** when the host closes, every group is killed.
  A `gooey` in a terminal does so too on SIGHUP (the terminal's window was
  closed), SIGTERM, SIGINT and SIGQUIT. One that is killed outright cannot. On Windows only the
  program is killed, and not what it started.
- **Only an event call runs one** (packs spec §7.5).

The pack is `hosts/packs/exec`, over the same core as the native
`handlers/exec` (`handlers/exec/execcore`): `Run`, with its `capture=` and
`jq=` options. One rule is the pack's own: a page writes `` `--` `` before a
bound first argument, because a call carries values and not which of them
the page wrote as literals, so without it a value could be read as an
option. Without the `--` the site is a load error that says so.

## 5. Asking on the screen

The owner's decision of 2026-12-24 ("Make them ask", #793): a page opened
with no command line, by a double click or the picker, asks for the access
its packs want.

**What a page says.** A `wasm` `<Package>` holds any number of `<Want>`
elements, each with one attribute, `Access`: what follows `PACKAGE=` in
`--allow` (§2).

```xml
<Package Id="gooey.dev/packs/fs" Mode="wasm" Source="fs.wasm" Digest="sha256:…">
  <Want Access="fs:docs"/>
</Package>
```

A `<Want>` is a request. It grants nothing, and decision 1 stands: only a
person grants.

**When gooey asks.** Before a run in a terminal or a window, when the page
wants something, no `--allow` was given for it, and it was not allowed the
same before. `--check` asks nobody. A page with an `--allow` gets what that
says and is not asked about, as before. A page without a `<Want>` is refused
at the load, as before (decision 2).

**Before anything runs.** The host reads the wants first, with the player's
`--wants` (`load.Wants`), which reads the page and loads no pack. The player
that draws the page starts after the answer. So nothing of the page is on the
screen with the question, and no pack is running.

**The words are gooey's** (`hosts/rust/gooey/src/access.rs`). The page
chooses only what is wanted:

| `Access` | What it means | The line |
|---|---|---|
| `env:USER,TERM` | names of letters, digits, `_`, `(` and `)` only | read your environment variables USER, TERM |
| `fs:docs` | a folder that exists, relative to the page's, every link followed | read the files in `/home/me/pages/docs` |
| `net:https://a.example` | origins, as §4.3 writes them | send requests to https://a.example |
| `exec:log=git log ...` | a program by its name or its whole path; it starts in the page's folder | run the command `git log`, and whatever the page adds after it, in `/home/me/pages` |
| `pack:acme:words` | another package of the page (§6) | use the package acme:words |

A control character, and one that draws nothing or turns the reading order
round, is shown as its number. A page may ask for 16 things of at most 1024
bytes each. A want that gooey cannot give (an unknown capability, a missing
folder) is an error in place of the question, and `--check` reports it too.

**The answer.**

- **Allow** makes one grant for each want, for the pack's **digest**, so a
  page that is changed between the question and the run gives them to no other
  bytes. The policy decides each use as it does for `--allow`.
- **Don't allow**, Escape, closing the window, or anything but `y` or `yes` in
  a terminal opens nothing, and is not remembered. It exits with 1.
- In the window no button has the focus at first, and a key that is still held
  answers nothing. In a terminal on unix, what was typed before the question is
  dropped.

**What is remembered.** An "Allow" is kept in `gooey/access` under the user's
config directory, in one file for each page. It holds while the page's path,
each pack's digest and everything it wants are the same; else gooey asks
again. A changed page that wants the same of the same packs is not asked about
again: what its packs can reach has not changed. A page that `gooey serve`
serves is asked about apart, and that answer has a file of its own: every user
of the machine can call it, and only its own user drives a page that is open.
`gooey settings --forget-access` forgets every page's answers.

## 6. One pack calling another

The owner's decisions of 2026-12-24 (#792): packs may call each other, through
grants; what `docs/wasm.md` described before, where none could, stays as
strict mode.

**How it is written.** The pack that is called exports an interface of its
own, beside `gooey:pack/functions`. The pack that calls it imports the same
interface. The page declares both, the one that is called first:

```xml
<Gooey.Packages>
  <Package Id="acme:words" Mode="wasm" Source="words.wasm" Digest="sha256:…"/>
  <Package Id="acme:invoice" Mode="wasm" Source="invoice.wasm" Digest="sha256:…">
    <Want Access="pack:acme:words"/>
  </Package>
</Gooey.Packages>
```

The import is the pack's declaration of what it needs. The page decides which
bytes answer it, and pins them. An import whose namespace is neither `gooey`
nor `wasi` is matched, by its whole name and version, to the one package above
it that exports that interface. A page edited while it is open counts as it is
now: a package that left it is not above anything, though the host still holds
it.

**The grant** is `pack`, and it is for one pair: `acme:invoice=pack:acme:words`
lets the first call the second. Each side is an `Id` or a digest. It is
decided at the load, and a pack without it does not load. In a longer chain
each pack has its own: that A may call B, and B may call C, does not let A
call C.

**A call gives the caller nothing but the answer.** The pack that is called
runs in a store of its own, and neither sees the other's memory. In this
version it may reach nothing: a pack that imports a capability cannot be
called by another, whatever it was granted. So a chain cannot reach more than
its first pack.

**What crosses** is any value WIT has but a resource, a stream and a future:
the host passes each on as it is, and both sides must declare the same types.
It holds a value while it passes it on, a list as 32 bytes or so an element,
under the same 4 MiB as other results: a `list<u8>` of more than about
100 KiB does not fit, and a string of that size does.

**Limits** are the first pack's, for the whole chain:

- A call and all it leads to use one `call_fuel` or `event_fuel`, one deadline
  and one `memory_bytes`. A pack that is called is started inside the call, on
  the same fuel.
- A chain is at most `chain` (8) packages deep, counted when the last one
  loads. Each uses the thread's stack, up to wasmtime's 512 KiB.
- A cycle cannot load: a package goes below the ones it uses.
- A failure anywhere ends the whole call and counts against the first pack.
  Its message names the package it happened in.

An instance belongs to the instance that called it, and ends with it. Two
packs that call a third have one each. None keeps anything between calls, as
the packs spec §3 says of every pack.

**Load errors**, after the source's name:

| Trigger | Text |
|---|---|
| No grant | `calls the package "<id>", which this package is not allowed to do; to allow it, start gooey with --allow …` |
| The other package imports a capability | `calls the package "<id>", which <what it does>; a package that another one calls may reach nothing yet` |
| No package above offers it, or a cycle | `uses <interface>, which no package above it in the page offers; a package goes below the ones it uses, and two cannot use each other` |
| Two offer it | `uses <interface>, which both "<id>" and "<id>" offer` |
| The page was edited while it is open, and a loaded package calls one that left it or went below it | `package "<id>" calls "<id>", which is no longer above it in the page; restart gooey to load the page as it is now`, with no source before it |
| A chain past `chain` | `calls "<id>", which makes <n> packages that call each other; there may be at most <limit>` |
| A function is missing, is no function, or has another type | `uses <interface>: <what differs>` |

**Strict mode.** No pack calls another: such an import is
`forbidden-import`, as it was before this section. Nor may a pack
import any `wasi` interface beyond the runtime's list and the capabilities. Outside
strict mode two more are given, `wasi:random/insecure` and `insecure-seed`, and the
rest load with nothing behind them (packs spec §7.3). The two reach nothing, and
strict mode refuses them only because it is the list as it was. The person who starts gooey
turns it on with `--strict`, or `GOOEY_STRICT=1` for a double click; an
embedding program with `PackPolicy::strict`; and a page, for itself, with
`<Gooey.Packages Strict="true">`. Nothing in a page turns it off: any other
value of `Strict` is a load error, and a page without it changes nothing. It
is a mode of the run. A page edited to ask for it while it is open says to
restart gooey, if it loaded a package that strict mode refuses.

**What a call costs** beside the packs' own work, measured on 2026-12-24 with
two small Rust components and wasmtime 52 on x64, each way the caller getting a
string back:

| String | Joined with `wac plug` | Through the host |
|---|---|---|
| 16 B | 0.2 µs | 1.6 µs |
| 1 KiB | 2.5 µs | 4.5 µs |
| 64 KiB | 96 µs | 173 µs |

So a dependency nobody else needs, and that needs no grants, limits or updates
of its own, can as well be joined into the pack that uses it when it is built.

**Not built yet** (#792):

- **A pack that reaches something, called by another.** The rule will be that a
  call reaches something only if every pack in the chain is allowed it. Lending
  a pack's own access to its callers is a grant of its own, and the question on
  the screen will say what it opens. A `pack` grant given on the screen names
  the other package by `Id`; that one must then hold its digest.
- **A page that calls a pack's own interface**, its types read from the pack.
- **Loading a pack while the page runs**, by a grant that names where from.
