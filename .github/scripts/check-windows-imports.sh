#!/usr/bin/env bash
# check-windows-imports.sh OBJDUMP EXE: lists the DLLs a Windows gooey imports
# (llvm-objdump -p's "DLL Name" lines) and fails when one is not a system DLL.
# A standalone gooey (static CRT, WebView2's loader inside the exe) imports
# only DLLs every Windows has. These are the ones that would mean it does not:
# WebView2's loader (a separate DLL to ship), the Visual C++ and universal CRT
# redistributables (a dynamic CRT), and the GCC runtime (a -gnu build).
set -euo pipefail

objdump="${1:?usage: check-windows-imports.sh OBJDUMP EXE}"
exe="${2:?usage: check-windows-imports.sh OBJDUMP EXE}"

imports="$("$objdump" -p "$exe" | sed -n 's/^[[:space:]]*DLL Name: //p')"
if [ -z "$imports" ]; then
  echo "::error::$exe lists no imported DLLs; the import check read nothing" >&2
  exit 1
fi
echo "$imports"

bad="$(grep -Ei '^(webview2loader|vcruntime|msvcp|msvcr|concrt|vcomp|ucrtbase|api-ms-win-crt-|libgcc|libwinpthread|libstdc\+\+)' <<<"$imports" || true)"
if [ -n "$bad" ]; then
  echo "::error::$exe imports a DLL that is not a Windows system DLL:" >&2
  echo "$bad" >&2
  exit 1
fi
