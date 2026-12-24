#!/usr/bin/env bash
# check-windows-imports.sh OBJDUMP EXE: lists the DLLs a Windows gooey imports,
# at load time and delay-loaded (llvm-objdump -p prints both tables as "DLL
# Name:" lines), and fails when one is not a Windows system DLL. A standalone
# gooey (static CRT, WebView2's loader inside the exe) imports only DLLs every
# Windows has; WebView2Loader.dll, the Visual C++ and universal CRT
# redistributables and the GCC runtime are not in the list below on purpose.
#
# The list is what an MSVC build of the Web engine (wry, tao, wasmtime) is
# expected to import. The first real build (2026-12-23, native MSVC on GitHub's
# Windows image) added combase.dll, COM's own, in System32 since Windows 8. A
# new failure is either a DLL to add (after confirming it ships with Windows)
# or a real leak.
set -euo pipefail

objdump="${1:?usage: check-windows-imports.sh OBJDUMP EXE}"
exe="${2:?usage: check-windows-imports.sh OBJDUMP EXE}"

allowed='^(kernel32|ntdll|user32|gdi32|advapi32|ole32|oleaut32|shell32|shlwapi|comctl32|dwmapi|imm32|uxtheme|version|ws2_32|bcrypt|bcryptprimitives|userenv|propsys|crypt32|secur32|iphlpapi|winmm|uiautomationcore|shcore|combase|api-ms-win-core-[a-z0-9-]+)\.dll$'

imports="$("$objdump" -p "$exe" | sed -n 's/^[[:space:]]*DLL Name: //p' | tr -d '\r' | sort -u)"
if [ -z "$imports" ]; then
  echo "::error::$exe lists no imported DLLs; the import check read nothing" >&2
  exit 1
fi
echo "$imports"

bad="$(grep -viE "$allowed" <<<"$imports" || true)"
if [ -n "$bad" ]; then
  echo "::error::$exe imports a DLL that is not on the system DLL list:" >&2
  echo "$bad" >&2
  exit 1
fi
