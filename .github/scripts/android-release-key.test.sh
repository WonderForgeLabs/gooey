#!/usr/bin/env bash
# android-release-key.sh, with stand-ins for op and gh. No network, and only throwaway keys.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
export STATE="$work/state"
mkdir "$work/bin" "$STATE"

cat >"$work/bin/op" <<'OP'
#!/usr/bin/env bash
case "$1 $2" in
"item list") if [ -e "$STATE/item" ]; then echo '[{"title":"gooey-android-release-signing"}]'; else echo '[]'; fi ;;
"item create") cat >"$STATE/item" ;;
"read op://"*)
  [ ! -e "$STATE/op-read-fails" ] || exit 1
  jq -er --arg id "${2##*/}" '.fields[] | select(.id == $id).value' "$STATE/item"
  ;;
*) echo "op $*" >&2 && exit 9 ;;
esac
OP
cat >"$work/bin/gh" <<'GH'
#!/usr/bin/env bash
echo "$1 $2 $3" >>"$STATE/gh"
case "$1 $2" in
"variable list") [ ! -e "$STATE/cert" ] || echo ANDROID_RELEASE_CERT ;;
"variable set") printf '%s' "${@: -1}" >"$STATE/cert" ;;
"secret set")
  [ ! -e "$STATE/secrets-fail" ] || exit 1
  cat >"$STATE/$3"
  ;;
"api -X") cat >/dev/null ;;
"api repos/"*) ;;
*) echo "gh $*" >&2 && exit 9 ;;
esac
GH
chmod +x "$work/bin/op" "$work/bin/gh"

fail=0
check() { # check WHAT WANT GOT
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want $2, got $3" && fail=1; fi
}
run() { # sets code and said
  code=0
  said="$(PATH="$work/bin:$PATH" "$here/android-release-key.sh" "a vault" 2>&1)" || code=$?
}
writes() { grep -cv "^variable list" "$STATE/gh" || true; }

touch "$STATE/op-read-fails"
run
check "a key that 1Password did not keep stops it" 1 "$code"
check "before anything is written to GitHub" 0 "$(writes)"
rm "$STATE/op-read-fails" "$STATE/item"

touch "$STATE/secrets-fail"
run
check "a refused secret stops it" 1 "$code"
check "and the signing job stays off" no "$([ -e "$STATE/cert" ] && echo yes || echo no)"
kept="$(sha256sum <"$STATE/item")"
rm "$STATE/secrets-fail"
run
check "a second run finishes" 0 "$code"
check "with the key that was kept" "$kept" "$(sha256sum <"$STATE/item")"

base64 -d <"$STATE/KEYSTORE_BASE64" >"$work/key.p12"
password="$(cat "$STATE/KEYSTORE_PASSWORD")"
digest="$(KEYSTORE_PASSWORD="$password" keytool -exportcert -keystore "$work/key.p12" -alias gooey \
  -storepass:env KEYSTORE_PASSWORD 2>/dev/null | sha256sum | cut -d' ' -f1)"
check "GitHub's key opens, and the variable is its certificate" "$digest" "$(cat "$STATE/cert")"
check "the variable is set last" "variable set ANDROID_RELEASE_CERT" "$(tail -1 "$STATE/gh")"
check "it says no secret" no "$(grep -qF "$password" <<<"$said" && echo yes || echo no)"

run
check "once the key is there it refuses" 1 "$code"

exit "$fail"
