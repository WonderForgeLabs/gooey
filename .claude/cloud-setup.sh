#!/usr/bin/env bash
# cloud-setup.sh: makes a fresh Claude Code cloud session able to run the
# Verify section of CLAUDE.md. .claude/settings.json runs it when a session
# starts or resumes; a thread of a Claude project runs no hooks from a repo, so
# there CLAUDE.md says to run it by hand.
#
# It does nothing unless CLAUDE_CODE_REMOTE is `true`, which only a cloud
# session sets. Your own machine is never touched.
#
# What it installs is read from the files that pin it, never written here:
# .github/workflows/ci.yml (componentize-go, OPA and oras, each with its
# sha256, and Node's major version), hosts/rust/rust-toolchain.toml,
# hosts/rust/Cargo.lock and go.work.
#
# It is safe to run again: each step first checks whether its work is done. It
# always exits 0, because only then does Claude Code show a hook's output to
# Claude: a step that failed is named in that output, and the session starts.
#
#   cloud-setup.sh          set the session up
#   cloud-setup.sh --pins   print what ci.yml pins (name, sha256, URL) and stop
set -uo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd) || exit 0
ci=$root/.github/workflows/ci.yml

# The one value that ci.yml's lines give for an extended regex with one group.
# Two different values, or none, is a failure: never a guess.
pinned() {
  local found
  found=$(sed -nE "s#^.*$1.*\$#\\1#p" "$ci" | sort -u)
  [ -n "$found" ] && [ "$(wc -l <<<"$found")" -eq 1 ] && printf '%s' "$found"
}

pins() {
  local sha url version rc=0
  sha=$(pinned 'COMPONENTIZE_GO_SHA256: ([0-9a-f]{64})') &&
    url=$(pinned '(https://github\.com/bytecodealliance/componentize-go/releases/download/[^" ]+-linux-amd64\.tar\.gz)') &&
    echo "componentize-go $sha $url" || rc=1
  sha=$(pinned 'OPA_SHA256: ([0-9a-f]{64})') &&
    version=$(pinned 'OPA_VERSION: ([0-9.]+)') &&
    url=$(pinned '(https://github\.com/open-policy-agent/opa/releases/download/[^" ]+)') &&
    echo "opa $sha ${url//'${OPA_VERSION}'/$version}" || rc=1
  sha=$(pinned 'ORAS_SHA256: ([0-9a-f]{64})') &&
    url=$(pinned '(https://github\.com/oras-project/oras/releases/download/[^" ]+_linux_amd64\.tar\.gz)') &&
    echo "oras $sha $url" || rc=1
  return "$rc"
}

if [ "${1:-}" = --pins ]; then pins; exit; fi
[ "${CLAUDE_CODE_REMOTE:-}" = true ] || exit 0

cd "$root" || exit 0
tools=$HOME/.local/share/gooey-tools
bin=$HOME/.local/bin
tmp=$(mktemp -d) || { echo "gooey cloud setup: mktemp failed, nothing was installed"; exit 0; }
trap 'rm -rf "$tmp"' EXIT

# settings.json gives the hook 600 seconds, and a hook that runs over loses its
# output. So every download stops in time for the summary below to be read.
limit=${GOOEY_CLOUD_SETUP_LIMIT:-500}
in_time() {
  local left=$((limit - SECONDS))
  timeout -k 5 "$((left > 0 ? left : 1))" "$@"
}

# fetch_tool <name> <sha256> <url>: the binary goes to a directory named by the
# checksum, so a new pin installs beside the old one and the link moves to it.
fetch_tool() {
  local name=$1 sha=$2 url=$3 dir=$tools/$1-$2 work=$tmp/$1
  if [ ! -x "$dir/$name" ]; then
    mkdir -p "$work" "$dir" || return 1
    in_time curl -fsSL --retry 3 --retry-all-errors --connect-timeout 20 -o "$work/download" "$url" || return 1
    echo "$sha  $work/download" | sha256sum -c - || return 1
    case "$url" in
      *.tar.gz) tar -xzf "$work/download" -C "$work" "$name" || return 1 ;;
      *) mv "$work/download" "$work/$name" || return 1 ;;
    esac
    # Renamed into place inside $dir, so a run that is cut off leaves no half file.
    cp "$work/$name" "$dir/.$name.$$" && chmod 755 "$dir/.$name.$$" &&
      mv "$dir/.$name.$$" "$dir/$name" || return 1
  fi
  mkdir -p "$bin" && ln -sfn "$dir/$name" "$bin/$name"
}

