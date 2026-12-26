#!/usr/bin/env bash
# gooey-linux-gui.sh IMAGE: inside the image gooey-linux-image.sh builds, checks
# the whole hosts/rust workspace with the Web engine (fmt, clippy, tests) and
# builds the Linux desktop gooey. Run from the repository root. GOOEY_PLAYER_WASM
# and GOOEY_WEB_PAGE name the files gooey embeds, and GOOEY_PACKS_DIR and
# GOOEY_FUNCTIONS_DIR the built
# packs the tests run (absolute paths, as for a cargo build); the build lands in hosts/rust/target/, which the mounted
# checkout keeps. The container runs as the caller, so the checkout stays
# deletable by the runner. --shm-size=1g: WebKitGTK needs more than Docker's
# 64 MB default (the window tests). dbus-run-session refuses a uid the
# container does not know, so the image's passwd and group, plus one line for
# the caller, are written to a temporary folder and mounted read-only: not the
# host's /etc files, which a remote Docker daemon would not share with the
# runner. The container's Cargo home (the registry) is outside the checkout
# (the root module's tests read every .md file under it).
set -euo pipefail

image="${1:?usage: gooey-linux-gui.sh IMAGE}"
: "${GOOEY_PLAYER_WASM:?}" "${GOOEY_WEB_PAGE:?}" "${GOOEY_PACKS_DIR:?}" "${GOOEY_FUNCTIONS_DIR:?}"

work="$(pwd)"
player_dir="$(dirname "$GOOEY_PLAYER_WASM")"
page_dir="$(dirname "$GOOEY_WEB_PAGE")"
# GOOEY_CARGO_HOME, when set, is Cargo's home (registry) kept between runs.
cargo_home="${GOOEY_CARGO_HOME:-$(mktemp -d)}"
mkdir -p "$cargo_home"
etc_dir="$(mktemp -d)"
cleanup() {
  rm -rf "$etc_dir"
  if [ -z "${GOOEY_CARGO_HOME:-}" ]; then rm -rf "$cargo_home"; fi
}
trap cleanup EXIT
docker run --rm "$image" cat /etc/passwd > "$etc_dir/passwd"
echo "runner:x:$(id -u):$(id -g)::/tmp:/bin/bash" >> "$etc_dir/passwd"
docker run --rm "$image" cat /etc/group > "$etc_dir/group"
echo "runner:x:$(id -g):" >> "$etc_dir/group"

# The job summary file, so the desktop tests' note reaches it from the container.
summary_args=()
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  summary_args=(--volume "$GITHUB_STEP_SUMMARY:/gh-summary" --env GITHUB_STEP_SUMMARY=/gh-summary)
fi

docker run --rm \
  ${summary_args[@]+"${summary_args[@]}"} \
  --user "$(id -u):$(id -g)" \
  --shm-size=1g \
  --cap-add=SYS_PTRACE \
  --volume "$etc_dir/passwd:/etc/passwd:ro" \
  --volume "$etc_dir/group:/etc/group:ro" \
  --volume "$work:/work" \
  --volume "$player_dir:/inputs/player:ro" \
  --volume "$page_dir:/inputs/page:ro" \
  --volume "$GOOEY_PACKS_DIR:/inputs/packs:ro" \
  --volume "$GOOEY_FUNCTIONS_DIR:/inputs/functions:ro" \
  --volume "$cargo_home:/ci-cargo" \
  --workdir /work/hosts/rust \
  --env HOME=/tmp \
  --env CARGO_HOME=/ci-cargo \
  --env CI=true \
  --env "GOOEY_PLAYER_WASM=/inputs/player/$(basename "$GOOEY_PLAYER_WASM")" \
  --env "GOOEY_WEB_PAGE=/inputs/page/$(basename "$GOOEY_WEB_PAGE")" \
  --env GOOEY_PACKS_DIR=/inputs/packs \
  --env GOOEY_FUNCTIONS_DIR=/inputs/functions \
  "$image" bash -euxo pipefail -c '
    pkg-config --modversion webkit2gtk-4.1
    cargo fmt --all --check
    cargo clippy --workspace --all-targets --locked -- -D warnings
    cargo test --workspace --locked
    /work/.github/scripts/gooey-desktop-tests.sh
    cargo build --release --locked -p gooey
    time target/release/gooey --check ../player/samples/hello.gooey
    # Dynamic by design: the Web engine links WebKitGTK and GTK, so every
    # library the binary names must be in the image, and WebKitGTK must be
    # one of them (a gooey built without the window would not name it).
    ldd target/release/gooey | tee /tmp/ldd.txt
    if grep -q "not found" /tmp/ldd.txt; then exit 1; fi
    if ! grep -q "libwebkit2gtk-4\.1\.so" /tmp/ldd.txt; then
      echo "::error::the Linux desktop gooey does not link libwebkit2gtk-4.1" >&2
      exit 1
    fi
  '
