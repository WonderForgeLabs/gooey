export const meta = {
  name: 'pr-babysit',
  description: 'Drive a PR (or a stack) from open to 100%: watch checks, read every comment surface, distinguish infra from real failures, back off up to 8h',
  whenToUse: 'After opening a PR. Loops until the PR is green AND every review finding is resolved. Use for a stack too — it reports per-PR so the coordinator can merge in order.',
  phases: [
    { title: 'Assess', detail: 'per-PR: checks, verdict, findings — in parallel' },
    { title: 'Decide', detail: 'what to fix, what to wait on, how long to sleep' },
  ],
}

// A PR is not done when it is green. It is done when it is green AND
// every finding is resolved AND a review actually rendered a verdict.
// Those are three different facts and CI reports only the first.
//
// This workflow ASSESSES and RECOMMENDS; it does not push, and it does
// not merge. The coordinator (or the owning agent) acts on its verdict.
// Run it repeatedly — it is one turn of the babysit cycle, not the loop.
//
//   Workflow({ name: 'pr-babysit', args: { prs: [207, 208] } })
//   Workflow({ name: 'pr-babysit', args: { prs: [207], attempt: 3 } })
//
// `attempt` drives the backoff recommendation: infra faults here recover
// on their own timescale, and hammering them wastes runner capacity that
// other sessions are queued for.
const REPO = (typeof args === 'object' && args?.repo) || '/home/elan/repos/WonderForgeLabs/gooey'
const SLUG = (typeof args === 'object' && args?.slug) || 'WonderForgeLabs/gooey'
const PRS = (typeof args === 'object' && args?.prs) || []
const ATTEMPT = (typeof args === 'object' && args?.attempt) || 1

if (!PRS.length) {
  return { error: 'pr-babysit needs args.prs — e.g. { prs: [207] }. Nothing to assess.' }
}

const RULES = `You are assessing pull requests in ${SLUG} (checkout at ${REPO}).

READ-ONLY: no pushes, no merges, no edits, no new comments. You report; someone else acts.

## Two things about this repo's checks that will mislead you

**1. The review's verdict is the commit status \`claude-review\`, not a job.** The merge gate publishes it for one commit: \`gh api repos/${SLUG}/commits/<head SHA>/status --jq '.statuses[] | select(.context == "claude-review")'\`.
  - success: a review of exactly this commit exists, and every Blocking finding is fixed or tracked in an open \`pr-feedback\` issue. verdictSha is the head SHA. When the description says that Dependabot's updates are checked by CI, or that a person passed the gate by hand (force_pass), that is the verdict too: verdictSha is the head SHA and verdictRendered is true. Say in verdictSummary that there was no review, and do not start one.
  - pending or missing: the review runs or has not started. No verdict is rendered yet.
  - failure: read its description and the gate's comment on the PR ("Merge gate failed"). Open Blocking findings and a hold label are verdicts. "The review did not finish" or "no summary" means that NO REVIEW EXISTS for this commit.

  The findings are in the newest comment by claude[bot] that ends with \`<!-- claude-review-sha: <head SHA> -->\`. A comment for an older commit says nothing about this one.

**2. A re-run hides the deciding attempt.** \`gh run view\`, check-runs, and \`/actions/runs/<id>/jobs\` all report ONLY the latest attempt. A job that failed on attempt 1 shows as queued. Read it explicitly:
  \`gh api repos/${SLUG}/actions/runs/<id>/attempts/1/jobs\`

## Read ALL THREE comment surfaces
\`gh pr view N --comments\` (issue-level), \`gh api repos/${SLUG}/pulls/N/comments\` (inline), \`gh api repos/${SLUG}/pulls/N/reviews\` plus replies. Green checks are not consent, and a finding raised in a thread reply is still a finding.`

phase('Assess')

