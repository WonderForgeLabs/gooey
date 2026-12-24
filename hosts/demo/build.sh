#!/bin/sh
# Builds the WASM demo into $OUT (default target/, beside this script):
# the player and the packs as WASM components, the gooey host with that
# player embedded, and the demo pages with the packs' digests filled
# in. See README.md.
#
# Needs what ../player/build.sh and ../packs/build.sh need, and cargo.
set -eu
cd "$(dirname "$0")"
out=${OUT:-target}
mkdir -p "$out"
out=$(cd "$out" && pwd)

OUT="$out" ../player/build.sh
OUT="$out" ../packs/build.sh
export GOOEY_PLAYER_WASM="$out/player.wasm"
# Without the window, which the demo does not open: it needs the Web
# engine's page and the system's web view.
(cd ../rust && cargo build --release --locked --no-default-features -p gooey --target-dir "$out/cargo")
cp "$out/cargo/release/gooey" "$out/gooey"

python3 - "$out" page.gooey sandbox.gooey reach.gooey <<'PY'
import hashlib, pathlib, sys

out = pathlib.Path(sys.argv[1])
for page in sys.argv[2:]:
    text = pathlib.Path(page).read_text(encoding="utf-8")
    for pack in ("str", "sets", "env", "fs", "net", "exec", "fixture"):
        digest = hashlib.sha256((out / f"{pack}.wasm").read_bytes()).hexdigest()
        text = text.replace(f"@{pack.upper()}@", f"sha256:{digest}")
    text = text.replace("@URL@", "https://api.github.com/zen")
    (out / page).write_text(text, encoding="utf-8")
PY
echo "built: $out/gooey $out/page.gooey"
