#!/usr/bin/env bash
# gooey-desktop-tests.sh: runs the gooey-web window tests, which open a real
# window and are `#[ignore = "needs a display"]` (spec Surface 7, "The desktop
# tests"). Run inside the gooey-linux image (Xvfb, xauth and dbus), from
# hosts/rust, in a container started with --shm-size=1g. Each test runs in its
# own process, because GTK belongs to one thread, under xvfb-run and
# dbus-run-session, each with a 60 second timeout.
#
# With no `window` test target the script passes and says so in the job's
# summary (the window tests arrive with the window). Once the target exists, a
# listing with no test in it fails: a window.rs whose tests were all removed or
# un-ignored must not pass.
set -euo pipefail

cd "${GOOEY_RUST_DIR:-/work/hosts/rust}"
summary="${GITHUB_STEP_SUMMARY:-/dev/null}"

if ! cargo metadata --locked --format-version 1 --no-deps |
  grep -q '"kind":\["test"\][^}]*"name":"window"'; then
  echo "No \`window\` test target in gooey-web yet: the desktop tests did not run." | tee -a "$summary"
  exit 0
fi

# "name: test" lines on stdout; cargo's own messages go to stderr.
if ! listing="$(cargo test --locked -p gooey-web --test window -- --list --ignored)"; then
  echo "::error::listing gooey-web's window tests failed (see the compiler output above)" >&2
  exit 1
fi
names="$(sed -n 's/: test$//p' <<<"$listing")"
if [ -z "$names" ]; then
  echo "::error::no ignored test listed in gooey-web's tests/window.rs; the desktop tests did not run" >&2
  exit 1
fi

# The names come in on fd 3 and each test gets /dev/null as stdin: a command
# that reads stdin must not swallow the names still to run.
failed=0
while IFS= read -r name <&3; do
  echo "--- desktop test: $name"
  if ! timeout -k 5 60 xvfb-run --auto-servernum --server-args="-screen 0 1280x1024x24" \
    dbus-run-session -- \
    cargo test --locked -p gooey-web --test window -- --ignored --exact "$name" </dev/null; then
    echo "::error::desktop test $name failed" >&2
    failed=1
  fi
done 3<<<"$names"
echo "Desktop tests run: $(wc -l <<<"$names")." | tee -a "$summary"
exit "$failed"
