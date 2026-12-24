#!/usr/bin/env bash
# check-macos-imports.sh BINARY: lists the libraries a macOS gooey links
# (otool -L) and fails when one is outside /System/Library and /usr/lib, the
# places every macOS holds its frameworks and libSystem.
set -euo pipefail

bin="${1:?usage: check-macos-imports.sh BINARY}"

# The first line names the binary itself; each other line is one library.
libs="$(otool -L "$bin" | tail -n +2 | sed -E 's/^[[:space:]]+//; s/ \(.*$//')"
if [ -z "$libs" ]; then
  echo "::error::$bin links no libraries; the import check read nothing" >&2
  exit 1
fi
echo "$libs"

bad="$(grep -vE '^(/System/Library/|/usr/lib/)' <<<"$libs" || true)"
if [ -n "$bad" ]; then
  echo "::error::$bin links a library outside /System/Library and /usr/lib:" >&2
  echo "$bad" >&2
  exit 1
fi
