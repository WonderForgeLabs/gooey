#!/bin/sh
# Builds the WASM packs, $OUT/*.wasm (the names are `packs` below),
# $OUT/digests.txt, and the sample pages that use the packs, $OUT/*.gooey
# (OUT defaults to target, relative to this directory), from this module
# and the world gooey:host/capable-pack in ../wit: gooey:pack's contract
# and every capability a pack can import, of which a component carries
# only those its code uses
# (docs/specs/2026-12-21-gooey-packs-wasm.md §8.3). digests.txt lists the
# packs a document declares; the fixture is the tests' pack, and they
# compute its digest. A sample page is ../player/samples/modules/*.gooey or
# ../player/samples/stocks.gooey with each Digest="@name@" filled in, so
# `gooey $OUT/budget.gooey` opens.
#
# Needs Go 1.27.1 or later and componentize-go v0.5.4 on PATH, as
# ../player/build.sh does.
set -eu
cd "$(dirname "$0")"
out=${OUT:-target}
world=gooey:host/capable-pack@0.1.0
declared="str sets env fs net exec math chart dates cipher stocks"
packs="$declared fixture"

# Before anything is deleted: a missing tool fails here, by name, and
# leaves the committed bindings in place.
for t in go gofmt componentize-go; do
  command -v "$t" >/dev/null || {
    echo "build.sh: $t is not on PATH (see the comment at the top of this file)" >&2
    exit 1
  }
done
# sha256sum on Linux; macOS has only shasum.
if command -v sha256sum >/dev/null; then
  sha256() { sha256sum "$1"; }
elif command -v shasum >/dev/null; then
  sha256() { shasum -a 256 "$1"; }
else
  echo "build.sh: neither sha256sum nor shasum is on PATH" >&2
  exit 1
fi

# The bindings are regenerated from ../wit on every build, so a change to
# the world reaches them. wit/exports/export_gooey_pack_functions/functions.go
# is the export's body, not generated, and stays. --pkg-name keeps
# go.mod's module path; without it componentize-go rewrites it to
# wit_component.
rm -rf wit/imports wit/exports/wit_exports
componentize-go --ignore-toml-files -d ../wit -w "$world" bindings \
  --pkg-name github.com/WonderForgeLabs/gooey/hosts/packs/wit -o wit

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
out=$(cd "$out" && pwd)
# -trimpath keeps absolute module-cache and toolchain paths out of the
# component (spec §2), so its digest does not depend on where they are.
GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath -buildvcs=false"
export GOFLAGS
build='cd "$3" && componentize-go --ignore-toml-files -d ../../wit -w "$2" build -o "$1/$3.wasm"'
# The first pack alone, which compiles what they all share into Go's build
# cache, then the others four at a time.
first=${packs%% *}
sh -c "$build" sh "$out" "$world" "$first"
printf '%s\n' ${packs#* } | xargs -P 4 -n 1 sh -c "$build" sh "$out" "$world"

: > "$out/digests.txt"
fill=
for p in $declared; do
  digest=sha256:$(cd "$out" && sha256 "$p.wasm" | cut -d' ' -f1)
  printf '%s  %s\n' "$digest" "$p.wasm" >> "$out/digests.txt"
  fill="$fill;s/Digest=\"@$p@\"/Digest=\"$digest\"/"
done
for page in ../player/samples/modules/*.gooey ../player/samples/stocks.gooey; do
  sed "${fill#;}" "$page" > "$out/${page##*/}"
done
if grep -n 'Digest="@' "$out"/*.gooey; then
  echo "build.sh: the pages above name a pack this script does not build" >&2
  exit 1
fi
