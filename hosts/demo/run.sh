#!/bin/sh
# Builds the WASM demo and opens it in this terminal. `run.sh sandbox`
# opens the page whose packs misbehave.
set -eu
cd "$(dirname "$0")"
page=${1:-page}
./build.sh
exec "${OUT:-target}/gooey" "${OUT:-target}/$page.gooey"
