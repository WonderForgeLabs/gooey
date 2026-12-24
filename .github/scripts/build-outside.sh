#!/usr/bin/env bash
# build-outside.sh [REV]: installs every module of this repo that others can
# import, at REV (default: origin/main), into an empty module, and builds it.
# Exits 1 when one does not build, and names it.
#
# Nothing in the repo can see this. go.work builds each module against the
# code next to it, but a user gets the versions that its go.mod requires. A
# pull request cannot be asked to pass it either: one that changes core and
# mcp together cannot require its own commit. So build-outside.yml runs it on
# main every week (#515).
#
# apps/* are left out, because `go install` refuses a module with replace
# lines, and tools/ because it has no packages to import.
#
# Needs bash, git, go and the network. REV must be pushed.
set -euo pipefail
cd "$(dirname "$0")/../.."
rev="$(git rev-parse --verify "${1:-origin/main}^{commit}")"
self=github.com/WonderForgeLabs/gooey
mods="$(git ls-tree -r --name-only "$rev" |
  grep -E '(^|/)go\.mod$' | grep -vE '^(apps|tools|vendor)/' | sed -E 's|/?go\.mod$||')"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GOWORK=off GOFLAGS=-mod=mod

failed=()
while IFS= read -r mod; do
  path="$self${mod:+/$mod}"
  mkdir "$work/m"
  if (
    cd "$work/m"
    go mod init example.com/outside
    go get "$path/...@$rev"
    go build -o /dev/null "$path/..."
  ) </dev/null >"$work/log" 2>&1; then
    echo "ok    $path"
  else
    failed+=("$path")
    echo "FAIL  $path"
    tail -n 15 "$work/log" | sed 's/^/      /'
  fi
  rm -rf "$work/m"
done <<<"$mods"

[ "${#failed[@]}" = 0 ] && exit 0
cat >&2 <<EOF

${#failed[@]} module(s) do not build outside this repo at $rev: ${failed[*]}
If the errors name something that core has on main, the requires are too old.
Move them all, in a reviewed PR:

  .github/scripts/bump-own-requires.sh
EOF
exit 1
