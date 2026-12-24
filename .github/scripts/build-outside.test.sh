#!/usr/bin/env bash
# build-outside.sh and bump-own-requires.sh against a small repo and a stub go.
# No network.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
self=github.com/WonderForgeLabs/gooey
old=v0.0.0-20260101000000-aaaaaaaaaaaa

repo="$work/repo"
mkdir -p "$repo/.github/scripts" "$work/bin"
cp "$here/build-outside.sh" "$here/bump-own-requires.sh" "$repo/.github/scripts/"
module() { # module DIR PATH: a module that requires core and one third party
  mkdir -p "$repo/$1"
  printf 'module %s\n\nrequire (\n\t%s %s\n\texample.com/dep %s\n)\n\nreplace %s => ..\n' \
    "$2" "$self" "$old" "$old" "$self" >"$repo/$1/go.mod"
}
printf 'module %s\n' "$self" >"$repo/go.mod"
module mcp "$self/mcp"
module handlers/exec "$self/handlers/exec"
module apps/demo "$self/apps/demo"
module tools "$self/tools"
git -C "$repo" init -q
git -C "$repo" add -A
GIT_COMMITTER_DATE=2026-12-24T01:02:03-05:00 git -C "$repo" \
  -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false commit -qm one
rev="$(git -C "$repo" rev-parse HEAD)"
git -C "$repo" update-ref refs/remotes/origin/main "$rev"

# The stub logs each call. `go build` fails for a path that $BROKEN names.
cat >"$work/bin/go" <<'STUB'
#!/bin/sh
echo "$GOWORK $*" >>"$GO_LOG"
if [ "$1" = build ] && [ -n "$BROKEN" ]; then
  case "$*" in *"$BROKEN"*) echo "undefined: $BROKEN"; exit 1 ;; esac
fi
STUB
chmod +x "$work/bin/go"
export GO_LOG="$work/log" BROKEN="" GOWORK=""
run() { : >"$GO_LOG"; out="$(PATH="$work/bin:$PATH" "$repo/.github/scripts/$1" "${@:2}" 2>&1)"; }
fail() { printf 'FAIL: %s\n%s\n' "$1" "$out"; exit 1; }

run build-outside.sh || fail "every module builds, and the check is red"
got="$(sed -n 's/^off get //p' "$GO_LOG" | sort)"
want="$(printf '%s\n' "$self/...@$rev" "$self/handlers/exec/...@$rev" "$self/mcp/...@$rev" | sort)"
[ "$got" = "$want" ] || { out="$got"; fail "it did not install exactly the importable modules at $rev"; }

BROKEN="$self/mcp"
if run build-outside.sh; then fail "a module does not build, and the check is green"; fi
grep -qF "FAIL  $self/mcp" <<<"$out" || fail "the broken module is not named"
grep -qF "undefined: $self/mcp" <<<"$out" || fail "the build error is not shown"
grep -qF "ok    $self/handlers/exec" <<<"$out" || fail "one broken module stopped the others"
BROKEN=""

run bump-own-requires.sh || fail "the bump failed"
new="v0.0.0-20261224060203-${rev:0:12}"
for m in mcp handlers/exec apps/demo tools; do
  out="$(cat "$repo/$m/go.mod")"
  grep -qxF "	$self $new" <<<"$out" || fail "$m does not require $new"
  grep -qxF "	example.com/dep $old" <<<"$out" || fail "$m: a third-party version changed"
  grep -qxF "replace $self => .." <<<"$out" || fail "$m: the replace line changed"
done
grep -q ' work vendor$' "$GO_LOG" || fail "the bump did not vendor"

git -C "$repo" -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false commit -qam two
if run bump-own-requires.sh HEAD; then fail "it accepted a commit that is not on main"; fi
echo ok