# The root suite reads git history (CLAUDE.md, Verify) and some tests read
# LFS files. A cloud clone can be shallow, and holds LFS pointers.
git_history() {
  if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
    in_time git fetch --quiet --unshallow origin || return 1
  fi
  git rev-parse --verify --quiet refs/remotes/origin/main >/dev/null ||
    in_time git fetch --quiet origin main:refs/remotes/origin/main
}
git_lfs() {
  # `-` in the second column is a file that is still a pointer.
  local files
  files=$(git lfs ls-files) || return 1
  ! awk '$2 == "-" { found = 1 } END { exit !found }' <<<"$files" || in_time git lfs pull
}

# A go.work that asks for a newer Go than the machine's makes `go` download it.
go_toolchain() { in_time go version; }

# rustup reads the channel and the components from rust-toolchain.toml.
rust_toolchain() {
  cd hosts/rust || return 1
  RUSTUP_AUTO_INSTALL=0 cargo fmt --version && RUSTUP_AUTO_INSTALL=0 cargo clippy --version ||
    in_time rustup toolchain install
}
rust_crates() {
  cd hosts/rust || return 1
  local target=x86_64-unknown-linux-gnu
  # rustup would download a missing toolchain for the offline look too, with no time limit.
  RUSTUP_AUTO_INSTALL=0 cargo fetch --locked --offline --target "$target" ||
    in_time cargo fetch --locked --target "$target"
}

# Each step's output goes to a file, and is shown only when the step fails.
step() {
  local name=$1
  shift
  if ! ("$@") >"$tmp/$name.log" 2>&1; then echo "$name" >>"$tmp/failed"; fi
}

if [ "$(uname -sm)" != "Linux x86_64" ]; then
  echo "gooey cloud setup: only Linux on x86_64 is supported, this is $(uname -sm). Nothing was installed."
  exit 0
fi

pins >"$tmp/pins" || echo "pins-in-ci.yml" >>"$tmp/failed"
while read -r name sha url; do
  step "$name" fetch_tool "$name" "$sha" "$url" &
done <"$tmp/pins"
# One after the other: the session's git proxy allows few transfers at once.
{ step git-history git_history; step git-lfs git_lfs; } &
step go go_toolchain &
{ step rust rust_toolchain; step rust-crates rust_crates; } &
wait

# hosts/web and clients/web/gooey-react want the Node that ci.yml names. A
# cloud machine has it in /opt beside its default, an older one.
path=
opt=${GOOEY_CLOUD_SETUP_OPT:-/opt}
if ! major=$(pinned 'node-version: ([0-9]+)'); then
  echo "node" >>"$tmp/failed"
  echo "ci.yml does not name one node-version" >"$tmp/node.log"
elif [ -x "$opt/node$major/bin/node" ]; then
  path=$opt/node$major/bin:
elif [[ "$(node --version 2>/dev/null)" != v"$major".* ]]; then
  echo "node" >>"$tmp/failed"
  echo "neither $opt/node$major/bin/node nor the node on PATH is Node $major" >"$tmp/node.log"
fi
case ":$PATH:" in *":$bin:"*) ;; *) path=$path$bin: ;; esac
if [ -n "$path" ] && [ -n "${CLAUDE_ENV_FILE:-}" ]; then
  line="export PATH=\"$path\$PATH\""
  grep -qxF "$line" "$CLAUDE_ENV_FILE" 2>/dev/null || echo "$line" >>"$CLAUDE_ENV_FILE"
  path=
fi

if [ -s "$tmp/failed" ]; then
  mapfile -t failed < <(sort "$tmp/failed")
  echo "gooey cloud setup is NOT complete. Failed: ${failed[*]}."
  echo "Tell the user. Run .claude/cloud-setup.sh again to retry only what is missing."
  for name in "${failed[@]}"; do
    [ -s "$tmp/$name.log" ] && { echo "--- $name"; tail -n 3 "$tmp/$name.log"; }
  done
else
  echo "gooey cloud setup: ready. The Verify section of CLAUDE.md can run as written, except the parts that need Docker or WebKitGTK."
fi
if [ -n "$path" ]; then
  echo "Put this in front of each command that needs these tools or Node: export PATH=\"$path\$PATH\""
fi
exit 0
