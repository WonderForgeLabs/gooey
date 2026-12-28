#!/usr/bin/env bash
# Tests for sign-bundle.sh, with throwaway keys and a zip in the place of a bundle.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
sign="$here/sign-bundle.sh"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export KEYSTORE_PASSWORD=throwaway-password

key() {
  keytool -genkeypair -storetype PKCS12 -keystore "$tmp/$1.p12" -alias gooey -keyalg RSA -keysize 2048 \
    -validity 30 -dname "CN=$1" -storepass:env KEYSTORE_PASSWORD 2>/dev/null
}
digest() {
  keytool -exportcert -keystore "$tmp/$1.p12" -alias gooey -storepass:env KEYSTORE_PASSWORD 2>/dev/null |
    sha256sum | cut -d' ' -f1
}
signers() { keytool -printcert -jarfile "$1" 2>/dev/null | grep -c '^Signer #' || true; }

fail=0
check() {
  if [ "$2" = "$3" ]; then
    printf 'ok   %s\n' "$1"
  else
    printf 'FAIL %s\n       expected: %s\n       actual:   %s\n' "$1" "$2" "$3"
    fail=1
  fi
}

key release
key debug
mkdir "$tmp/tree"
echo hello >"$tmp/tree/BundleConfig.pb"
(cd "$tmp/tree" && zip -q "$tmp/unsigned.aab" BundleConfig.pb)
cp "$tmp/unsigned.aab" "$tmp/debug.aab"
jarsigner -keystore "$tmp/debug.p12" -storepass:env KEYSTORE_PASSWORD "$tmp/debug.aab" gooey >/dev/null 2>&1

for from in unsigned debug; do
  "$sign" "$tmp/$from.aab" "$tmp/out/$from.aab" "$tmp/release.p12" "$(digest release)" 2>/dev/null
  check "$from: the release key is the only signer" 1 "$(signers "$tmp/out/$from.aab")"
  check "$from: the content is kept" hello "$(unzip -p "$tmp/out/$from.aab" BundleConfig.pb)"
done
check "the input is not touched" 1 "$(signers "$tmp/debug.aab")"

code=0
"$sign" "$tmp/debug.aab" "$tmp/out/wrong.aab" "$tmp/debug.p12" "$(digest release)" >/dev/null 2>&1 || code=$?
check "another key fails" 1 "$code"
check "another key leaves no bundle" no "$([ -e "$tmp/out/wrong.aab" ] && echo yes || echo no)"

code=0
KEYSTORE_PASSWORD='' "$sign" a b c d >/dev/null 2>&1 || code=$?
check "no password is a usage error" 2 "$code"

exit "$fail"
