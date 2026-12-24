#!/bin/sh
# Tests the default grant policy (grants.rego) and compiles it to
# grants.wasm, which is committed: gooey-host embeds it, and building
# gooey needs no OPA. CI's `rust` job runs this and fails when the
# committed file is not what it writes.
#
# Needs opa v1.23.3 on PATH; another version can write other bytes.
set -eu
cd "$(dirname "$0")"
want=1.23.3
got=$(opa version | sed -n 's/^Version: //p')
if [ "$got" != "$want" ]; then
  echo "build.sh: opa is ${got:-not on PATH}, want $want" >&2
  exit 1
fi
opa fmt --fail -d grants.rego grants_test.rego
opa test grants.rego grants_test.rego
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
opa build -t wasm -e gooey/packs/allow -o "$tmp/bundle.tar.gz" grants.rego
tar -xzf "$tmp/bundle.tar.gz" -C "$tmp" /policy.wasm 2>/dev/null
cat "$tmp/policy.wasm" > grants.wasm
