#!/usr/bin/env bash
# Tests for check.sh. No network: a stub `gh` answers from files and records
# its arguments. Run by ci.yml's discover job.
set -uo pipefail

SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check.sh"
FAILURES=0
WORK="$(mktemp -d)"
trap 'rm -rf "${WORK}"' EXIT
mkdir -p "${WORK}/bin"
cat > "${WORK}/bin/gh" <<EOF
#!/usr/bin/env bash
echo "\$*" >> "${WORK}/calls"
case "\$*" in
  *"/comments?"*)          cat "${WORK}/comments" ;;
  *"labels=pr-feedback&state=open"*)  cat "${WORK}/issues" ;;
esac
EOF
chmod +x "${WORK}/bin/gh"

MARKER='[follow-up-issues-run-77-1]: #'
# Two pages, as --paginate prints them: 9 and 12 are issues, 13 is a PR.
ISSUES='[{"number":9},{"number":13,"pull_request":{}}][{"number":12}]'

# check <name> <want_status> <want_message> <comments json> [<issues json>]
# A failure must label the PR, and a pass must take the label off instead.
check() {
  local name="$1" want="$2" msg="$3" got=0 labelled=0 cleared=1
  printf '%s' "$4" > "${WORK}/comments"
  printf '%s' "${5-$ISSUES}" > "${WORK}/issues"
  # An absent file makes the stub's cat fail, which is a failed API call.
  [ "$4" = API_DOWN ] && rm "${WORK}/comments"
  [ "${5-}" = API_DOWN ] && rm "${WORK}/issues"
  : > "${WORK}/calls"
  env PATH="${WORK}/bin:${PATH}" GH_TOKEN=stub REPO=o/r PR_NUMBER=5 \
    MARKER="$MARKER" LABEL=failed:x bash "$SCRIPT" > "${WORK}/out" 2>&1 || got=$?
  grep -qF 'issues/5/labels -f labels[]=failed:x' "${WORK}/calls" && labelled=1
  grep -qF -- '-X DELETE repos/o/r/issues/5/labels/failed:x' "${WORK}/calls" && cleared=0
  if [ "$got" != "$want" ] || [ "$labelled" != "$want" ] || [ "$cleared" != "$want" ] || ! grep -qF "$msg" "${WORK}/out"; then
    echo "FAIL: ${name}: status=${got} labelled=${labelled} not-cleared=${cleared} (want ${want} for all), output:"
    cat "${WORK}/out"
    FAILURES=$((FAILURES + 1))
    return
  fi
  echo "ok: ${name}"
}

comment() { jq -nc --arg b "$1" '[{body:"unrelated #9"},{body:null},{body:$b}]'; }

check "no summary comment: the #554 runs" 1 "posted no summary" '[]'
check "only another run's summary" 1 "posted no summary" \
  "$(comment '[follow-up-issues-run-76-1]: # filed #12')"
check "a summary that links nothing" 1 "links no open pr-feedback" "$(comment "$MARKER filed 3 issues")"
check "a summary that links an unlabelled issue" 1 "links no open pr-feedback" "$(comment "$MARKER filed #8")"
check "a number that only starts like an issue's" 1 "links no open pr-feedback" "$(comment "$MARKER filed #120")"
check "a summary that links only a PR" 1 "links no open pr-feedback" "$(comment "$MARKER see #13")"
check "another repo's issue by number" 1 "links no open pr-feedback" "$(comment "$MARKER see o/other#12")"
check "another repo's issue by URL" 1 "links no open pr-feedback" \
  "$(comment "$MARKER https://github.com/o/other/issues/12")"
check "comments unreadable" 1 "Could not read" API_DOWN
check "issues unreadable" 1 "Could not list" "$(comment "$MARKER filed #12")" API_DOWN
check "an issue linked by number, on page two" 0 "tracked in: 12" "$(comment "$MARKER filed #12")"
check "an issue linked by URL" 0 "tracked in: 9" \
  "$(comment "$MARKER [x](https://github.com/o/r/issues/9)")"
check "an issue linked by its full reference" 0 "tracked in: 12" "$(comment "$MARKER see o/r#12.")"
check "several issues, some not tracked" 0 "tracked in: 12 9" "$(comment "$MARKER #9 #12 #8")"

if [ "${FAILURES}" -gt 0 ]; then
  echo "${FAILURES} test(s) failed"
  exit 1
fi
echo "All verify-follow-up-filed tests passed"
