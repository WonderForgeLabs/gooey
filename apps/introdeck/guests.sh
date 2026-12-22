#!/bin/sh
# Build every guest the deck runs, DERIVED from NARRATION.md.
#
# Several beats host a real program, each in its own module, and run it
# with `go run` (`cd ../scene && go run .`, `go run ../introtarget`). The
# workspace resolves that across the module boundary, so nothing has to be
# prebuilt. But a guest that does not build opens as a red island in the
# middle of a take, and a cold cache compiles on stage. This builds each
# guest first, so a broken one fails here and every package is compiled.
#
# The list is not written here. A guest is a bare `../name` token in a
# `Cmd=` attribute whose directory under apps/ holds a go.mod — "a sibling
# module the deck runs", read off the deck's own content. Add a beat that
# hosts a new app and this builds it unasked.
#
# The go.mod check is the filter that excludes `../intro` in
# `./watchgo.sh ../intro main.go intro`: apps/intro is in the ROOT module,
# and watchgo.sh builds it itself on every change — the point of beat 3.2.
# The vim command's `../intro/main.go` never matches: the name class has
# no `/`.
#
# Nothing is written into the tree: each build goes to /dev/null, which
# still fills the build cache of compiled packages that `go run` reads.
# It does not fill `go run`'s cache of linked executables (Go 1.24+), so
# the first `go run` of each guest still links, but compiles nothing.
# Measured with go1.26: `go run -x` after this build invokes the linker
# once, and a second `go run` does not.
#
# TestGuestScriptBuildsEveryGuestTheDeckRuns pins this script's answer
# against an independent walk of NARRATION.md, so the two cannot drift.
set -eu

cd "$(dirname "$0")"

guests=$(
	sed -n 's/.*Cmd="\([^"]*\)".*/\1/p' NARRATION.md |
		tr ' ' '\n' |
		sed -n 's|^\.\./\([A-Za-z0-9_-]*\)$|\1|p' |
		sort -u
)

if [ -z "$guests" ]; then
	echo "no guests found in NARRATION.md — the Cmd= scan is broken, not the deck" >&2
	exit 1
fi

status=0
for g in $guests; do
	if [ ! -f "../$g/go.mod" ]; then
		# Not a module: ../intro, which watchgo.sh builds itself. Said
		# out loud rather than silently dropped.
		echo "  --  $g is not a sibling module; nothing to build"
		continue
	fi
	printf '  ..  %s\n' "$g"
	if ! out=$(cd "../$g" && go build -o /dev/null . 2>&1); then
		printf '  XX  %s\n%s\n' "$g" "$out" >&2
		status=1
		continue
	fi
	printf '  ok  %s\n' "$g"
done

exit "$status"
