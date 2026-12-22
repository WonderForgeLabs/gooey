#!/usr/bin/env bash
# gooey-linux-gui.sh IMAGE: inside the image gooey-linux-image.sh builds, checks
# the whole hosts/rust workspace with the Web engine (fmt, clippy, tests) and
# builds the Linux desktop gooey. Run from the repository root. GOOEY_PLAYER_WASM
# and GOOEY_WEB_PAGE name the files gooey embeds (absolute paths, as for a
# cargo build); the build lands in hosts/rust/target/, which the mounted
# checkout keeps. The container runs as the caller, so the checkout stays
# deletable by the runner. --shm-size=1g: WebKitGTK needs more than Docker's
# 64 MB default (the window tests). The host's passwd and group are mounted
# because dbus-run-session refuses a uid the container does not know. Its Cargo home (the registry) is outside the
# checkout (the root module's tests read every .md file under it).
set -euo pipefail

image="${1:?usage: gooey-linux-gui.sh IMAGE}"
: "${GOOEY_PLAYER_WASM:?}" "${GOOEY_WEB_PAGE:?}"

work="$(pwd)"
player_dir="$(dirname "$GOOEY_PLAYER_WASM")"
page_dir="$(dirname "$GOOEY_WEB_PAGE")"
# GOOEY_CARGO_HOME, when set, is Cargo's home (registry) kept between runs.
cargo_home="${GOOEY_CARGO_HOME:-$(mktemp -d)}"
mkdir -p "$cargo_home"
if [ -z "${GOOEY_CARGO_HOME:-}" ]; then trap 'rm -rf "$cargo_home"' EXIT; fi

docker run --rm \
  --user "$(id -u):$(id -g)" \
  --shm-size=1g \
  --volume /etc/passwd:/etc/passwd:ro \
  --volume /etc/group:/etc/group:ro \
  --volume "$work:/work" \
  --volume "$player_dir:/inputs/player:ro" \
  --volume "$page_dir:/inputs/page:ro" \
  --volume "$cargo_home:/ci-cargo" \
  --workdir /work/hosts/rust \
  --env HOME=/tmp \
  --env CARGO_HOME=/ci-cargo \
  --env CI=true \
  --env "GOOEY_PLAYER_WASM=/inputs/player/$(basename "$GOOEY_PLAYER_WASM")" \
  --env "GOOEY_WEB_PAGE=/inputs/page/$(basename "$GOOEY_WEB_PAGE")" \
  "$image" bash -euxo pipefail -c '
    pkg-config --modversion webkit2gtk-4.1
    cargo fmt --all --check
    cargo clippy --workspace --all-targets --locked -- -D warnings
    cargo test --workspace --locked
    /work/.github/scripts/gooey-desktop-tests.sh
    cargo build --release --locked -p gooey
    # Dynamic by design: the Web engine links WebKitGTK and GTK, so every
    # library the binary names must be in the image.
    ldd target/release/gooey | tee /tmp/ldd.txt
    if grep -q "not found" /tmp/ldd.txt; then exit 1; fi
  '
