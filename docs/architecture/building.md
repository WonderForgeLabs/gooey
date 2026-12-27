# How the repository is built

One repository with many Go modules, a Rust workspace, a TypeScript client
and generated code in three languages. This page says how they fit, and what
checks them. The commands to check a change yourself are in
[CLAUDE.md](../../CLAUDE.md), under Verify.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **leak** | Foundations | `leak` | only the standard library | programs |
| **arch** | Foundations | `internal/arch` | only the standard library | programs |

<!-- /arch:card -->

```mermaid
flowchart LR
  subgraph go["Go: go.work, one vendor/"]
    root["the root module"] --- nested["the nested modules"]
  end
  proto["proto/"] -->|buf| gen["Go, TypeScript, Python"]
  gen --> nested
  gen --> react["gooey-react"]
  react -->|npm run build| page["grpc/web/page, committed"]
  nested -->|componentize-go| wasm["the player and the packs,<br/>as WebAssembly"]
  wasm --> rust["hosts/rust: the gooey program"]
  rust --> systems["Linux, Windows, macOS"]
```

## Why there are many modules

An app that imports gooey should not get gRPC, Temporal or a 2D library with
it. Go hands a module's dependencies to whoever imports it, so each part
with a heavy dependency is a module of its own, and the root's list stays
short. [The map](map.md) says which part may have which, and a test holds
the imports to it.

`go.work` lists them all, so inside the repository a change to the core is
seen by every module at once. That has a price: here, no module is built
against the version it *asks for*. Two things cover that:

- a test in the root module that each nested module asks for the others at
  one published commit;
- `build-outside.yml`, which gets each module as a stranger would, every
  week.

**`vendor/` holds every dependency, once.** The tree builds with no network.
`go work vendor` writes it again after a change, and a job checks that it
was done.

**Tools live in `tools/`.** A `tool` line in a module that people import
would give them the tool's dependencies too.

## The checks

**The root module's tests check the whole tree.** They read every module's
files, the docs and the workflows: the layers and rules in `internal/arch`,
the examples in the docs, the versions, and CI itself. So `go test ./...` at
the root says most of what CI will.

**The diagrams are checked too.** Those that start with a `%% c4:` line are
levels that open each other. After you change one, run
`node .github/c4/c4.cjs fix`, which writes its addresses, its colors and the
links around it. CI fails when Mermaid can't read a diagram in `docs`, when a
click leads nowhere, or when nothing above a level opens it. A new subsystem
needs a box too: `internal/arch` asks for a level that opens its page. The
check is a copy of one that several repositories share. In that folder only
`config.json` and `package.json` with its lock are this repository's own, and
Dependabot moves the Mermaid in the last two.

`leak` is the helper for one of the rules: a test that starts something asks
it whether the stop really waited.

`ci.yml` runs on each pull request. A merge needs those in bold. GitHub's
settings say so, and no test reads them.

<!-- arch:ci -->

| Job | What it proves |
|---|---|
| `discover` | Every Go file is formatted. It finds the modules and says whether the Rust jobs are needed |
| `test` | Every module builds, vets and passes its tests, with the race detector where another program's goroutines come in. `apps/*` are vetted, not tested |
| **`modules`** | `discover` and `test` passed, and not over an empty list |
| **`contract`** | `proto/` is sound and breaks no client, the generated code and `grpc/web/page` match their sources, the page works in Chrome, and the diagrams in `docs` can be read and lead to each other |
| `rust-inputs` | The WebAssembly player and packs build, and so does the page for the desktop window |
| `functions` | The same pack builds in Go, Rust, TypeScript, Python and C#. `rust` and `gooey-linux` call each one |
| `rust` | The host runs them: its tests, the grant policy, a pack pulled from a registry, and functions called over HTTP |
| `gooey-linux` | The desktop program builds and passes its tests in real windows on Linux |
| `gooey-binaries` | The console program for Linux and the one for Windows build, from one machine |
| `gooey-windows` | That program runs on Windows, and a window shows what the console shows |
| `gooey-macos` | The program builds and runs on macOS |
| `gooey-runner` | The Rust jobs passed, or were skipped because nothing they build from changed |
| `packs-publish` | Nothing: on `main` it puts the packs on GitHub's registry |
| **`image`** | The container image builds. On `main` it is published |

<!-- /arch:ci -->

No job names a module. `discover` finds them by the same command that
CLAUDE.md gives, because a written list went stale twice, with every check
green over code that was never built.

Beside CI, each pull request gets an automatic review
(`claude-review.yml`), and `lint.yml` checks scripts and workflows. Two
weekly jobs look for what a pull request can't show: a module that no longer
builds outside, and a pinned tool that has moved.

All of it runs on GitHub's own machines, which are free for a public
repository.

## What is released

| What | When | Where |
|---|---|---|
| The Go modules | with each commit on `main` | their import paths |
| The image | with each commit on `main`, and each `v*` tag | GitHub's container registry |
| The packs | with each commit on `main` | GitHub's container registry, as `gooey-packs` |
| `gooey-react` | when its `version` goes up | a GitHub release |
| The generated clients | with each `v*` tag | GitHub's npm registry, and its container registry for Python |
| The demo program | when its parts change in a pull request | that run's files |

As of December 2026 there is no `v*` tag, so what waits for one has not been
released yet.

## Working beside others

Many sessions work here at once, so each branch has its own worktree and the
root checkout stays on `main`. [CLAUDE.md](../../CLAUDE.md) has the rules,
and [CONTRIBUTING.md](../../CONTRIBUTING.md) is for a first change.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-05 | [A rule that changed is swept from every text, and a test keeps it out](../specs/2026-09-05-zorder-doc-sweep.md) | Built |  |
| 2026-08-15 | [Showcase programs live in apps, and this is where an old path is looked up](../specs/2026-08-15-apps-rename.md) | Built |  |
| 2026-08-10 | [New demos and components go through a scripted interview, build and review](../specs/2026-08-10-workflow-driven-development.md) | Kept |  |
| 2026-08-10 | [Should the root package move behind aliases? No: accept it as it is](../specs/2026-08-10-root-package-facade.md) | Turned down |  |
| 2026-08-10 | [They are components and not widgets, and they live in a package that the core never imports](../specs/2026-08-10-package-reorg.md) | Built |  |

<!-- /arch:records -->
