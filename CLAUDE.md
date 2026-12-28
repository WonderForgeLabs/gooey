# gooey

A XAML-like TUI framework for Go: retained visual tree, lazy
dependency-property graph, XML markup with Go-template bindings,
damage-tracked rendering.

`README.md` is the tour, and `docs/architecture.md` leads to one page per
subsystem on how it works. `docs/specs/` holds the decision records (what
became of each is in its `README.md`), `docs/learn/` the tutorials and
how-tos. This file carries only what those do not: the rules whose violation
is *silent*, and the commands that catch it.

## Where each folder is described

Each folder below has a short `CLAUDE.md` of its own, which links to its page and says when to read
what. Read the page before you change how something works, and change it in the same pull request.
`go test ./internal/arch -update` writes those files and this table. After a change to a diagram
with a `%% c4:` line, run `npm ci --prefix .github/c4 --ignore-scripts` once and then
`node .github/c4/c4.cjs fix`.

<!-- arch:folders -->

| Folder | Its page |
|---|---|
| the root package | [Components, layout and the Composer](docs/architecture/composition.md) |
| [`prop`](prop/CLAUDE.md) | [Properties](docs/architecture/properties.md) |
| [`render`](render/CLAUDE.md), [`graphics`](graphics/CLAUDE.md), [`internal/clusterseam`](internal/clusterseam/CLAUDE.md) | [Rendering](docs/architecture/rendering.md) |
| [`input`](input/CLAUDE.md), [`term`](term/CLAUDE.md) | [Terminal and input](docs/architecture/input.md) |
| [`components`](components/CLAUDE.md) | [The built-in components](docs/architecture/components.md) |
| [`markup`](markup/CLAUDE.md) | [Markup](docs/architecture/markup.md) |
| [`handlers`](handlers/CLAUDE.md), [`packs`](packs/CLAUDE.md) | [Handlers and packs](docs/architecture/handlers.md) |
| [`control`](control/CLAUDE.md), [`internal/viewport`](internal/viewport/CLAUDE.md), [`grpc`](grpc/CLAUDE.md), [`mcp`](mcp/CLAUDE.md), [`proto`](proto/CLAUDE.md) | [The control plane](docs/architecture/control.md) |
| [`clients`](clients/CLAUDE.md), [`clients/android`](clients/android/CLAUDE.md), [`serve`](serve/CLAUDE.md), [`grpc/web`](grpc/web/CLAUDE.md), [`conformance`](conformance/CLAUDE.md) | [Served pages](docs/architecture/serving.md) |
| [`validate`](validate/CLAUDE.md), [`settings`](settings/CLAUDE.md), [`format`](format/CLAUDE.md) | [Forms, settings and formatting](docs/architecture/forms.md) |
| [`imaging`](imaging/CLAUDE.md), [`imagefmt`](imagefmt/CLAUDE.md), [`paint`](paint/CLAUDE.md) | [Images and drawing](docs/architecture/imaging.md) |
| [`hosts/packs`](hosts/packs/CLAUDE.md) | [WebAssembly packs](docs/wasm.md) |
| [`host`](host/CLAUDE.md), [`hosts`](hosts/CLAUDE.md) | [The host program and its engines](docs/architecture/hosts.md) |
| [`apps`](apps/CLAUDE.md), [`cmd`](cmd/CLAUDE.md) | [Apps and demos](docs/architecture/programs.md) |
| [`leak`](leak/CLAUDE.md), [`internal/arch`](internal/arch/CLAUDE.md), [`tools`](tools/CLAUDE.md), [`docs`](docs/CLAUDE.md) | [How the repository is built](docs/architecture/building.md) |

<!-- /arch:folders -->

## Pull requests

- Open each PR ready for review. Open a draft only when there is a reason to hold it back, and give
  the reason in the body on a line that starts with `Draft reason:`. To wait for CI or for the
  review is not a reason.
- Turn on auto-merge so the PR merges with no manual step: `gh pr merge <n> --auto --squash`. GitHub
  does not require the Claude review on this repo, so turn it on only when the commit status
  `claude-review` is green on the current commit. The merge gate sets it for a review of that
  commit with no open Blocking finding. It also sets it with no review for Dependabot's updates,
  and when a person passes it by hand with a reason: the status names both. The jobs of that
  workflow are not the check. Do not turn it on for a stacked PR whose base is not `main`; the
  `land-a-pr` skill says how a stack lands.
- GitHub keeps auto-merge on after a push, so a fix pushed then can merge before its review. Turn it
  off before you push (`gh pr merge <n> --disable-auto`), and on again when the review has passed for
  the new commit.
- Shepherd each PR you open until it merges (skill `project-ops:shepherding-prs`): fix red checks
  and all review feedback.
- A PR that the owner holds, in words or with a `do-not-merge` or `do not merge` label, stays
  on hold.

## One workspace, one vendor directory

`go.work` lists **every** module in the tree and `vendor/` at the repo root
holds their dependencies **once**, merged. Both are committed, and together
they mean the whole tree builds with the network off and with an empty
module cache — which is the property to re-check, because it is the one that
silently stops being true.

Two consequences that are easy to trip over:

