# What a WASM pack may reach

- **Status:** contract for the grants, and for the capabilities `env` and
  `fs`. `net` and `exec` add a section each when they land.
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
| `input.capability` | `env` or `fs` |
| `input.resource` | what is asked for: the variable's name, or the directory as the grant writes it; `null` at load, which asks whether there is any grant |
| `data.grants` | `[{package, capability, scope}]`; `scope` lists each resource, so an empty one allows nothing |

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
U+FFFD. `Write` and `Append` stay native.

## 5. Left open

- **A page opened with no command line** (a double click, the picker): it
  gets no grants, and a page that needs one shows §2's message. Whether the
  host may ask the person, and remember the answer, is the owner's
  decision. A remembered answer would have to be kept by digest: an `Id` is
  whatever the next document says it is.
