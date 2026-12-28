#!/usr/bin/env bash
# Usage: PLAY_TOKEN=… play-upload.sh <package> <bundle.aab> <track> <release name>
#
# Uploads the Android app's bundle to Google Play and puts it on a track, with the
# Google Play Developer API: an edit, the bundle, the track, the commit
# (https://developers.google.com/android-publisher/edits/workflow). Nothing on Play changes
# before the commit. PLAY_TOKEN is an access token of a service account that the Play
# Console knows, with the scope androidpublisher.
#
# Google refuses a finished release while the app is a draft in the Play Console. Then the
# release is committed as a draft, which a person rolls out in the Play Console. Prints
# `completed` or `draft`; every other failure exits 1 with Google's message.
set -euo pipefail

if [ $# -ne 4 ] || [ -z "${PLAY_TOKEN:-}" ]; then
  echo "usage: PLAY_TOKEN=… play-upload.sh <package> <bundle.aab> <track> <release name>" >&2
  exit 2
fi
package="$1" bundle="$2" track="$3" name="$4"
root="${PLAY_API:-https://androidpublisher.googleapis.com}"
api="$root/androidpublisher/v3/applications/$package/edits"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# In a file, so that no process list shows the token.
(umask 077 && printf 'Authorization: Bearer %s\n' "$PLAY_TOKEN" >"$work/auth")

# call <method> <url> [curl args]: the answer goes to $work/answer. Returns 1 on an HTTP error.
call() {
  local method="$1" url="$2" code
  shift 2
  code="$(curl -sS --max-time 600 -X "$method" -H "@$work/auth" -o "$work/answer" -w '%{http_code}' "$@" "$url")" || return 1
  [ "$code" -ge 200 ] && [ "$code" -lt 300 ]
}
message() { jq -r '.error.message // empty' "$work/answer" 2>/dev/null || true; }
fail() {
  echo "::error::Google Play: $1: $(message)" >&2
  exit 1
}

for status in completed draft; do
  # An edit for each try: nothing says that one is still open after a refused commit.
  call POST "$api" -H 'Content-Type: application/json' -d '{}' || fail "no edit"
  edit="$(jq -er .id "$work/answer")"
  call POST "$root/upload/androidpublisher/v3/applications/$package/edits/$edit/bundles?uploadType=media" \
    -H 'Content-Type: application/octet-stream' --data-binary "@$bundle" || fail "the bundle was refused"
  code="$(jq -er .versionCode "$work/answer")"
  jq -n --arg name "$name" --arg code "$code" --arg status "$status" \
    '{releases: [{name: $name, versionCodes: [$code], status: $status}]}' >"$work/track.json"
  if call PUT "$api/$edit/tracks/$track" -H 'Content-Type: application/json' -d "@$work/track.json" &&
    call POST "$api/$edit:commit" -d ''; then
    echo "$status"
    exit 0
  fi
  # The one refusal that a draft release answers.
  if [ "$status" = completed ] && grep -qi 'draft app' <<<"$(message)"; then continue; fi
  fail "the release was refused"
done
