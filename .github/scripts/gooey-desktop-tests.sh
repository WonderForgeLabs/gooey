#!/usr/bin/env bash
# gooey-desktop-tests.sh: runs the gooey-web window tests, which open a real
# window and are `#[ignore = "needs a display"]` (spec Surface 7, "The desktop
# tests"). Run inside the gooey-linux image (Xvfb, xauth and dbus), from
# hosts/rust, in a container started with --shm-size=1g. Each test runs in its
# own process, because GTK belongs to one thread, under xvfb-run and
# dbus-run-session, each with a 60 second timeout. It fails when no test is
# listed: a window.rs whose tests were all removed or un-ignored must not pass.
set -euo pipefail

cd "${GOOEY_RUST_DIR:-/work/hosts/rust}"

# "name: test" lines on stdout; cargo's own messages go to stderr.
names="$(cargo test --locked -p gooey-web --test window -- --list --ignored | sed -n 's/: test$//p')"
if [ -z "$names" ]; then
  echo "::error::no ignored test listed in gooey-web's tests/window.rs; the desktop tests did not run" >&2
  exit 1
fi

failed=0
while IFS= read -r name; do
  echo "--- desktop test: $name"
  if ! timeout 60 xvfb-run --auto-servernum --server-args="-screen 0 1280x1024x24" \
    dbus-run-session -- \
    cargo test --locked -p gooey-web --test window -- --ignored --exact "$name"; then
    echo "::error::desktop test $name failed" >&2
    failed=1
  fi
done <<<"$names"
exit "$failed"
