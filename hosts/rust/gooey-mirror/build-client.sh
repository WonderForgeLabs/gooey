#!/usr/bin/env bash
# Builds the mirror client component that gooey-mirror embeds, and prints
# the env line the Rust build needs. Needs Go 1.27 and componentize-go.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${OUT:-$here/target}
mkdir -p "$out"
cd "$here/../../../cmd/mirrorconsole"
# A library-style component that exports wasi:cli/run: Go's runtime starts
# before the host calls run, and Gooey's loop runs inside the call.
GOWORK=off componentize-go --ignore-toml-files -d "$here/../../mirror/wit" -w console-client build -o "$out/client.wasm"
echo "GOOEY_MIRROR_WASM=$out/client.wasm"
