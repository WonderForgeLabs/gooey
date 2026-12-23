#!/usr/bin/env bash
# Body of the verify-follow-up-filed composite action. See action.yml for the
# input contract; every value arrives via the environment.
#
# The rule: this run's summary comment exists, and it links at least one issue
# that is open and carries `pr-feedback`, which is what the merge gate accepts
# as tracked. An EXISTING issue counts, because a repeat run
# can correctly find every finding already tracked. A run with nothing to
# track fails too: somebody applied the label to have findings filed, so
# "none were" is for a person to read, not for a green check to hide.
set -uo pipefail

fail() {
  echo "::error::$1"
  gh label create "$LABEL" --repo "$REPO" --color "b60205" \
    --description "$LABEL: the run did not leave its findings tracked in an issue" >/dev/null 2>&1 || true
  gh api "repos/${REPO}/issues/${PR_NUMBER}/labels" -f "labels[]=${LABEL}" >/dev/null \
    || echo "::warning::Failed to apply ${LABEL} to #${PR_NUMBER}"
  exit 1
}

# Listed, not searched: the search index lags behind an issue just created.
comments="$(gh api --paginate "repos/${REPO}/issues/${PR_NUMBER}/comments?per_page=100")" \
  || fail "Could not read the comments of #${PR_NUMBER}, so nothing was verified."
issues="$(gh api --paginate "repos/${REPO}/issues?labels=pr-feedback&state=open&per_page=100")" \
  || fail "Could not list the pr-feedback issues, so nothing was verified."

summary="$(jq -r --arg m "$MARKER" '.[] | select(.body // "" | contains($m)) | .body' <<<"$comments")"
[ -n "$summary" ] \
  || fail "The run posted no summary comment on #${PR_NUMBER}. Treat its findings as NOT filed."

# "#12", "owner/repo#12" or an issue URL, each taken WITH what precedes it, so
# that another repo's #12 is not read as this one's. A PR carries labels too,
# so PRs are dropped.
linked="$(grep -oE '[[:alnum:]_./-]*(#|/issues/)[0-9]+' <<<"$summary" \
  | grep -iE "^((${REPO})?#|//github\.com/${REPO}/issues/)[0-9]+\$" \
  | grep -oE '[0-9]+$' | sort -u)"
tracked="$(jq -r '.[] | select(has("pull_request") | not) | .number' <<<"$issues" | sort -u)"
filed="$(comm -12 <(printf '%s\n' "$linked") <(printf '%s\n' "$tracked") | grep . | tr '\n' ' ')"
[ -n "$filed" ] \
  || fail "The summary comment on #${PR_NUMBER} links no open pr-feedback issue. Treat its findings as NOT filed."

# A retry that worked must not keep the red run's label. Absent is a 404.
gh api -X DELETE "repos/${REPO}/issues/${PR_NUMBER}/labels/${LABEL}" >/dev/null 2>&1 || true
echo "Findings tracked in: ${filed}"
