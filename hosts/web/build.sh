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

# The page reaches no network: it loads from gooey://app/ and this policy
# refuses every fetch but its own inline script and style.
{
  cat <<'EOF'
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>gooey</title>
</head>
<body>
<script type="module">
EOF
  cat "$js"
  cat <<'EOF'
</script>
</body>
</html>
EOF
} > dist/page.html