const PR_SCHEMA = {
  type: 'object',
  required: ['pr', 'draft', 'draftReason', 'labels', 'baseRef', 'headSha', 'verdictSha', 'reviewRun', 'autoMerge', 'mergeable', 'checksGreen', 'failingChecks', 'verdictRendered', 'verdictSummary', 'openFindings', 'infraFailures', 'realFailures'],
  properties: {
    pr: { type: 'integer' },
    draft: { type: 'boolean' },
    draftReason: { type: 'string', description: 'text of the "Draft reason:" line in the PR body; empty when there is none' },
    labels: { type: 'array', items: { type: 'string' } },
    baseRef: { type: 'string', description: 'the branch the PR merges into' },
    headSha: { type: 'string', description: "full 40-character SHA of the PR's head commit" },
    verdictSha: { type: 'string', description: 'full 40-character head SHA of the review run that wrote the verdict; empty when no verdict is rendered or its commit is unknown' },
    reviewRun: { type: 'string', enum: ['queued', 'in_progress', 'completed', 'none'], description: 'state of the newest "Claude review" workflow run for headSha; none when no run exists for that commit' },
    autoMerge: { type: 'boolean', description: 'auto-merge is on now' },
    mergeable: { type: 'string' },
    checksGreen: { type: 'boolean', description: 'code lanes only — review lanes are assessed separately' },
    failingChecks: { type: 'array', items: { type: 'string' } },
    verdictRendered: { type: 'boolean', description: 'a completed run AND a real verdict in the comment body, for the head commit' },
    verdictSummary: { type: 'string' },
    openFindings: {
      type: 'array',
      items: {
        type: 'object',
        required: ['finding', 'surface', 'addressed'],
        properties: {
          finding: { type: 'string' },
          surface: { type: 'string', description: 'issue-level | inline | review | thread reply' },
          addressed: { type: 'string', description: 'fixed in branch (cite the commit) | declined with reason | OPEN' },
        },
      },
    },
    infraFailures: { type: 'array', items: { type: 'string' }, description: 'failures NOT caused by this branch' },
    realFailures: { type: 'array', items: { type: 'string' }, description: 'failures this branch must fix' },
  },
}

const assessments = await parallel(PRS.map((n) => () => agent(`${RULES}

Assess **PR #${n}** and report its true state.

Gather: draft status (and the "Draft reason:" line of the body, if any), labels, base branch, head SHA, the newest "Claude review" run for that SHA and its state, the commit status claude-review, whether auto-merge is on, mergeable state, every check with its conclusion, and all three comment surfaces.

**Classify every failure as INFRA or REAL — this is the field that decides what happens next:**

- **INFRA** — not caused by this branch. TLS certificate altname errors, OIDC token fetch failures, jobs queued with no runner assigned, a review lane that never renders a verdict, a shim propagating another workflow's failure. These need waiting or a re-run, never a code change.
- **REAL** — this branch must change. A failing test, a vet/lint error, a reviewer's finding, a merge conflict.

When you cannot tell, say so explicitly and put it in neither list. A misclassified infra failure wastes a fix; a misclassified real failure wastes hours of sleeping.

For **openFindings**, list every finding from every surface with whether it is fixed (cite the commit), explicitly declined (with the reason), tracked in an open \`pr-feedback\` issue (name it), or still OPEN. A finding nobody answered is open even if the PR is green.

If the commit status claude-review is a failure because the review did not finish, set verdictRendered=false and quote its reason.`,
  { schema: PR_SCHEMA, phase: 'Assess', label: `assess:#${n}` })))

// GitHub does not gate on the review, and a DONE PR goes on to auto-merge.
// So a verdict for an older commit is thrown out here, not left to a prompt.
const ok = assessments.filter(Boolean).map((a) => ({
  ...a,
  verdictRendered: a.verdictRendered && a.headSha !== '' && a.verdictSha === a.headSha,
}))
const dropped = PRS.filter((_, i) => !assessments[i])
if (dropped.length) {
  log(`WARNING: ${dropped.length}/${PRS.length} PR assessments FAILED and were not evaluated: ${dropped.join(', ')}`)
}

phase('Decide')