- **`go.work` changes resolution, not just downloads.** Every nested module
  now resolves its siblings to the checkout beside it rather than to a
  published version. That is what makes a core API change break
  `apps/gitui` in your working tree instead of at the next tag — a feature
  here, but it means `go test` in a nested module is no longer testing that
  module against what it *requires*. That require is read for the first time
  OUTSIDE this repo, by somebody's `go get`, so
  `TestNestedModulesRequireResolvableGooeyVersions` reads it in here instead:
  a nested module must require **every** module of this tree — core and its
  siblings alike — at a published commit, never the `v0.0.0` placeholder or
  its canonical `v0.0.0-00010101000000-…` spelling, neither of which a proxy
  can serve. It must also require them all at the SAME commit: these paths
  are published by one push, so two revisions is skew, and core sitting
  behind its own siblings is a module that builds in here and fails every
  `go get` outside. One commit that is too OLD does the same, and no test
  in here can see it: `.github/workflows/build-outside.yml` installs each
  module from outside every week, and `.github/scripts/bump-own-requires.sh`
  moves every require when it fails. The `replace … => ../..` beside it
  does not save you — a replace in a *dependency's* go.mod is ignored by
  whoever depends on it, and applies only here, where the workspace has
  already made it redundant.

  **`apps/*` are a different case, and the pin buys them nothing.**
  `go install pkg@version` refuses any target module whose own go.mod
  carries `replace` directives, and refuses **before** resolving a single
  require — so every `apps/*` module stays un-installable while it keeps
  the replace lines that make in-tree development work, whatever version
  it names. This bullet claimed the pin made `apps/*` installable until
  review of [#497](https://github.com/WonderForgeLabs/gooey/pull/497)
  measured it.
  The requires this guard is about are read by `go get` of every module
  in the tree that is NOT under `apps/`, where a replace in a
  dependency's go.mod is ignored rather than fatal. Named by the property
  rather than listed: this bullet spelled five of them out until review
  of [#497](https://github.com/WonderForgeLabs/gooey/pull/497), which is
  the shape the Verify section below forbids for exactly the reason that
  applies here — `TestCLAUDEMDNamesNoDeletedModule` only checks the
  namespaces in its own list, so `paint`, `mcp` and `grpc` carry no
  prefix it can see and renaming any of the three would have left the
  sentence pointing at nothing with nothing red. The list was also
  already incomplete in spirit: the `packs/temporal-*` modules are
  distributed the same way, and are outside this sentence today only
  because they happen to require nothing of the tree — which stops being
  true the day one of them requires core.
- **`GOPROXY=off` does not prove vendoring works.** It blocks downloads
  while the local module cache still satisfies everything, so a tree that
  would fail on a clean machine passes for you. The discriminating checks
  are where a package actually resolves, and a build against a cache that
  is not there:

```sh
go list -f '{{.Dir}}' google.golang.org/grpc   # must print a path under vendor/
GOPROXY=off GOMODCACHE=$(mktemp -d) go build ./...
```

`go work vendor` regenerates the directory after any dependency change; it
strips the vendored modules' own `go.mod` files, which is why the module
discovery below still finds exactly the tree's own modules and needs no
`vendor` prune.

**That pairing is now CHECKED rather than remembered.**
`.github/workflows/vendor-freshness.yml` runs `go work vendor` on every PR
touching a `go.mod`, `go.sum`, `go.work`, `go.work.sum` or `vendor/`, and on
every push to main, and fails if running it changed anything — which is the
invariant itself rather than a proxy for it. The same job runs `go mod tidy
-diff` in every module with the workspace off, on Go changes too: the
workspace hides a missing require or a stale `go` line from every build in
here, and it breaks everybody outside
([#526](https://github.com/WonderForgeLabs/gooey/issues/526)). Until the job existed the rule was
convention, and Dependabot broke it three times in one morning
([#449](https://github.com/WonderForgeLabs/gooey/issues/449)–[#451](https://github.com/WonderForgeLabs/gooey/issues/451)):
it edits a require and never vendors, so `go` refused with `inconsistent
vendoring` in whichever job ran a Go command first — for all three, a
*protobuf* step. On a Dependabot PR that is red for this, run `go work
vendor` on its branch and push the result: no workflow does that.
`TestVendorWorkflowCoversTheRootModule` pins the one blind spot its filter
can silently acquire: `**/go.mod` does not match the ROOT `go.mod`,
whose stale `vendor/` breaks every other module's build.

**`tool` directives go in `tools/`, never in a module somebody imports.** A
`tool` directive records the tool's whole dependency graph as `// indirect`
requires of the go.mod holding it, and MVS hands those to every consumer of
that module — buf in the root go.mod obliged anyone importing gooey to buf,
Docker's CLI, quic-go, cel-go and ~90 more, and forced upgrades of whatever
they shared with them. `tools/` is in `go.work`, so it still vendors into the
one root `vendor/` and `go tool` still resolves offline; it just has no
importable packages. `TestToolDirectivesStayOffTheImportableModules` keeps it
that way, and `tools/doc.go` carries the reasoning.

**How many modules are vendored is deliberately not written here** — derive
it, for the reason the Verify section gives about counts in prose. And
`vendor/modules.txt` will mislead you if you count it the obvious way:
`grep -c '^# '` counts **stanzas**, not modules, and a workspace inflates
that twice over. Each of the tree's own modules gets a self-referencing
`=> ./path` stanza, and a module required at two versions gets one stanza
each. Counting stanzas overstated the real figure by more than half in this
change's own PR description, and a reviewer caught it:

```sh
# third-party modules actually vendored
grep '^# ' vendor/modules.txt | awk '{print $2}' |
  grep -v '^github.com/WonderForgeLabs/gooey' | sort -u | wc -l
```

## The root checkout holds `main`, and only `main`

A branch can be checked out in **one** worktree at a time, and this repo
routinely has five to fifteen agents live at once in their own. So the
primary clone is `main`'s: branch work is `git worktree add`, never a
`git checkout` at the root. A worktree bases on `origin/main` — not on
`main`, which the root is holding:

```sh
git fetch origin main
git worktree add ../gooey-worktrees/<name> -b <branch> origin/main
```

Both halves of that pin are enforced by git, and the error names the
holder, so neither is the silent part:

```
fatal: 'main' is already used by worktree at '…/gooey'
```

What *is* silent is how the root stops holding `main`. Two ways, and the
cost of each is that nobody can check `main` out until someone notices:

- **A stray `git checkout` at the root**, which then also carries any
  uncommitted edits onto whatever branch it lands on.
- **A worktree whose directory is gone still holds its branch** — the
  common case being one under `/tmp`, which does not survive a reboot.
  `git worktree list` marks it `prunable` and `git worktree prune`
  releases it. Until then `main` is checked out *nowhere you can reach*,
  and the refusal above points at a path that no longer exists.

Recovering a root found on a branch: archive the diff to a file **and**
stash it with a message, then switch. Never a bare `git stash` (the stash
is repo-global and shared with every one of those agents) and never
`git reset --hard` — the edits at the root are the one copy.

## Cloud sessions

A Claude Code cloud session (`CLAUDE_CODE_REMOTE=true`) starts from a fresh
clone without the tools the next section needs, often shallow and with LFS
pointers instead of files. `.claude/cloud-setup.sh` fixes all of that, and
`.claude/settings.json` runs it when a session starts or resumes. **A
thread of a Claude project does not run a repo's hooks**, so there, run it
yourself before the first build or test. A second run takes under a second:

```sh
.claude/cloud-setup.sh
```

It names what it could not install, and does nothing on any other machine.
It holds no version: it reads `ci.yml`, `hosts/rust/rust-toolchain.toml`
and `go.work`, so move a pin there. A tool that Verify starts to need goes
into the script too.

## Verify

```sh
go vet ./...     # whole-repo compile check — use this, not `go build`
go test ./...
```

**The root suite needs a full clone with `origin/main`.** Several guards
read git history rather than the working tree — the own-module pins are
checked for existence, for their commit stamp, and for being ancestors of
the published branch — so on a `git clone --depth 1` the pinned revisions
are not objects and the suite goes red saying nothing was checked. That
is a real answer, not a false alarm: a run that verified nothing must not
report `ok`. The fix is `git fetch --unshallow` (or `--deepen=50`, which
reaches them while the clone stays shallow) and `git fetch origin main`
if the ref is missing. This lived only inside a failure message and a
`ci.yml` comment until review of #497 pointed out that "a red suite is
yours" then costs a contributor the attention that rule exists to buy.

The Rust host (`hosts/rust`, [ADR-001](docs/ADR/001-wasm-core-and-rust-host.md))
is a Cargo workspace, not a Go module, so neither `./...` nor the discovery
below reaches it. `gooey` and the host's tests embed the Go player
component (`hosts/player`), so build that first: `GOOEY_PLAYER_WASM` names
the file, and the `gooey` crate does not build without it. The host's pack
tests (`gooey-host/tests/packs.rs`, `parity.rs`) load the WASM packs
`hosts/packs/build.sh` builds from the directory `GOOEY_PACKS_DIR` names
(`hosts/README.md`, "WASM packs"), and `gooey/tests/functions.rs` calls
one pack in five languages from the directory
`GOOEY_FUNCTIONS_DIR` names, which `hosts/functions/build.sh` builds (its
tools are in `hosts/functions/README.md`). Each `build.sh` script needs
componentize-go on `PATH` and Go 1.27.1 or later, which the whole
workspace needs (ADR-001, Consequences). Verify it on its own, as
`ci.yml`'s `rust-inputs`, `functions` and `rust` jobs do, from the repo root:

```sh
(cd hosts/player && OUT=$PWD/target ./build.sh)
git diff --exit-code hosts/player/wit   # build.sh regenerates the committed bindings
(cd hosts/packs && OUT=$PWD/target ./build.sh)
git diff --exit-code hosts/packs/wit    # and so does this one
OUT=$PWD/hosts/functions/target hosts/functions/build.sh   # one pack in five languages
hosts/rust/gooey-host/policy/build.sh   # with OPA 1.23.3: tests the grant policy and compiles it
git diff --exit-code hosts/rust/gooey-host/policy
export GOOEY_PLAYER_WASM=$PWD/hosts/player/target/player.wasm
export GOOEY_PACKS_DIR=$PWD/hosts/packs/target
export GOOEY_FUNCTIONS_DIR=$PWD/hosts/functions/target
(export GOOS=wasip1 GOARCH=wasm && go build -o "$(mktemp -d)/" ./... &&
  go vet ./host $(go list ./hosts/player/... | grep -v /wit/imports/) \
    $(go list ./hosts/packs/... | grep -v -e /wit/imports/ -e /wit/exports/wit_exports))
(cd hosts/web && pnpm test)   # builds dist/page.html, then the page's tests
export GOOEY_WEB_PAGE=$PWD/hosts/web/dist/page.html
cd hosts/rust
cargo fmt --all --check
cargo clippy --workspace --exclude gooey-web --all-targets --no-default-features --locked -- -D warnings
CI=true cargo test --workspace --exclude gooey-web --no-default-features --locked
```

The pack registry's end-to-end check runs real `oras` against
`gooey-registry` and the `gooey` binary, which no test above does. Put
`oras` on `PATH` (`ci.yml`'s `rust` job installs it, and pins the
version and its sha256), build `gooey`, and run it from the repo root with
`GOOEY_PACKS_DIR` still set; it prints `cross-check: ok`
(`hosts/README.md`, "Pack registry"):

```sh
(cd hosts/rust && cargo build --locked --no-default-features -p gooey)
GOOEY_BIN=$PWD/hosts/rust/target/debug/gooey hosts/registry/cross-check.sh
```

That block builds `gooey` with its `gui` feature off (a console-only
`gooey`), so it needs no WebKitGTK on the machine. The `gui` feature,
on by default, is the Web engine (`gooey-web`: the window and the
picker). With it on, `gooey` also embeds the page, so `GOOEY_WEB_PAGE`
must be the absolute path of `hosts/web/dist/page.html`, and on Linux
the build needs WebKitGTK's development files. `hosts/web/build.sh`
writes that file and needs Node 24 and pnpm. CI's `gooey-linux` job
checks the whole workspace with `gui` on in a container, and the same
two scripts run it here (Docker, from the repo root, with the four
variables above set):

```sh
.github/scripts/gooey-linux-image.sh gooey-linux:local
.github/scripts/gooey-linux-gui.sh gooey-linux:local
```

`gooey-linux-gui.sh` runs fmt, clippy and `cargo test --workspace` with
`gui` on, then the desktop tests (`gooey-web/tests/window.rs`, which open
real windows) through `.github/scripts/gooey-desktop-tests.sh`: each in
its own process under `xvfb-run` and `dbus-run-session`, with a 60
second limit, in a container started with `--shm-size=1g`, because
WebKitGTK needs more shared memory than Docker's 64 MB default. A desktop
test passes only when it exits 0 and prints its `GOOEY-DESKTOP-PASS`
line. `the_real_page_picks_types_and_pastes` loads the page that
`GOOEY_WEB_PAGE` names and presses keys at it through XTEST. Then the script builds the Linux desktop `gooey` and checks with
`ldd` that it links `libwebkit2gtk-4.1`.

The wasip1-only Go code is invisible to the native `go vet` and `go test`
above. The `GOOS=wasip1` subshell compiles and vets it (vet skips the
generated imports and the packs' generated `wit/exports/wit_exports`,
whose `unsafe.Pointer` use trips its `unsafeptr` check), and
`gooey-host/tests/go_wasip1.rs` runs the `host` package's wasip1 tests
under `gooey-host`'s Preview 1 host. `CI=true` makes a test
that builds Go fail, not skip, when `go` is missing, and a test that needs
`GOOEY_PACKS_DIR` or `GOOEY_FUNCTIONS_DIR` fail, not skip, when it is unset.

The browser client of `gooey.serve.v1` (`clients/web/gooey-react`, React)
is TypeScript, so no Go command reaches it, and the page built from it is
committed in `grpc/web/page`. A change to one without the other is silent
until CI's `contract` job, which runs this:

```sh
(cd clients/web/gooey-react && npm ci && npm test && npm run build)
git diff --exit-code grpc/web/page   # the committed page is what builds
```

`npm run test:browser` there opens that page in Chrome; its `README.md`
says how.

`./...` stops at the module boundary, and every nested module it skips has
to be run on its own. **Discover them — never enumerate them.** A written
list of module names is stale the first time someone adds one, and the
failure is silent: the loop still exits 0, so you report a verified tree
having never compiled the new module. That is exactly how this file came to
name eight modules across two loops and still skip seven `packs/temporal-*`.
`ci.yml` ran the same risk from the other end and lost twice — `paint/` and
every `apps/*` module went unbuilt behind a wall of green — so it now
builds its job matrix from **this exact command** ([PR #261](https://github.com/WonderForgeLabs/gooey/pull/261)),
and `TestCIWorkflowAndCLAUDEMDShareOneDiscovery` fails if the two ever
differ by a character.

```sh
# Every nested module — the same discovery ci.yml uses to build its
# matrix. CI packs the result into one leg PER TIER rather than one per
# module; the discovery below is the half the two files share, and
# TestCIWorkflowAndCLAUDEMDShareOneDiscovery pins that, not the packing.
#
# The `case` below IS the -race tier, character for character the one in
# ci.yml, and TestCIWorkflowRaceTierMatchesCLAUDEMD fails if they drift —
# so read the arm, not a sentence restating it. The rule it encodes: a
# module races when its tests exist to prove nothing touches the property
# graph off the UI goroutine, i.e. when it serves somebody else's
# goroutine. Everything else gets the plain run.
#
# The one place this loop is deliberately WIDER than CI: CI vets
# `apps/*` without running their suites, and this runs them. So a
# green CI does not mean an example's own tests passed; a green loop
# here does.
#
# Pruning dot-directories at EVERY depth is load-bearing, and filtering
# with `-not -path './.*'` is not enough — that only anchors at the top.
# The two offenders are both UNTRACKED, so neither exists in a fresh
# clone and you cannot check this from the repo alone: .claude/worktrees/
# holds whole checkouts, and apps/kanban/worker/.venv (gitignored;
# appears once you run that example) vendors two go.mod files of
# Temporal's own. That asymmetry is the point — a top-anchored filter
# passes in CI and walks into someone else's tree on your machine.
#
# `-mindepth 1` is the load-bearing half of that: it is what lets a
# depth-1 dot-directory be pruned at all, AND it keeps `-name` off the
# starting point. Drop it and `-name '.*'` matches `.` itself, prunes the
# whole walk, and prints nothing while still exiting 0. `.?*` is only
# belt-and-braces for whoever removes `-mindepth 1` later — with it
# present the two patterns find the same set.
#
# Piped into `while read` rather than `for m in $(…)`: unquoted command
# substitution word-splits AND glob-expands, so one directory with a
# space or a `*` in its name would quietly mis-split the list.
#
# Failures go to a FILE, not to `echo FAIL`. The pipe puts the loop body
# in a subshell, so a counter set in there dies with it — which is how
# the previous version of this loop came to print `FAIL handlers/exec`
# somewhere in ten thousand lines of go output and still exit 0. Reading
# the last line is the check; the loop cannot make it for you.
#
# `mktemp`, NOT a fixed name like /tmp/gooey-verify-fails, and this is
# not fussiness — do not simplify it back. This repo routinely has five
# to fifteen agents live at once in their own worktrees, all following
# THIS file, and /tmp is shared by every one of them. On a fixed name
# two loops interleave: one truncates while another appends, so you
# report `FAILED: handlers/exec` for a module you built cleanly, or you
# read the file in the window after someone else's truncate and print
# "all nested modules green" over a real failure. A check that can
# quietly report the wrong answer is the defect this whole section
# exists to remove, so it may not be reintroduced by the loop itself.
#
# `< <(find …)` would let a counter survive and drop the file entirely,
# but it is a bashism; this block stays POSIX (`sh -n` clean) because
# people paste it into whatever /bin/sh they have.
fails=$(mktemp "${TMPDIR:-/tmp}/gooey-verify-fails.XXXXXX")
find . -mindepth 1 -name '.?*' -prune -o -name go.mod -print | sort |
while IFS= read -r mod; do
  m=${mod%/go.mod}; m=${m#./}
  [ "$m" = "." ] && continue   # the root module — covered by the block above
  case "$m" in
    handlers/*|packs/*|mcp|grpc) race=-race ;;
    *)                           race= ;;
  esac
  ( cd "$m" && go vet ./... && go test $race ./... ) || echo "$m" >> "$fails"
done
if [ -s "$fails" ]; then
  echo "FAILED: $(tr '\n' ' ' < "$fails")"   # kept at $fails for inspection
else
  echo "all nested modules green"; rm -f "$fails"
fi
```

**How many modules that is, is deliberately not written here.** A number in
prose is a sample taken once: this sentence used to say 15 (`490cbfe`) and
was still saying it three modules later, until a stack-landing commit
happened to notice (`1c119ff`). That is an enumerated list wearing a
smaller hat. `TestCLAUDEMDVerifyLoopReachesEveryNestedModule`
([PR #210](https://github.com/WonderForgeLabs/gooey/pull/210)) runs the
command above and compares it against a walk of the tree, and
`TestCIWorkflowDiscoversEveryNestedModule` does the same for `ci.yml`, so
the count is derived on every run of the root suite. Want the number? Run
the `find` — and if it walks noticeably fewer than the tree looks like it
holds, suspect the loop before you trust the green.

The `-race` where CI applies it is not a nicety: what those tests prove is
that no RPC, tool body, activity goroutine, or child-process callback
touches the property graph off the UI goroutine, and without the detector
that assertion is only half made. `.github/workflows/ci.yml` is the
authority on what CI runs, and `gooey.TestCIWorkflowRaceTierMatchesCLAUDEMD`
is what keeps the `case` arm above identical to the one in it.

That sentence exists so the citation is visible. The name was written
only inside the fenced block above, unbackticked, and both of those
exclusions apply at once — so the guard over this file's citations
(`gooey.TestEveryCitedTestNameResolves`) could not see it, and a rename would
have left the `case` arm's authority pointing at nothing. Its sibling
`TestCIWorkflowAndCLAUDEMDShareOneDiscovery` was safe only by accident,
because an earlier paragraph happens to name it in prose too.

One gap CI leaves you to cover by hand, and one it no longer does. CI now
discovers every module, so a core API change that breaks `apps/gitui` or
any other consumer is caught by name — in the failing leg's `::error::`
annotations and step summary, which list every module that failed, not in
the check name. Legs are packed one per TIER (`vet`, `test`, `race`), so
the check that goes red is the tier's — `race (N modules)` — and the
module is named inside it, not by it. (The N is rendered from discovery
at run time; it is deliberately not written down here, for the reason
the Verify section gives about counts in prose.) Examples are **vetted, not tested** there, so their own suites
(`apps/wysiwyg` has a dozen) run only in the loop above. The root
module's tests still do not run under `-race` in CI.

A workflow's `runs-on` says where it runs. The tests (`ci.yml`), the
Claude review (`claude-review.yml`), the `@claude` bot (`claude.yml`) and the
agents that triage and audit issues run on GitHub-hosted runners, which are
free for a public repo. Put a job there that takes more than 5 minutes on
average, and every job that a pull request from a fork can start. Concurrent jobs are capped per account, at a
number that depends on the plan, which is why the packing still matters: a leg
per module would let one push take the whole allowance, and the review waits
in the same line. A job whose `runs-on` names a `forge-runners-*` pool, such
as `issue-intake`'s `gate`, runs on the org's own machines, so it can queue while
the tests are green.
The secondary
guard is narrower than it reads, too: `TestCLAUDEMDNamesNoDeletedModule`
checks only `namespace/name` references whose namespace is in
`moduleNamespaces` — a literal list unioned with every namespace discovery
finds, so `apps/` has been covered since
[#316](https://github.com/WonderForgeLabs/gooey/issues/316). A
single-segment module (`paint`, `mcp`, `grpc`) carries no prefix it can
see, so renaming one leaves this file pointing at nothing, and nothing
goes red.

## Invariants

Each of these is checkable. Say so explicitly in your report when a change
touches one.

[docs/architecture/rules.md](docs/architecture/rules.md) lists them with the
test that keeps each one, what no test can see, and every exception. It is
written from `internal/arch`, whose `arch.TestTheSourceFollowsTheRules` reads the
source of every module for reflection, `Fd()`, a parent that lays out a child
directly, an event field that is a `func()` in the core or a component, a walk
over `ChildComponents()` outside the core, and a goroutine that `arch.Jobs`
does not list. Programs may start goroutines and walk the tree. When it fails,
change the code. Add an exception only with a reason, and with an issue when
the code is what is wrong.

**Imports follow the map.** [docs/architecture/map.md](docs/architecture/map.md)
gives every part of the tree a layer and names what it may import, inside
the tree and outside it. `internal/arch` holds that map as a table, and
`arch.TestImportsFollowTheMap` compares it with every Go file, nested modules
included, from the ROOT module's suite. A new package needs a place on it,
and a new import between parts needs a line. Add the line only when the
design should allow it: a red test here usually means that the import is
wrong. After a change to the table, write the page again with
`go test ./internal/arch -update`.

**No reflection in core.** Bindings resolve to typed `*prop.Property[T]`
handles at build time (lvalue semantics, not value), through registries and
type switches. The only `"reflect"` imports in the repo are generated
protobuf under `grpc/gen/` and one `*_test.go` in each activity pack, and a
test keeps it out of everything but generated code and tests.
This is what keeps a future `gooey gen` able to compile markup ahead of
time — the [`gooey gen` epic (#59)](https://github.com/WonderForgeLabs/gooey/issues/59)
is what that future is — so "just use reflection here" is a design change,
not a shortcut.

**The `Get` call site decides subscribe-vs-read.** `prop.node.recordRead`
(`prop/prop.go:33`) records an edge only when a computed is on `evalStack`.
Inside an evaluating node — a paint node's `Render`, a validator, a style
computed — `Get` subscribes. Anywhere else — `Measure`/`Arrange`, an event
handler, a Composer sweep — the identical call is a plain read. Layout runs
deliberately outside any evaluation context (`composer.go:1170`, in
`Composer.Frame`), which is why `MeasureChild` can sync `Layout.Visibility`
from a bound source without creating a dependency; the Composer arms a
separate observer for that (`Composer.armVisibility`, `composer.go:878`).

**Every component's `Render` is its own paint node.** `Composer.build`
(`composer.go:709`) wraps each `Render` in a `prop.NewComputed`
(`composer.go:740`), so reading a property while painting *is* the damage
declaration — there is no `AffectsRender` and no `InvalidateVisual`. A
change repaints exactly the components that read it.

**Containers paint only their own chrome, through `MeasureChild` /
`ArrangeChild`.** The interface is `Container { ChildComponents() []Component }`
(`component.go:39`) — the framework walks children, never the container.
Parents never call `child.Measure`/`child.Arrange`; `MeasureChild`
(`layout.go:451`) and `ArrangeChild` (`layout.go:506`) apply the
margin/size/align/visibility sandwich, and skipping them silently drops all
four. A component calling `Base.Arrange(b)` on *itself* is fine and common.
A cycle no longer kills the process, and the fix is bigger than the issue
that asked for it. [#216](https://github.com/WonderForgeLabs/gooey/issues/216)
asked for a depth cap on `MeasureChild`; capping that alone would have left
the very crash it was filed for, because `Composer.build` runs BEFORE layout
exists and dies on the **heap**, with no fatal error and no trace. Seven
walks over `ChildComponents()` recurse in this package, and what each one
bounds is not the same thing:

- **Compose, Focus, Focusable and Render bound by IDENTITY.** They refuse
  a component that the walk has already met, so a cycle terminates however
  it is shaped.
- **Measure and Arrange need THREE bounds**, because a container may
  measure a child twice and has to get the second answer. They cap depth,
  they refuse a component that is its own ancestor, and after the first
  fault they answer a repeat from the first call (`layoutAfterFault`).
  Each of the first two alone hangs with the fault already recorded: a cap
  leaves 2^512 paths through a container that is its own child twice, and
  the ancestor check leaves about e·(K-1)! through K containers that all
  hold each other ([#506](https://github.com/WonderForgeLabs/gooey/issues/506)).
  A single-child cycle is a line and shows neither, so a new walk needs
  both fixtures (`forkCycle`, `TestContainersThatAllHoldEachOtherStayCheap`).
- **HitTest bounds TOTAL WORK.** Depth against `MaxLayoutDepth` (512,
  which is 73x the deepest tree this repo has ever laid out) *and* a
  whole-walk abort, which it needed once the ranked overlay layer took
  away its early return on a hit.

A control that includes itself is a **load** error naming the loop.
Nothing panics: `Composer.LayoutFault()` / `App.LayoutFault()` record the
breach.

Walks OUTSIDE this package have their own recursion too, and most have no
bound. [The rules](docs/architecture/rules.md#exceptions) list each one, and
a new one fails the test. They are safe only because a cyclic tree can no
longer *become* a live composition, and would still hang on one handed to
them directly. That they are many sites of one missing idea — the framework
has no single "walk the children" seam — is
[#375](https://github.com/WonderForgeLabs/gooey/issues/375); the decision
record is `docs/specs/2026-08-23-layout-cycle-bounds.md`.

Pre-clearing is the subtle half, and it is no longer a two-case rule
(`composer.go:754-810`; the design record is the container-backgrounds and
z-order epic [#26](https://github.com/WonderForgeLabs/gooey/issues/26),
landed in [PR #88](https://github.com/WonderForgeLabs/gooey/pull/88)):

- leaves pre-clear their bounds — to **the nearest ancestor's background**
  (`clearStyle`), not the terminal default, so a Text in a colored panel
  does not punch a hole;
- a **hidden component pre-clears and fills nothing**, leaf or container,
  and stays uncovered, so it writes no cells and forces nothing above it
  ([#508](https://github.com/WonderForgeLabs/gooey/issues/508) for a
  leaf, [#591](https://github.com/WonderForgeLabs/gooey/issues/591) for
  a container). A clear there would erase any EARLIER sibling it
  overlaps, and forcing cannot reach that sibling. Its old cells leave
  the screen through `Composer.Frame`'s visibility sweep on the frame it
  turns `Hidden`: the sweep clears the rect and calls `restoreUnder`,
  which also repaints a hidden container's still-visible children.
  `gooey.Compose`'s `paintOne` applies the same rule;
- a **chrome-only container pre-clears nothing**, because its bounds
  enclose children whose own clean nodes will not repaint;
- a container with a declared `HasBackground` handle *does* fill its
  bounds, and is marked `covered` — which makes the z-ordered pass force
  its subtree to repaint above it in the same frame.

**Z-order is document order in TWO layers, and "declare it last" was never
the second one.** `Composer.orderPaint` walks the tree in depth-first
pre-order and lifts every `gooey.Overlay` subtree to the end; `c.nodes`
stays the structure, `c.paint` is the answer to what is in front of what.
The layer exists because forcing runs FORWARD ONLY — the paint loop can
force a node later than a painter beneath it and has no way to reach one
earlier — so "the surface is the last of its owner's children" bought
being above the owner's *other* children and nothing else. Anything
declared after the OWNER painted over an open popup and stayed there
([#430](https://github.com/WonderForgeLabs/gooey/issues/430): a `MenuBar`
on the designer canvas beside a `Gauge`, an `ItemsView` and a `Border` —
the dropdown painted on the frame that opened it and the next repaint
erased it). The lift is global rather than within the overlay's parent,
because an owner three containers deep still drops its menu over a dock
that is a sibling of its great-grandparent. `Overlay` is a MARKER with an
empty method, not a predicate: a paint node's position is structural, and
a bool would need the observer-and-re-sync machinery `Frozen` has. The
`ChildComponents` walks outside this package, listed in
[the rules](docs/architecture/rules.md#exceptions)
([#375](https://github.com/WonderForgeLabs/gooey/issues/375)), do not know
about layers and never needed to — none of them paints.

**Inside that second layer the order is a RANK, not the document**
([#439](https://github.com/WonderForgeLabs/gooey/issues/439);
`docs/specs/2026-09-05-overlay-ranks.md`). `gooey.OverlayRanker` is an
optional companion to the marker — `OverlayRankPopup` 0,
`OverlayRankToast` 10, `OverlayRankAdornment` 20, spaced so an app can sit
between two — and `appendByRank` (`composer.go:513`, a package-level
function, not a method) buckets by it, so equal ranks
keep document order and nothing else does. An `Overlay` that does not
implement it is rank 0, and `overlayRank` **clamps**: a negative rank
reads as the floor, because every doc that named the constant called it
"the floor" while the comparison was a plain `int` — `overlayRank`'s own
comment COUNTS them by category (three doc comments, a spec heading, a
test message) rather than listing them; derive the sites with a grep for
`floor` rather than expecting a list to be there. Two things make this
breakable in silence. The rank belongs to the **lifted subtree's root**,
not to each node, so `overlayOf` (`component.go:302`) answers the parent's
`parentOverlay` BEFORE testing the marker — reverse those two `if`s and a
rank-2 container's rank-0 child lands in an earlier bucket, the parent
paints after it, and a parent that covers its bounds erases the child it
lifted. And `OverlayRank()` must return a
**constant**: it is sampled on structural re-sync, not per frame, so a
rank that changes with state is read once and silently stale — that is
also why it is a method and not a `Property`, which would need `Frozen`'s
observer machinery to be honest.

**There are TWO public paint paths and they share BOTH of those rules.**
`gooey.Compose` — the one-shot path, which builds no App at all and is
what `cmd/typeahead --dump` and `cmd/pixels` render through —
lifts through `collectPaint` and orders through the same `appendByRank`
bucket pass, and both consult one `overlayOf` for membership-and-rank, so
a fixture asserted through `Compose` and one asserted through
`Composer.Frame` agree about what is in front. Two implementations was
the second copy the next change had to find.

What they do NOT share is damage, and the difference is the reason
`Compose` shipped a bug the retained path never had. `Compose` paints
everything once, so it has no `covered` pass and no forcing — but it also
had no equivalent of the LEAF PRE-CLEAR, which is what makes a popup
opaque. It lifted overlays correctly and let the content beneath show
through them: position without occlusion, until `collectPaint` was taught
to carry the nearest ancestor's background down
([#438](https://github.com/WonderForgeLabs/gooey/issues/438)). Sharing an
ordering rule is not sharing a picture; if you add a paint path, the
pre-clear is the half that will be forgotten.

**The rank orders PAINT AND THE CLICK, through one function.** It
ordered paint alone until [#465](https://github.com/WonderForgeLabs/gooey/issues/465):
`hitTest` walked children in reverse and knew about neither layer nor
rank, so a ranked host declared FIRST painted above a button and left
the click to the button. Under the retired "declare it last" rule the two
planes agreed, which is why the divergence arrived with the ranks — the
freedom is what made it reachable.

`FocusManager.HitTest` (`mouse.go:222`) now returns the component that
PAINTS LAST among those whose arranged bounds — AND EVERY ANCESTOR'S
BOUNDS — contain the cell, comparing candidates on exactly what
`appendByRank` orders by, and it gets there by asking `overlayOf` — the
same membership-and-rank rule `orderPaint` and `gooey.Compose` ask.

RENDERS is literal, and that half arrived a round later: a `Hidden`
component occupies space and renders no content, so it is not hit
either. Read that as `Render`, not as the cell plane — a hidden
CONTAINER still fills its bounds, so "paints nothing" is retired wording
for `Hidden` in general. A hidden LEAF pre-cleared its bounds too, and
so erased a visible sibling underneath it, until
[#508](https://github.com/WonderForgeLabs/gooey/issues/508) removed that
clear.
`hitTest` asks `paintable()` rather than testing `Visibility` a second
way — the same question the paint path asks, which is what keeps the two
from drifting — and it skips the NODE, not the subtree, because a hidden
container still has its children painted over its own erasure.

The ancestor half is not a detail: the walk prunes on bounds at every
node, so a surface arranged outside its parent's rect paints and can
never be hit. That is the point: not a second ordering, the same one.
`TestARankOrdersHitTestingAsWellAsPaint` fails if they part again.
Every page that taught the old "paint only, never hit testing" caveat
lost it with the fix, and so did `zorderdocs_test.go`'s hit-test
exemption, whose whole premise was that this walk still answered by
position. How many pages that is, is deliberately not written here —
this sentence said four while the test beside it said six, inside one
PR, which is the counts-in-prose failure the Verify section describes.
`TestARankOrdersHitTestingAsWellAsPaint`'s failure message walks the
tree and names every page that cites it, so a page joins the list by
citing the test.

What the walk gave up is the early exit on a hit — an earlier sibling
can out-rank a later one, so every subtree whose bounds contain the
point is visited. It still prunes on bounds at every node, and still
allocates nothing **of its own** — but it allocates whatever
`ChildComponents` does, on every **uncaptured** motion event, so a
container should keep the slice it returns and drop it on a change.
`ToastHost` and `AdornmentLayer` built a fresh one per call until
[#513](https://github.com/WonderForgeLabs/gooey/issues/513), and `Border`
and the other single-child containers until
[#725](https://github.com/WonderForgeLabs/gooey/issues/725). While the
pointer is captured the walk does not run for a move at all.
`Popup` never depended on any of it: it holds pointer capture while
open, which routes presses before the walk runs — that is Popup's
mechanism, not the marker's.

**The list that needed deriving is gone, and the reason it is worth
remembering is the shape.** #456 found that the divergence caveat's
"every page carrying it" was a seven-file literal missing four pages —
`component.go`'s own `Overlay` doc among them — and replaced the literal
with a walk for pages that cite the test. #465 then closed the divergence
and deleted the caveat everywhere, so there is no list left to maintain.
What survives is the rule: an absolute claim made off a hand-maintained
list is the same defect as a count written into prose, and this file
refuses both.

**Markup is two tiers behind one `fs.FS` seam.** `Include` = markup-only
control, no code-behind; without `<x:Property>` declarations its attributes
*become* the child context, with them they are type-checked against the
declared surface. `UserControl` = code-behind setup that **extends** a
declared surface; a setup defining a name the markup already declared is a
load error, because declarations own the public surface — the contract the
`x:Property` epic [#7](https://github.com/WonderForgeLabs/gooey/issues/7)
specified and [PR #84](https://github.com/WonderForgeLabs/gooey/pull/84)
landed. Everything resolvable — arity, argument types, unknown functions,
undeclared xmlns prefixes — must fail at **load time**, never as a surprise
on click. The `fs.FS` seam is what makes `os.DirFS` + watcher (dev) and
`embed.FS` (release) the same code path.

**One ordered `input.Event` stream.** Keys and SGR mouse reports arrive
interleaved on one wire and stay on one ordered stream — ONE channel,
`evs` (`term/term.go:69`), fed by a single decoder — because two channels
could reorder them. `FocusManager.Dispatch`
(`input.go:896`) routes a key in phases, and it **tunnels before it
bubbles**: every `PreviewKeyHandler` from the root *down* to the focused
component is offered the event first, and the first that takes it ends
dispatch. Then the bubble, focused → ancestors, **three steps per level**
— the node's scoped `KeyBinding`s, then its attachment handlers
(`attachedKey`, type-ahead and friends), then its own `HandleKey`. That
middle step's position is load-bearing and silently breakable: swapping it
past `HandleKey` still compiles and still passes most tests, and only
`TestAttachmentKeysPrecedeHost` notices. After the bubble the mnemonics get
the leftovers, in tree order; only then do tab/shift+tab and an unclaimed
arrow fall through to focus navigation (`FocusDir`, `input.go:1024`).
`DispatchMouse` (`mouse.go:609`) bubbles the same way from the
captor-or-hit component. KeyBindings are scoped by their host component, so
one only fires while the focused chain passes through it. Focus and hover
are ordinary source properties (`FocusState`, `input.go:156`; `HoverState`,
`mouse.go:48`) — that is the whole reason moving focus repaints exactly two
components. Capture, `CanExecute` and the tunneling phase all came from
input round 2 ([#31](https://github.com/WonderForgeLabs/gooey/issues/31),
landed in [PR #86](https://github.com/WonderForgeLabs/gooey/pull/86); the
tunnel is [#34](https://github.com/WonderForgeLabs/gooey/issues/34)).

**UI-goroutine confinement, via the Dispatcher.** Properties are unlocked
by design, so nothing off the main loop may `Get` or `Set`. Async work
posts a closure (`Dispatcher.Post`, safe anywhere) and the loop runs it
(`Drain`, UI goroutine only) — see `App.Run`'s select at `app.go:512`. A
`Startable` gets `post` as the *only* legal route to the graph, and nothing
in the framework will catch a violation.

**No `Screen` teardown may leave a goroutine reading the terminal.**
`Screen.Restore` (`term/term.go:283`) restores modes, closes the tty (on
WASI it stops the read instead: stdin cannot be opened again), then
**joins** the decoder while draining its channel, bounded by
`term.DecoderTimeout`, with `Screen.DecoderLeaked` as the tripwire.

**A REUSED SLICE WHOSE ELEMENTS HOLD REFERENCES IS CLEARED TO CAP, NOT
TRUNCATED.** `x = x[:0]` moves `len` and leaves the backing array holding
every element past it, so a list that shrinks — a container that loses a
child, a computed whose dependency set narrows, a filter that drops an
adornment — keeps the dropped components, property nodes or closures
alive for as long as the owner is. **The removal idiom
`x = append(x[:i], x[i+1:]...)` is the same rule**, and it is the one
that hides: it reads as "remove", not as "truncate", and it leaves the
old last element in the vacated slot. Three live sites spelled it that
way — `ToastHost.Dismiss`, `AdornmentLayer.Remove`, and wysiwyg's
`unlink` — with the guard reporting a clean tree over all three, until
review of #456 taught the matcher to read it. Nothing reports it: the tree renders
correctly, the tests pass, and the only symptom is a heap that does not
come back down. Write `clearToCap(x)` in the root package, or
`clear(x[len(x):cap(x)])` **after** the refill elsewhere (the after-the-
refill form costs `cap - len` rather than `cap`, and never leaves a live
slot holding nil for a walk that re-enters mid-`range`).

The after-the-refill form needs the refill to be *reachable from the
reset*, and that is not a formality — `ButtonBar` resets `b.cut` in
`Measure` and appends to it in `Arrange`, so a clear at the end of
`Arrange` is undone by the next `Measure`'s truncation
(`components/buttonbar.go` carries the argument at the reset). Where the two are
split like that, clear to cap at the reset and say why. The re-entrancy
half of the rule only has a reader when the slice is one a container
PUBLISHES — `ChildComponents()`'s return, or `FocusManager.Order()`'s —
so those are the sites where the after-form is not merely cheaper.

**The POP `x = x[:len(x)-1]` is the third spelling of the same rule**,
and the paragraph here used to say the opposite. It claimed the
compaction shapes appeared on no reused field in the tree, and at the
commit that wrote it four did: two popped a refused markup subtree off a
live parent's `Kids` in `apps/wysiwyg`, one popped a scratch component
off a live `Grid`, and `prop.evalStack` popped a `*node` off a
package-level stack on the hottest path the framework has.
`apps/wysiwyg/undo.go` was the counter-evidence in the same tree — it
zeroes the slot before the pop — so the claim was refuted by a file that
had already got it right. Review of #456 found them.

For a pop the clear is **one slot**, not the whole tail:
`x[len(x)-1] = nil` before the pop releases exactly what left, and where
the pop is hot (`prop/prop.go`) clearing to cap instead would be
O(depth) per pop. The guard reads both spellings **and the order**: it
records where the zeroing statement is and exempts the pop only when it
precedes it. That sentence used to end "the guard reads both", meaning
the two spellings, and a reader took the paragraph whole and concluded
the placement was checked. It was not, and the shape that slipped
through was not a near-miss — `x = x[:len(x)-1]` followed by
`x[len(x)-1] = nil` nils a LIVE element, leaves the released one, and
was certified as the fix for itself. Also enforced now: the pop's own
subtrahend and the zeroed index must both be `1`, because the evidence
is about the ONE slot that left `[0, len)`. Review of #456 measured all
three.

**"Before" and "after" there mean SOURCE ORDER, not execution order**,
and the same is true of the after-the-refill requirement two paragraphs
up. The guard compares positions in the file, so a clear below an early
`return`, or inside a conditional past the reset, exempts the reset on
paths where it never runs. Nothing in the tree is shaped that way —
every reset and the clear or zeroing that covers it are straight-line in
one block — and making it flow-sensitive is a reaching-definitions pass,
a different instrument. It is written here because a reader who takes
the two paragraphs above as execution claims would be over-crediting the
guard, which is the failure mode this file's own history is about.

`TestEveryReusedSliceThatHoldsAReferenceClearsToCap` is what enforces
it — over all three spellings above, and not over a general compaction
`x = x[:n]`. That last one is scope rather than a claim about the tree:
widening to it collects two dozen LOCAL slices the field lookup cannot
resolve, which says nothing about a reused field (`isPopOf` carries the
argument, and fixture arms pin what the matcher can and cannot see). Where that test LIVES is the other half
worth knowing: it walks every
non-test Go file in the whole tree, **nested modules included**, from the
ROOT module's suite. So a reset added in `packs/temporal-workflow` reddens
`go test ./...` at the repo root while that module's own `go test ./...`
stays green — the verify loop above will not show it to you, and the
failure message says so at the point it fires. A `retains nothing:`
comment above the reset is the documented escape, for elements that
genuinely cannot hold a reference.

**`TestNoDocCommentNamesTheDeclarationBelowIt` has exactly that shape,
and the same two consequences.** It walks every Go file in the tree,
tests and nested modules included, from the ROOT module's suite — so a doc
comment separated from its declaration in `packs/temporal-batch` reddens
`go test ./...` at the repo root while that module's own run stays green
and the loop above prints `all nested modules green`. Its findings name
the owning module for that reason. A doc comment whose first word is the
name of the declaration BELOW it is the signature, and the same goes for
a struct field and an interface method: an insertion between a
comment and its subject leaves the comment attached to the newcomer, both
files compile, `go doc` renders confidently, and the only symptom is a
paragraph describing the wrong thing.

**Heavy dependencies live in nested modules.** The rule is about what an
SDK drags in, not about the count: a dependency that pulls a client library,
a protocol stack or a transitive graph belongs in a nested module, and the
default answer to "this needs an SDK" is still a new nested module — see
`docs/specs/2026-08-10-pack-distribution.md`, and the doctrine's
issue/net-audit trail at [#160](https://github.com/WonderForgeLabs/gooey/issues/160)
/ [PR #162](https://github.com/WonderForgeLabs/gooey/pull/162).

What the rule is *not* is a ban on adding anything. This section used to
read "exactly two direct requirements … adding a third is a doctrine
change", and that framing made a small library sound like the same decision
as vendoring a cloud SDK. It is not, and treating it as one bought a
hand-rolled line-scanner where a parser belonged (`lfscheckout_test.go`,
which now uses `gopkg.in/yaml.v3` to read the workflows).

Judge a dependency by **what it compiles into**, not by the `require`
count — those are different questions and the module graph will not
distinguish them for you. `go mod graph` shows yaml.v3 pulling
`gopkg.in/check.v1`, which looks like a transitive dependency and is not
one: it is yaml's own *test* dep, so it is in the graph and in nothing that
builds. The check that answers the real question is:

```sh
go list -deps ./...     # what the non-test build actually compiles
```

A test-only dependency appears in neither that list nor a consumer's binary.

Read the current set with `go list -m all` rather than trusting a number
written here; a count in prose is a sample taken once, and this file has
already been wrong about one.

## Traps

**A single-package `go build` drops an executable into the current
directory**, named after the package's directory — `go build ./cmd/<name>`
from the repo root writes `<name>` there, and the same build inside a
nested module writes it into that module's root. `go build ./...` writes
nothing: a multi-package build discards its results. `.gitignore` covers
those binaries only as of the block's last regeneration, and nothing
checks that it is current. The block is **generated**: the
hand-maintained version it replaced listed 18 entries covering 16 of the
38 main packages the tree held then, two of them naming repo-root paths
no build has ever produced. Regenerate it (the command is in a comment
above the block) after adding, renaming or removing any main package; a
substring edit cannot maintain it. Use `go vet ./...` for a whole-repo check, or
`go build -o /tmp/gooey-bin/ ./...` when you actually want binaries; `-o`
accepts a directory for a multi-package build and leaves the tree clean.

**A `cmd/<name>` that matches a sibling package directory builds nothing,
silently.** `cmd/settingsdemo` could not become `cmd/settings` because
`settings/` exists: `go build ./cmd/settings` errors with `build output
"settings" already exists and is a directory`, `go build ./...` **exits 0
and writes no binary at all**, and `go build -o settings ./cmd/settings`
treats the name as an output *directory* and drops the executable inside the
source package. That is why the binary is `cmd/prefs` while the package it
exercises is `settings` — see
`docs/specs/2026-08-15-apps-rename.md`, which also carries the old→new
path map for every pre-2026-08-15 spec. The move itself is the
repo-restructure epic
([#238](https://github.com/WonderForgeLabs/gooey/issues/238)), whose `apps/`
relocation and demo-suffix scrub landed in
[PR #268](https://github.com/WonderForgeLabs/gooey/pull/268).

**`prop.Set` does not compare values** (`prop/prop.go:144`). Setting a
property to what it already holds still invalidates every dependent and
still costs a repaint. Guard at the call site if you need idempotence.

**Dependencies are recorded by the `Get` that actually runs.** A `Get`
behind an early `return`, or on the short-circuit side of `&&`/`||`,
drops out of the dependency set on the frames where it does not execute,
and the component goes deaf to that property — no error, no panic, just a
stale cell. Hoist `Get`s above early returns and OR the results afterward.
Damage-count tests catch this; nothing else does.

**Every width is a COLUMN count, and `len([]rune(s))` is not one.** A
`Measure`'s W, a popup's self-sizing width, a menu title's span, a paint
cursor's advance — all cells. A CJK character or an emoji is one rune and
TWO cells, so a rune count asks layout for a box narrower than its own
text. Clipping ([#357](https://github.com/WonderForgeLabs/gooey/issues/357),
landed in [PR #409](https://github.com/WonderForgeLabs/gooey/pull/409);
`Composer.build` brackets every `Render` with `Cells.Clip(bounds)`) does
not save you here and reading it as a safety net is the trap: it stops
the overflow reaching a NEIGHBOUR's cells, which is a different problem.
The glyph is still lost, silently, inside your own rect — and the
sentence this paragraph replaced said "nothing clips at the frame level",
which stopped being true on 2026-08-29 and would send a reader looking
for the missing characters somewhere on screen. Measure with `render.StringWidth`, clip with
`render.ClipCols` (which stops BEFORE a glyph that would overrun, so it
may return a column short — half a glyph is not drawable), and write
through `Buffer.SetString`, which lays the `render.Continuation` marker in
the second column. `Buffer.Set` in a per-rune loop does not, and a cursor
advanced one-per-rune writes the next glyph into a cell the previous one
already covers.

This is the invariant whose violation is loudest in consequence and
quietest in the suite: ~35 sites counted runes across
[#358](https://github.com/WonderForgeLabs/gooey/issues/358) with
everything green, because every fixture in the repo was ASCII, *and*
because six packages' `row(b, y)` test helpers rendered the continuation
marker as a literal rune — so no fixture could hold a wide glyph and be
asserted on. Three readers cover it. A whole row is `render.RowText(b, y)`.
A REGION of one is `render.SpanText(b, x, y, w)` — the form a test
asserting on a dock header, a menu row or a status gutter actually wants,
and its absence is why those six helpers grew back one directory over
([#516](https://github.com/WonderForgeLabs/gooey/issues/516)). The whole
buffer is `render.BufferText(b)`, every row newline-terminated, because a
dump of the screen is as common a thing to want as a row and every caller
that needed one wrote the loop out instead.

**Never hand-roll any of the three.**
`TestNoLoopBuildsTextFromCellRunes` enforces it, and it keys on the LOOP
SHAPE — a read of `Cell.Rune` per column that is added to text — because a
grep for one spelling missed the others
([#516](https://github.com/WonderForgeLabs/gooey/issues/516)). It reads
every Go file in the tree, nested modules included, from the ROOT module's
suite, so a loop added in a nested module reddens `go test ./...` at the
repo root while that module's own run stays green. A comment that starts
with `rune read on purpose:` on the loop is the documented escape, for a
loop that needs the runes themselves. To pin one of these,
use two strings of the same COLUMN width and different rune counts
(`"世界"` against `"abcd"`) and assert they measure alike; an ASCII
fixture agrees with itself under either rule and passes against the bug.

**A damage-count assertion is the only pin for a repaint claim.**
`Composer.Frame()` returns `(*Frame, int)` where the int is how many
components repainted; `App.PaintedLastFrame()` is the same number on the
runtime, and `Composer.Damage()` the rects. A bounds assertion or a "the
cell says X" assertion passes just as well when the entire tree repainted,
so it proves nothing about damage. Dozens of test files already assert exact
counts — `components/input_test.go`, `components/mouse_test.go`,
`components/background_test.go`, `components/tabs_test.go`,
`components/itemsview_test.go`, `components/validation_test.go`,
`./dynamic_test.go`, `format/graph_test.go`, `grpc/e2e_linux_test.go` and
more. How many is a grep for `PaintedLastFrame()` and for the second return
of `Composer.Frame()` away — not a number worth writing here, for the
reason the Verify section gives. They are contract tests, not a convenience
— [#30](https://github.com/WonderForgeLabs/gooey/issues/30) is where that
became the rule: if your change moves a number, that *is* the change, and it
needs justifying rather than updating.

**Event fields are `gooey.Action`, an interface** (`input.go:37`), not
`func()`. A bare `func(){}` literal does not assign — wrap it in
`gooey.Command(...)` or `gooey.NewCommand(...).When(canProp)`. Never test
one with `!= nil`; use `gooey.CanExecute(a)` (`input.go:50`), which is
nil-tolerant and also consults `CanExecute()`. A disabled binding keeps
bubbling rather than being consumed (`input.go:925` — the `CanExecute`
conjunct simply falls through to the next binding, then the next
ancestor).

**A `Startable`'s stop func must close AND join.** `close(done)` alone lets
a tick that already won its select post *after* `Close`, and lifetime tests
flake. Joining is what makes stop a barrier: Close ⇒ no further posts, ever.
The idiom now lives in `startable.go`, not hand-rolled per component:
`gooey.Every` (`startable.go:42`) owns it for periodic ticks — Timer,
Spinner, and ProgressBar all delegate to it (`components/timer.go:55`,
`components/spinner.go:113`, `components/progressbar.go:90`) rather than
writing their own
`done`/`stopped` channels. `gooey.Delays` (`startable.go:80`) owns the same
contract for a group of one-shot delays that stop together — Tooltip and
ToastHost each hold one as a field (`components/tooltip.go:66`,
`components/toast.go:179`) for per-hover shows and per-toast dismissals, where the count in flight is
unbounded and a single ticker doesn't fit. It was written out by hand in
seven controls until
[PR #281](https://github.com/WonderForgeLabs/gooey/pull/281) collapsed
them, and `App.Every` shipped the signal-no-join defect in the runtime
itself until [PR #282](https://github.com/WonderForgeLabs/gooey/pull/282)
delegated it too (`App.Every`, `app.go:416`). A `Startable` that still
hand-rolls its
own `done`/`stopped` pair is a claim that neither shape fits, and two make
it: `Companion.Start` (`components/companion.go:133`) joins a subprocess
`Wait()` rather than a ticker, and `FileWatcher.Start`
(`components/filewatcher.go:162`) reads the disk off the UI goroutine and
posts only what changed.

**Never call `Fd()` on the tty.** `os.File.Fd()` puts the file in blocking
mode and removes it from Go's netpoller; after that a pending `Read` is an
uninterruptible syscall that `Close` cannot cancel, and `SetReadDeadline`
fails with `ErrNoDeadline`. `Screen.control` (`term/term.go:119`) routes
every ioctl through `SyscallConn().Control` for exactly this reason. The
bug record, including the A/B evidence and the ordering subtlety that made
it look intermittent, is `docs/specs/2026-08-10-tty-read-lifecycle.md`.
`term`'s pty-backed lifecycle tests only compile on Linux.

**Headless verification is already written down.** Driving an app under
`script -qec` with `stty`, octal `printf` escapes (`sh` has no `\x`),
replaying the log through `render.Screen` instead of hunting for the last
`\x1b[H`, and the asciinema/`agg` recipe are all in
`docs/learn/howto/howto-testing.md`. Two consequences worth internalizing:
mouse input cannot be injected through a recording pty, so every feature
must stay keyboard-operable; and `agg` renders the cell plane only, so
captures need halfblock, never sixel or kitty.

## A red suite is yours

**There is no known-bad list here, and adding a static one is not allowed.**
Main is expected green. If a test fails, it is your problem until an **open
issue says otherwise** — and you establish that by reading the issue's
state, not by reading a sentence in this file.

This rule replaces a "Known-bad on main" section that named issues #182 and
#183 as pre-existing failures. Both were already fixed *in this file's own
ancestry* when it was written (`ba6a7ff`, `b5869ae` both precede `13ebe2b`),
so for its entire life the file told every reader to wave through a `-race`
failure in `handlers/temporal` and a SIGWINCH timing failure in the root
module — the two places a concurrency regression is most likely to land. It
also claimed CI runs `handlers/temporal` without `-race`; that had stopped
being true in `b5869ae`, the very fix it was citing. A stale dismissal is
worse than no list, because it spends the attention that would have caught
the bug (issue #207).

So the mechanism for any future entry has to be **derived or expiring, never
hand-maintained**:

- cite an issue number and require the reader to check that it is still
  **open** — a closed issue means the entry is dead and the failure is real;
- never assert "this failure is expected" in prose that outlives the fix;
- prefer `t.Skip` with the issue number in the skip message, so the claim
  lives next to the test and dies with it in the same commit.

If you believe a failure is pre-existing, confirm it against `origin/main`
in a clean checkout and report *that*, rather than inheriting the belief.
