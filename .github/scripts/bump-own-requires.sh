#!/usr/bin/env bash
# bump-own-requires.sh [REV]: makes every go.mod require this repo's own
# modules at REV (default: origin/main), and runs `go work vendor`. All of them
# move together: TestNestedModulesRequireResolvableGooeyVersions wants one
# commit for the whole tree. REV must be on main, or no proxy can serve it.
set -euo pipefail
cd "$(dirname "$0")/../.."
rev="$(git rev-parse --verify "${1:-origin/main}^{commit}")"
git merge-base --is-ancestor "$rev" origin/main || { echo "$rev is not on origin/main" >&2; exit 2; }
version="v0.0.0-$(TZ=UTC git show -s --date=format-local:%Y%m%d%H%M%S --format=%cd "$rev")-$(git rev-parse --short=12 "$rev")"
echo "requiring $version"
git ls-files -z -- '*go.mod' ':!vendor' |
  xargs -0 sed -i -E "s#(github\.com/WonderForgeLabs/gooey[^ ]*) v0\.0\.0-[0-9]{14}-[0-9a-f]{12}#\1 $version#"
go work vendor
