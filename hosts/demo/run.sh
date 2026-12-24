#!/bin/sh
# Builds the WASM demo and opens it in this terminal. `run.sh sandbox`
# opens the page whose packs misbehave, and `run.sh reach` the one whose
# packs read a folder, fetch an address and run a command: what each may
# reach is the --allow arguments below.
set -eu
cd "$(dirname "$0")"
page=${1:-page}
out=${OUT:-target}
# The slow command below is split at spaces, as --allow says.
case "$page $out" in
  reach\ *\ *) echo "run.sh reach: OUT cannot hold a space" >&2; exit 2 ;;
esac
./build.sh
if [ "$page" = reach ]; then
  printf 'sleep 4\necho done, 4 seconds later\n' > "$out/slow.sh"
  set -- \
    --allow gooey.dev/packs/env=env:USER,USERNAME \
    --allow "gooey.dev/packs/fs=fs:$out" \
    --allow gooey.dev/packs/net=net:https://api.github.com \
    --allow gooey.dev/packs/exec=exec:who=whoami \
    --allow "gooey.dev/packs/exec=exec:slow=sh $out/slow.sh"
else
  set --
fi
exec "$out/gooey" "$@" "$out/$page.gooey"
