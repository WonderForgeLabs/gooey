#!/bin/sh
# Builds the Web engine's page, dist/page.html: src/ compiled by the tsc
# that package.json pins (tsconfig.json: the page, no Node types), with
# src/main.ts's output inlined into one HTML file. gooey embeds that file;
# GOOEY_WEB_PAGE names it (its absolute path). The tests compile with
# tsconfig.test.json, which adds test/ and Node's types.
#
# Needs Node 24 and pnpm (package.json `packageManager` names the version).
set -eu
cd "$(dirname "$0")"

# The script goes inside <script> and is pinned by hash: an end tag or an
# HTML comment opener in it would end or change the element, and a carriage
# return would change the bytes the hash covers (tsconfig.json sets
# newLine lf). GOOEY_WEB_CHECK_JS names a file to check and nothing else.
check_script() {
  if grep -qi '</script' "$1"; then
    echo "build.sh: $1 contains '</script', which would end the inlined script" >&2
    return 1
  fi
  if grep -q '<!--' "$1"; then
    echo "build.sh: $1 contains '<!--', which would change the inlined script" >&2
    return 1
  fi
  if grep -q "$(printf '\r')" "$1"; then
    echo "build.sh: $1 contains a carriage return; the script's hash would not match" >&2
    return 1
  fi
}
if [ -n "${GOOEY_WEB_CHECK_JS:-}" ]; then
  check_script "$GOOEY_WEB_CHECK_JS"
  exit
fi

for t in node pnpm; do
  command -v "$t" >/dev/null || {
    echo "build.sh: $t is not on PATH (see the comment at the top of this file)" >&2
    exit 1
  }
done

pnpm install --frozen-lockfile --silent
rm -rf dist
pnpm exec tsc -p tsconfig.json

js=dist/js/main.js
# The page is one module: TypeScript 7 has no outFile, and only main.js
# is inlined below, so a second output file would be an import the page
# cannot load.
extra=$(find dist/js -type f ! -path "$js")
if [ -n "$extra" ]; then
  echo "build.sh: the page must be one module, src/main.ts; tsc also wrote:" >&2
  echo "$extra" >&2
  exit 1
fi
check_script "$js"

# The page reaches no network: gooey serves it from gooey://localhost/ (on
# Windows http://gooey.localhost/) with the same policy as a header, which
# is the guarantee (spec Surface 3). Both pin the one inline script by its
# sha256, so no other script and no inline event handler runs. The policy is
# the first element in <head>. Node's crypto hashes the script's exact bytes
# here; gooey's build.rs hashes them again for the header, and refuses a page
# whose copy differs.
#
# The inlined script is a classic script, not a module: the host calls
# window.gooey after PageLoadEvent::Finished (spec Surface 3), and WebKitGTK
# can report that before an inline module has run (measured 2026-12-22 in
# Docker, WebKitGTK 2.50.6: with <script type="module"> the picker's one
# call found no window.gooey and the page stayed on "Loading…"; as a classic
# script the picker showed). A classic script runs as the parser reaches it.
# main.js stays a module for the tests, so its `export`s are dropped here,
# and the body runs in strict mode inside a function, as a module would.
node - "$js" > dist/page.html <<'EOF_NODE'
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
const module = readFileSync(process.argv[2], "utf8");
const body = module.replace(/^export (?=(?:async )?function |const |let |class )/gm, "");
if (/^\s*(?:import|export)\b/m.test(body)) {
  process.stderr.write("build.sh: main.js has an import or export the page cannot inline as a classic script\n");
  process.exit(1);
}
const js = `"use strict";\n(() => {\n${body}\n})();\n`;
const hash = createHash("sha256").update(js, "utf8").digest("base64");
const policy = `default-src 'none'; script-src 'sha256-${hash}'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; frame-src 'none'; form-action 'none'; base-uri 'none'`;
process.stdout.write(`<!doctype html>
<html lang="en">
<head>
<meta http-equiv="Content-Security-Policy" content="${policy}">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>gooey</title>
</head>
<body>
<script>${js}</script>
</body>
</html>
`);
EOF_NODE
