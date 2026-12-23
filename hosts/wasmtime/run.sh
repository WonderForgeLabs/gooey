#!/usr/bin/env bash
# Run a Gooey terminal app built for WASI under the Wasmtime CLI.
#
#   hosts/wasmtime/run.sh path/to/app.wasm [dir]
#
# WASI has no terminal control, so this script does the host's part: it
# puts the terminal in raw mode, passes the size in COLUMNS and LINES,
# preopens [dir] (default: the current directory) as the module's /, and
# on any exit turns off whatever modes the app left on (mouse tracking,
# bracketed paste, the alternate screen, a hidden cursor) and restores
# the terminal. Without that cleanup, a killed app leaves the terminal in
# mouse mode and every pointer move prints into the shell.
set -euo pipefail

wasm=${1:?usage: run.sh app.wasm [dir]}
dir=${2:-.}

reset_terminal() {
  printf '\e[?1000l\e[?1003l\e[?1006l\e[?2004l\e[?1049l\e[?25h\e[0m'
  stty sane
}
trap reset_terminal EXIT

COLUMNS=$(tput cols) LINES=$(tput lines)
export COLUMNS LINES
stty raw -echo
wasmtime run --dir "$dir::/" --env COLUMNS --env LINES --env TERM "$wasm"
