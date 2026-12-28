#!/bin/sh
# Builds what the app shows in its own web view: the page
# (clients/web/gooey-react, android/) and gooey as WebAssembly (program/),
# into app/src/main/assets/web. Needs Go and Node 22.22 or 24.
set -eu
cd "$(dirname "$0")/../web/gooey-react"
[ -d node_modules ] || npm ci --ignore-scripts
node build.mjs android
