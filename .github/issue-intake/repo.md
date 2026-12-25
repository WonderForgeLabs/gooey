<!-- Yours to edit: what the issue intake agent has to know about this repo. -->

gooey is a Go terminal-UI framework. Words that issue titles here use, for the search and for
the epic: `render`, `graphics`, `prop`, `markup`, `components`, `layout`, `input`, `mouse`,
`imaging`/`imagefmt`, `reader`, `browser`, `sysmon`, `term`, `handlers/temporal`, `mcp`,
`grpc`/`proto`, `examples`, `docs`.

- The cell plane (`render`) and the pixel plane (`graphics`) are two planes, not two rendering
  modes. An issue that wants one "rendering mode" for both is a design change, not a bug.
- State flows through `*prop.Property[T]` handles with dirty tracking. Layout always runs and is
  cheap. Repaint is for dirty parts only.
- Core gooey depends only on `golang.org/x/term`. `handlers/temporal` and `mcp` are separate Go
  modules on purpose, to keep the dependencies of their SDKs out of the root module.

**Labels.** There is no `area:*` family. If nothing fits besides the kind of issue, add only the
kind. Never add `claude-make-follow-up-issues` (it files issues), `do-not-merge` (it blocks
merges), `needs-human`, an `audit:*` label, or `dependencies`, `go`, `rust` and `javascript`
(Dependabot's).

**Epics.** They are titled `Epic: …` here, not `[Epic] …`, and have the `epic` label. Search by
the label: `gh issue list -R WonderForgeLabs/gooey --label epic --state open --limit 100 --json number,title`.
The open epics cover most of the framework, so prefer one of them. Title a new one
`Epic: <scope>` and give it the `epic` label too.

**Priority.** gooey is a library, not a running service.

- P0: rare: data loss, a security hole, or a broken build or release on `main`
- P1: it blocks other work, hits many users, or is a regression
- P2: normal features and bugs, a rendering bug too
- P3: nice to have, small improvements
- P4: backlog, someday

**The other board fields.**

- Critical Path: the option that matches the subsystem, or `None` while that is the only one.
- Sprint: `current` for P0, P1 and P2, none for P3 and P4.
- Start Date and Target Date: only when the issue states them.
