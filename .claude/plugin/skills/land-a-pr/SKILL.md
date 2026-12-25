---
name: land-a-pr
description: Get a gooey PR from branch to merged through this repo's actual gate. Use when opening a PR, reading review feedback, deciding whether a red or green check means anything, stacking dependent PRs, or waiting on CI. Covers what the claude-review status means, distinguishing infrastructure failures from verdicts, clearing a finding with a pr-feedback issue, the house commit and PR conventions, and why gh stack refuses an atomic merge.
---

# Land a gooey PR

## Before you push

```sh
git status --porcelain --untracked-files=all    # porcelain alone never descends
                                                # into an untracked directory
"${CLAUDE_PLUGIN_ROOT}"/scripts/verify.sh
gofmt -l $(git diff --name-only origin/main -- '*.go')
```

That last one matters more than it looks: **nothing in this repo checks
formatting.** `ci.yml` runs `go vet ./...`, which says nothing about gofmt; no
test in the tree invokes it; the only mentions in `.github/` are
`Bash(gofmt:*)` in the two Claude bots' `allowed_tools`. Re-derive that rather
than believing it:

```sh
command grep -rn gofmt .github/ ; command grep -rln gofmt --include='*_test.go' .
```

So an unformatted file gets to main unless a *reviewer* notices — which has
cost a PR a gate failure. The plugin's PostToolUse hook warns at edit time; this
is the second net.

## House conventions

- **Never `git add -A`.** Explicit pathspecs, always. This is how build
  artifacts entered this history. Commit with `-- <paths>` too, because another
  agent's staged change in a shared checkout otherwise rides along.
- Commit messages end with:
  `Co-Authored-By: Claude Opus 5 (1M context) <noreply@anthropic.com>`
- PR bodies: **explain the why, name the evidence, state what you did not do.**
  Read a few recent merges (`git log --format=%B -3`) — the bar is high and it
  is the repo's actual style, not a slogan. End the body with:
  `🤖 Generated with [Claude Code](https://claude.com/claude-code)`
- **Stack related PRs.** Standing instruction: base a dependent PR on the PR it
  depends on, never on `main`, and put "Stacked on #N" in the body. Emergency
  solo fixes are the only exception.
- Never commit, amend, push or merge by hand unless you were asked to. Never
  force-push `main`. For a PR that you were asked to open, two steps are standing
  instructions and need no new ask (CLAUDE.md, "Pull requests"): push fixes for
  red checks and review feedback, and turn on auto-merge when the review has
  passed for the head commit. Do not turn it on for a PR whose base is not
  `main`; see "Stacks" below for how a stack lands.

## The gate, as it actually behaves

Run `gh pr checks <N>` and expect roughly: one `discover` job, one matrix
leg per NON-EMPTY tier, named for the tier and the number of modules in it
— `vet (N modules)`, `test (N modules)`, `race (N modules)` — then
`modules`, `contract`, `image`, plus the jobs `Claude review` and `Review
gate`, and the commit status `claude-review`, which is the review's verdict.

"One per non-empty tier" rather than "three" on purpose. `discover` builds
the legs with `group_by(.mode)`, which cannot emit a tier nothing landed
in, so three is today's count and not a structural guarantee — delete
every `apps/*` module and the `vet` leg stops existing. The module counts
move the same way, whenever a module is added. Nothing pins this file
against `ci.yml`, so a number written here would go stale silently; read
the run.

A leg is a batch, so a red `race (N modules)` does not tell you WHICH
module broke — the leg names them in its `::error::` annotations and step
summary, and keeps going past its first failure so the list is complete.
Read the annotations, not just the check name.

**Do not learn the leg names from this file.** They are derived from the module
discovery, so they change when the tree does:

```sh
gh pr checks <N>
```

### `claude-review` is the review's verdict

