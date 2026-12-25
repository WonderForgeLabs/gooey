#!/bin/sh
# Loads the packs that publish.sh published, as a guest: with gooey, which
# sends no user's credentials, and an empty cache.
#
#   GOOEY_BIN=path/to/gooey hosts/packs/check-published.sh ghcr.io/wonderforgelabs/gooey-packs
#
# GOOEY_PACKS_DIR is as in publish.sh. For each pack, `gooey pull` by the
# tag of its bytes must give the digest in digests.txt. Then a page that names str and
# sets there must load, and so must each sample page that build.sh put
# beside the packs, with its packs' files replaced by the registry; each
# page starts with an empty cache. A page that names a server itself
# (download.gooey) loads as it is, and only when it names this one; a
# digest there that is not one of these packs is reported as behind, and
# then a page that does not load is a warning too, not a failure.
#
# Exits 0 when all of it holds, 3 when the registry gives guests no access
# (a package on ghcr.io starts private: an owner makes it public once, in
# its settings on GitHub), and 1 for anything else.
set -eu

fail() {
  printf 'check-published.sh: %s\n' "$1" >&2
  exit "${2:-1}"
}

[ $# -eq 1 ] || fail "usage: check-published.sh REGISTRY/NAME"
source="gooey://$1"
: "${GOOEY_BIN:?set GOOEY_BIN to the gooey binary}"
dir=${GOOEY_PACKS_DIR:-$(dirname "$0")/target}
digests=$dir/digests.txt
[ -s "$digests" ] || fail "$dir has no digests.txt (build.sh writes it)"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

while read -r digest file; do
  name=${file%.wasm}
  hex=${digest#sha256:}
  tag="$name-$(printf %.12s "$hex")"
  want="Source=\"$source\" Digest=\"$digest\""
  got=$(XDG_CACHE_HOME="$work/$name" "$GOOEY_BIN" pull "$source:$tag" 2>"$work/err") || {
    grep -q 'the server asks for credentials' "$work/err" &&
      fail "$source is not public: $(cat "$work/err")" 3
    fail "gooey pull $source:$tag failed: $(cat "$work/err")"
  }
  [ "$got" = "$want" ] || fail "gooey pull $source:$tag printed $got, want $want"
  printf 'pulled %s\n' "$got"
done <"$digests"

digest_of() { awk -v f="$1.wasm" '$2 == f { print $1 }' "$digests"; }
cat >"$work/page.gooey" <<EOF
<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:str="gooey.dev/packs/str"
       xmlns:sets="gooey.dev/packs/sets">
  <Gooey.Packages>
    <Package Id="gooey.dev/packs/str" Mode="wasm" Source="$source" Digest="$(digest_of str)"/>
    <Package Id="gooey.dev/packs/sets" Mode="wasm" Source="$source" Digest="$(digest_of sets)"/>
  </Gooey.Packages>
  <Text>{{str:Upper \`ok\`}} {{sets:Concat \`a\` \`b\`}}</Text>
</Gooey>
EOF
XDG_CACHE_HOME="$work/page" "$GOOEY_BIN" --check "$work/page.gooey" ||
  fail "a page that names $source did not load"
held=$(find "$work/page/gooey/packs" -type f | wc -l)
[ "$held" -eq 2 ] || fail "the page left $held files in its cache, want its 2 packs"

for page in "$dir"/*.gooey; do
  name=${page##*/}
  [ -e "$page" ] || fail "$dir has no sample page (build.sh writes them)"
  # Its digest is wrong on purpose. A registry finds bytes by their digest,
  # so it has none for this page, and there is nothing here to try.
  [ "$name" != tampered.gooey ] || continue
  sed "s|Source=\"[a-z]*\.wasm\"|Source=\"$source\"|" "$page" >"$work/$name"
  if ! grep -qF "Source=\"$source\"" "$work/$name"; then
    grep -qF 'Source="gooey://' "$work/$name" || fail "$name names no pack"
    printf 'left out %s: its packs are on another server\n' "$name"
    continue
  fi
  # What the page may reach is for who opens it to say, never the page.
  case $name in
    stocks.gooey) set -- --allow gooey.dev/packs/net=net:https://api.coingecko.com ;;
    folder.gooey) set -- --allow "gooey.dev/packs/fs=fs:$work" ;;
    *) set -- ;;
  esac
  # Only a page with a pin of its own can be behind. Its old pack may not
  # load under this gooey, which is no fault of the packs just published, so
  # that is a warning, and the pages after it are still tried.
  behind=
  for pin in $(sed -n 's/.*Digest="\(sha256:[0-9a-f]*\)".*/\1/p' "$work/$name"); do
    grep -q "^$pin " "$digests" && continue
    behind=yes
    printf '%s%s pins %s, which is behind: `gooey pull` prints the newest\n' \
      "${GITHUB_ACTIONS:+::warning::}" "$name" "$pin"
  done
  if XDG_CACHE_HOME="$work/of-$name" "$GOOEY_BIN" "$@" --check "$work/$name"; then
    printf 'loaded %s\n' "$name"
  elif [ -n "$behind" ]; then
    printf '%s%s does not load with the pack it pins: move its pin\n' \
      "${GITHUB_ACTIONS:+::warning::}" "$name"
  else
    fail "$name, with its packs from $source, did not load"
  fi
done
echo "check-published.sh: ok"
