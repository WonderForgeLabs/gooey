#!/bin/sh
# Publishes str.wasm with oras into an OCI layout, serves the layout with
# gooey-registry, then pulls and checks the pack with the gooey binary
# (docs/specs/2026-12-22-gooey-pack-registry.md). Run from the repo root with
# GOOEY_PACKS_DIR (str.wasm, digests.txt), GOOEY_BIN (the gooey binary) and
# oras on PATH. A failure prints what it expected and what it got.
set -eu

: "${GOOEY_PACKS_DIR:?set GOOEY_PACKS_DIR to the built packs directory}"
: "${GOOEY_BIN:?set GOOEY_BIN to the gooey binary}"

fail() {
  printf 'cross-check: FAIL: %s\n' "$1" >&2
  shift
  for line in "$@"; do
    printf '  %s\n' "$line" >&2
  done
  exit 1
}

repo=$(pwd)
case "$GOOEY_BIN" in /*) ;; *) GOOEY_BIN="$repo/$GOOEY_BIN" ;; esac
case "$GOOEY_PACKS_DIR" in /*) ;; *) GOOEY_PACKS_DIR="$repo/$GOOEY_PACKS_DIR" ;; esac
[ -x "$GOOEY_BIN" ] || fail "GOOEY_BIN is not an executable file" "got: $GOOEY_BIN"
command -v oras >/dev/null || fail "oras is not on PATH"

work=$(mktemp -d)
server_pid=
cleanup() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

digest=$(awk '$2 == "str.wasm" { print $1 }' "$GOOEY_PACKS_DIR/digests.txt")
case "$digest" in
  sha256:*) ;;
  *) fail "digests.txt has no sha256 line for str.wasm" "got: $digest" ;;
esac
actual="sha256:$(sha256sum "$GOOEY_PACKS_DIR/str.wasm" | cut -d' ' -f1)" || fail "cannot hash str.wasm"
[ "$actual" = "$digest" ] || fail "digests.txt does not match str.wasm" "expected: $actual" "got: $digest"

# 1. Publish.
(cd "$GOOEY_PACKS_DIR" &&
  oras push --oci-layout "$work/root/gooey/str:v1" \
    str.wasm:application/vnd.gooey.pack.v1+wasm) ||
  fail "oras push failed"

# 2. Serve.
mkdir -p "$work/bin"
go build -o "$work/bin/" ./hosts/registry/cmd/gooey-registry ||
  fail "go build of hosts/registry/cmd/gooey-registry failed"
"$work/bin/gooey-registry" -addr 127.0.0.1:0 "$work/root" 2>"$work/server.err" &
server_pid=$!
port=
tries=0
while [ "$tries" -lt 100 ]; do
  port=$(sed -n 's|^gooey-registry: serving .* on http://127\.0\.0\.1:\([0-9][0-9]*\)/v2/$|\1|p' "$work/server.err" | head -n 1)
  [ -n "$port" ] && break
  kill -0 "$server_pid" 2>/dev/null || break
  tries=$((tries + 1))
  sleep 0.1
done
[ -n "$port" ] || fail "gooey-registry printed no listening line within 10 s" \
  "expected: gooey-registry: serving <root> on http://127.0.0.1:<port>/v2/" \
  "got: $(cat "$work/server.err")"

source="gooey://127.0.0.1:$port/gooey/str"

# 3. Pull.
want="Source=\"$source\" Digest=\"$digest\""
got=$(XDG_CACHE_HOME="$work/c1" "$GOOEY_BIN" pull "$source:v1") ||
  fail "gooey pull exited non-zero" "got: $got"
[ "$got" = "$want" ] || fail "gooey pull printed the wrong line" "expected: $want" "got: $got"

# 4. Check, online, with a cold cache.
cat >"$work/page.gooey" <<PAGE
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:str="gooey.dev/packs/str">
  <Gooey.Packages>
    <Package Id="gooey.dev/packs/str" Mode="wasm"
             Source="$source" Digest="$digest"/>
  </Gooey.Packages>
  <Text>{{str:Upper \`ok\`}}</Text>
</Gooey>
PAGE
XDG_CACHE_HOME="$work/c2" "$GOOEY_BIN" --check "$work/page.gooey" ||
  fail "gooey --check of the page failed against the server" "expected: exit 0"

# 5. Check, offline, from the cache the last step filled.
kill "$server_pid" || fail "gooey-registry was not running at step 5"
wait "$server_pid" 2>/dev/null || true
server_pid=
XDG_CACHE_HOME="$work/c2" "$GOOEY_BIN" --offline --check "$work/page.gooey" ||
  fail "gooey --offline --check failed with a warm cache and no server" "expected: exit 0"

# 6. Check, offline, with an empty cache.
status=0
XDG_CACHE_HOME="$work/c3" "$GOOEY_BIN" --offline --check "$work/page.gooey" 2>"$work/c3.err" || status=$?
[ "$status" -eq 1 ] || fail "gooey --offline --check with an empty cache exited wrong" \
  "expected: exit 1" "got: exit $status"
grep -q 'is not in the pack cache, and gooey is offline' "$work/c3.err" ||
  fail "the offline error did not name the empty cache" \
    "expected stderr to contain: is not in the pack cache, and gooey is offline" \
    "got: $(cat "$work/c3.err")"

echo "cross-check: ok"
