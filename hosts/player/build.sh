#!/bin/sh
# Builds the player component, $OUT/player.wasm (OUT defaults to target,
# relative to this directory), from this module and the gooey:host world
# in ../wit.
#
# Needs Go 1.27.1 or later and componentize-go v0.5.4 on PATH. The WIT
# world uses no async features, so a standard Go toolchain is enough.
set -eu
cd "$(dirname "$0")"
out=${OUT:-target}

# Before anything is deleted: a missing tool fails here, by name, and
# leaves the committed bindings in place.
for t in go gofmt componentize-go; do
  command -v "$t" >/dev/null || {
    echo "build.sh: $t is not on PATH (see the comment at the top of this file)" >&2
    exit 1
  }
done

# The bindings are regenerated from ../wit on every build, so a change to
# the world reaches them. wit/exports/export_wasi_cli_run/run.go is the
# export's body, not generated, and stays. --pkg-name keeps go.mod's
# module path; without it componentize-go rewrites it to wit_component.
rm -rf wit/imports wit/exports/wit_exports
componentize-go --ignore-toml-files -d ../wit -w player bindings \
  --pkg-name github.com/WonderForgeLabs/gooey/hosts/player/wit -o wit

# Every generated file is WebAssembly-only. The tag keeps a native
# `go vet ./...` in this module off them; gofmt keeps the tree's gofmt
# check (ci.yml) clean, which wit-bindgen's output is not.
find wit/imports wit/exports/wit_exports -type f \( -name '*.go' -o -name '*.s' \) |
  while IFS= read -r f; do
    { printf '//go:build wasip1\n\n'; cat "$f"; } > "$f.tmp"
    mv "$f.tmp" "$f"
  done
gofmt -w wit

mkdir -p "$out"
componentize-go --ignore-toml-files -d ../wit -w player build -o "$out/player.wasm"