const DECIDE_SCHEMA = {
  type: 'object',
  required: ['perPR', 'sleepSeconds', 'sleepReason', 'needsEscalation', 'escalate'],
  properties: {
    perPR: {
      type: 'array',
      items: {
        type: 'object',
        required: ['pr', 'state', 'nextAction', 'readyForReview', 'blockedBy'],
        properties: {
          pr: { type: 'integer' },
          state: { type: 'string', enum: ['DONE', 'FIX', 'WAIT', 'ASK'], description: 'DONE = green AND verdict rendered AND every finding resolved' },
          nextAction: { type: 'string', description: 'the single next thing to do' },
          readyForReview: { type: 'boolean', description: 'if draft: should it be marked ready now?' },
          blockedBy: { type: 'string' },
        },
      },
    },
    sleepSeconds: { type: 'integer', description: 'how long before the next babysit turn' },
    sleepReason: { type: 'string' },
    // A boolean, not a magic string: the log used to compare against the
    // literal "nothing", so "None." or "N/A" silently read as an escalation.
    needsEscalation: { type: 'boolean' },
    escalate: { type: 'string', description: 'what to put to a human; empty when needsEscalation is false' },
  },
}

const decision = await agent(`${RULES}

Decide the next move for each PR, and how long to wait before looking again.

ASSESSMENTS (attempt ${ATTEMPT}):
${JSON.stringify(ok, null, 2)}${dropped.length ? `\n\nNOT ASSESSED — the agent for these PRs failed: ${dropped.join(', ')}. Do NOT mark them DONE; set state=ASK and say they were not assessed.` : ''}

Per PR, set **state**. One case comes before the rest. GitHub keeps auto-merge on after a push and waits only for the required checks, not for the review, a finding, or a hold. So when autoMerge is true and any of these holds, the state is FIX and the first nextAction is to turn auto-merge off (gh pr merge <n> --disable-auto):
  - verdictRendered is false;
  - an entry in openFindings is still OPEN;
  - realFailures is not empty;
  - the PR is on hold (labels has do-not-merge or do not merge, or the owner said so);
  - baseRef is not main.
- **DONE** — code checks green, a verdict RENDERED for the head commit (verdictSha equals headSha), and every finding fixed, explicitly declined or tracked in an open \`pr-feedback\` issue. All three. Green alone is not DONE. Its nextAction is to turn on auto-merge (gh pr merge <n> --auto --squash), unless the PR is on hold (labels has do-not-merge or do not merge, or the owner said so) or its baseRef is not main; then say what it waits for instead.
- **FIX** — there are realFailures or open findings, or the review is over without a verdict: verdictRendered is false and reviewRun is completed or none. Waiting never fixes that one, so its nextAction is to start the review again: gh workflow run claude-review.yml -f pr_number=<N>. Name the single next action.
- **WAIT** — only infra failures, checks still running, or no verdict for the head commit yet while reviewRun is queued or in_progress. Nothing to do but wait.
- **ASK** — genuinely ambiguous, or a decision that is not yours: whether to drop a severable PR, whether an unclassifiable failure is infra, what to do when the review cannot be re-run or a re-run (attempt 3+) still leaves no verdict.

**readyForReview**: PRs open ready for review. A draft needs a "Draft reason:" line in its body, and waiting for CI or the review is not a reason. A draft with no such line (draftReason is empty), or whose reason no longer holds, should be marked ready now. Say so when it applies.

**sleepSeconds** — the backoff, and be deliberate:
- REAL failures present → small (60-300s). There is work to do; sleeping does nothing. The same goes for a review that must be re-run.
- Checks genuinely running → moderate (300-900s).
- INFRA failures, attempt ${ATTEMPT} → back off progressively. Roughly: attempt 1-2 → 900s, 3-4 → 3600s, 5+ → up to **28800s (8 hours)**. These faults recover on their own timescale, and hammering them burns runner capacity other sessions are queued behind.
- Everything DONE → 0.

**escalate** — put to a human anything that is a decision rather than a task: dropping a severable PR, a PR the owner holds, a finding you disagree with, or infra that has not recovered after several long waits. When in doubt, escalate: a needless question costs a message, a wrong autonomous call costs a revert.`,
  { schema: DECIDE_SCHEMA, phase: 'Decide', label: 'decide' })

const done = decision.perPR.filter((p) => p.state === 'DONE').length
log(`${done}/${PRS.length} done (${ok.length} assessed${dropped.length ? `, ${dropped.length} FAILED` : ''}) · sleep ${decision.sleepSeconds}s · ${decision.needsEscalation ? 'ESCALATE' : 'no escalation'}`)

return { decision, assessments: ok, notAssessed: dropped }