The review and its merge gate come from
[ci-kit](https://github.com/WonderForgeLabs/ci-kit), through
`.github/workflows/claude-review.yml`. Read the commit status `claude-review`, not
the workflow's jobs:

- **pending**: the review runs, or it has not started.
- **success**: a review of exactly this commit exists, and each Blocking finding is
  fixed or tracked in an open `pr-feedback` issue. Dependabot's updates, and a gate that
  a person passed with `force_pass`, have no review: the status's description says so.
- **failure**: Blocking findings are open, a hold label is on the PR, or the review did
  not finish. The gate's comment on the PR says which one, and quotes the error.

It fails closed: a review that crashed, posted nothing, or read another commit is a
failure. So a red status is not always about your change. When the gate's comment says
that the job is at fault, start the review again:

```sh
gh workflow run claude-review.yml -f pr_number=<N>
```

After you filed the open findings as issues, add `-f gate_only=true`: that grades the
review that is there, with no new one.

A PR that edits `claude-review.yml` has no automatic review, because claude-code-action
refuses to run an edited copy of the workflow. The same command reviews it, with the
copy on `main`.

Related, and the exception is the actionable half: **which pool a job runs on
decides what a long pending means, and it is not one answer for all the bots.**
The @claude bot comes from forge's reusable workflow and runs on
`forge-runners-default-vsphere` (ADR-048), so when the homelab ARC listener is down it
queues forever rather than failing. A job pending a long time with no log is that, not
your PR.

The jobs of `ci.yml`, `vendor-freshness.yml` and `vendor-autofix.yml` are
GitHub-hosted (`ubuntu-latest`), so a pending `race (N modules)` is never the ARC listener.
Look at GitHub's status page or the account's limit on concurrent hosted jobs.

The jobs of `claude-review.yml` are `ubuntu-latest`, and so are **both** jobs of the
`claude-make-follow-up-issues` bot recommended below, `remove-label` included. Those
are unaffected by the homelab entirely, so the "ARC listener is down" diagnosis is
simply wrong for them. `issue-intake` and `issue-reopen-audit` use the `-small-` and `-agent-`
pools.
Derive it rather than remembering it:

```sh
grep -rn 'runs-on\|uses: WonderForgeLabs' .github/workflows/
```

gooey does not require `claude-review`, so nothing stops a merge while it is red. Check
it yourself before you turn on auto-merge.

### Clearing a finding

A review finding clears **either** by a fix **or** by an issue that is open and
labelled `pr-feedback`. Only the findings under `Blocking` count, and filing the
issue clears one: file it, then run the gate again as above, no push needed. Which means a green gate
may mean *filed*, not *fixed*; if you inherit a green PR, check whether the
findings were deferred.

To file them in bulk, apply the `claude-make-follow-up-issues` label: a bot
reads every review surface, groups the findings, files one issue per group, and
removes the label so it can be re-applied. A run that leaves no open
`pr-feedback` issue linked from its summary comment is red and stamps the PR
`failed:pr-follow-up-issues`: those findings are not filed.

**Read every comment surface before merging.** Issue-level comments, inline
review comments, and thread replies are three different API endpoints, and a
green check is not consent:

```sh
gh pr view <N> --comments
gh api --paginate repos/WonderForgeLabs/gooey/pulls/<N>/comments
gh api --paginate repos/WonderForgeLabs/gooey/pulls/<N>/reviews
```

Also read the **first** attempt: `gh run view` and the check-runs API show only
the latest attempt, so a re-run hides the run that actually decided. Fetch
`/attempts/1/jobs`.

## Stacks

**Stack related PRs.** Base a dependent PR on the PR it depends on, never on
`main`. That is the standing rule here and it is the only thing in this section
that is a decision rather than a behaviour.

Everything else about `gh stack` is behaviour of a **v0.1.0 extension**, which
makes it the one place in this plugin where remembered facts would be written
down for a component guaranteed to drift — the exact defect the plugin exists to
remove. So: run the help, do not trust this file.

```sh
gh stack link --help      # retargets bases, and PUSHES; does not rebase
gh stack rebase --help    # the cascading rebase — the fix for a broken chain
gh stack merge --help     # what is checked locally vs. by GitHub
gh stack submit --help
```

The judgement worth carrying, which `--help` will not tell you:

- `link` gets you a stack whose branches need not form a real linear chain, and
  the atomic `merge` will not paper over that. **Note which layer refuses**:
  `merge` does no client-side linearity check at all — "Only basic pull request
  state is checked before merging (open and not a draft); GitHub evaluates
  branch protection and repository rules when the merge runs" — so the failure
  comes back from GitHub, that is where to read it, and no local flag bypasses
  it ("Bypassing merge requirements is not supported for stacks").
- The built-in fix is **`gh stack rebase`**, a cascading rebase that ensures
  each branch has the previous layer's tip in its history. Reach for that before
  rebasing by hand or merging bottom-up.
- `gh stack submit` saying "up to date" has been *observed* to be about PR
  metadata rather than the branch tip — but that observation is **uncertified**,
  and `submit --help` says the opposite ("1. Pushes all branches to the
  remote"). Reproducing it means running `submit` against a live stack, which is
  a write nobody should make to check a doc. The mitigation is cheap either way,
  and the docs promising a push makes it *more* worth doing, not less: confirm
  the tip with `git rev-parse` against the remote instead of trusting the
  message.

**A squash merge orphans the stack above it.** After the bottom PR squash-lands,
the ones above it need `git rebase --onto`; find `<oldbase>` as the commit whose
*tree* diff against the squash commit is empty. A two-dot tree diff predicts
nothing about how a merge will go, and branch-head ancestry reads "not merged"
for every squash-merged PR whether it landed or was stranded — check
`merge_commit_sha` ancestry instead, and validate your method against a
known-good case before trusting it.

**`gh stack sync` is the obvious tool for that and it is not sufficient.** Its
documented step 4 cascade-rebases stack branches onto their updated parents and
step 5 force-pushes them atomically; nothing in its contract is
*boundary-aware*, and a boundary-unaware replay after a squash is exactly what
manufactures the spurious conflicts above. (Reasoned from
`gh stack sync --help`, not observed — certifying it would mean force-pushing a
stranded stack.) This is the **opposite** call from the `link`/`merge` case
further up, where `gh stack rebase` *is* the built-in answer you should reach
for, and the two situations look alike without being alike: the hard part of a
post-squash recovery is not the rebase, it is finding the commit at which
main's squash and the stack's originals are the same tree — a judgement no
cascade makes for you.

One landmine: **a workflow `uses:` pointing at a feature branch fails at LOAD
time.** Deleting that branch kills every job in the file, including ones that
never needed it. Split workflow commits out rather than merging that in.

## Waiting

```sh
gh run watch <run-id>     # not a polling loop
```

Back off rather than hammering; the `@claude` bot runs on a self-hosted pool shared
with the whole org.

## Before you say it is ready

- [ ] `verify.sh` exited 0, and `gofmt -l` on the changed `.go` files is empty
- [ ] `git status --porcelain --untracked-files=all` shows no binaries
- [ ] Every commit used explicit pathspecs
- [ ] The PR body says why, names the evidence, and states what you did not do
- [ ] Any damage-count number the change moved is justified in the body, not
      silently updated
- [ ] The commit status `claude-review` is green on the head commit
- [ ] You read all three comment surfaces, and attempt 1 of any re-run
- [ ] Every finding is fixed, or has an **open** `pr-feedback` issue
- [ ] If this is part of a stack, its base is the PR below it and the body says
      "Stacked on #N"
