#!/bin/sh
# Publishes the packs that build.sh built to an OCI registry, with oras.
#
#   hosts/packs/publish.sh ghcr.io/wonderforgelabs/gooey-packs
#
# GOOEY_PACKS_DIR (default: target, beside this file) holds the packs and
# digests.txt; every pack that digests.txt lists is published, so the
# tests' fixture is not. All of them go to the one repository named: a
# page asks for a pack by its digest, and one package on ghcr.io is one
# place to make public. Each pack gets two tags:
#
#   str                 the newest str
#   str-fe4ac9b7497f    these bytes, by the first 12 hex digits of their
#                       sha256; it never moves, so a page that pins an
#                       older digest keeps loading
#
# A pack whose second tag exists is not pushed again; only `str` moves.
#
# ORAS_FLAGS is passed to every oras command (--plain-http for a registry
# on this machine). Log in first (`oras login`); this script does not.
set -eu

fail() {
  printf 'publish.sh: %s\n' "$1" >&2
  exit 1
}

[ $# -eq 1 ] || fail "usage: publish.sh REGISTRY/NAME"
repository=$1
dir=${GOOEY_PACKS_DIR:-$(dirname "$0")/target}
cd "$dir" || fail "no directory of built packs at $dir (build.sh writes it)"
command -v oras >/dev/null || fail "oras is not on PATH"
[ -s digests.txt ] || fail "$dir has no digests.txt (build.sh writes it)"
sha256sum --quiet -c - <<EOF || fail "digests.txt does not match the packs beside it"
$(sed 's/^sha256://' digests.txt)
EOF

while read -r digest file; do
  name=${file%.wasm}
  hex=${digest#sha256:}
  pinned="$name-$(printf %.12s "$hex")"
  # shellcheck disable=SC2086 # ORAS_FLAGS is a list of flags
  if oras manifest fetch ${ORAS_FLAGS:-} --descriptor "$repository:$pinned" >/dev/null 2>&1; then
    oras tag ${ORAS_FLAGS:-} "$repository:$pinned" "$name"
    printf 'publish.sh: %s was published already\n' "$pinned"
  else
    oras push ${ORAS_FLAGS:-} "$repository:$pinned,$name" \
      --annotation "org.opencontainers.image.source=https://github.com/WonderForgeLabs/gooey" \
      --annotation "org.opencontainers.image.title=gooey pack $name" \
      "$file:application/vnd.gooey.pack.v1+wasm"
  fi
done <digests.txt
