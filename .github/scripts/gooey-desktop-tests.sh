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
# 60 seconds; the variable is for trying the script, with a shorter limit.
limit="${GOOEY_TEST_TIMEOUT:-60}"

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

# Two seconds before a test's timeout, the stacks of its threads: a hung window
# test names its handler in the log. `timeout` runs the pipeline as the leader
# of its own process group, so the test binary is the group member whose
# command line holds "/window-". eu-stack (elfutils) attaches as a tracer,
# which the container allows through --cap-add=SYS_PTRACE.
dump_stacks() {
  local group="$1" pid args
  echo "::warning::a desktop test is near its ${limit} second timeout; thread stacks follow"
  while read -r pid args; do
    case "$args" in
      */window-*) echo "--- stacks of $pid ($args)"; eu-stack -p "$pid" || true ;;
    esac
  done < <(ps -e -o pid=,pgid=,args= | awk -v g="$group" '$2 == g { $2 = ""; print }')
}

# One test, in the background so that the stacks can be taken before `timeout`
# stops it (TERM at the limit, KILL 5 seconds later).
run_test() {
  local name="$1" pid waited=0
  timeout -k 5 "$limit" xvfb-run --auto-servernum --server-args="-screen 0 1280x1024x24" \
    dbus-run-session -- \
    cargo test --locked -p gooey-web --test window -- --ignored --exact "$name" </dev/null &
  pid=$!
  while kill -0 "$pid" 2>/dev/null; do
    waited=$((waited + 1))
    if [ "$waited" -eq $((limit - 2)) ]; then dump_stacks "$pid"; fi
    sleep 1
  done
  wait "$pid"
}

# The names come in on fd 3 and each test gets /dev/null as stdin: a command
# that reads stdin must not swallow the names still to run.
failed=0
while IFS= read -r name <&3; do
  echo "--- desktop test: $name"
  if ! run_test "$name"; then
    echo "::error::desktop test $name failed" >&2
    failed=1
  fi
done 3<<<"$names"
echo "Desktop tests run: $(wc -l <<<"$names")." | tee -a "$summary"
exit "$failed"
