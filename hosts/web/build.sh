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
# The script goes inside <script>; an end tag in it would end the script.
if grep -qi '</script' "$js"; then
  echo "build.sh: $js contains '</script', which would end the inlined script" >&2
  exit 1
fi

# The page reaches no network: gooey serves it from gooey://localhost/ (on
# Windows http://gooey.localhost/) with the same policy as a header, which
# is the guarantee (spec Surface 3). This meta copy pins the one inline
# script by its sha256, so no other script runs. The policy is the first
# element in <head>. Node's crypto hashes the script's exact bytes.
node - "$js" > dist/page.html <<'EOF_NODE'
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
const js = readFileSync(process.argv[2], "utf8");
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
<script type="module">${js}</script>
</body>
</html>
`);
EOF_NODE
