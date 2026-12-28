#!/usr/bin/env bash
# Usage: sign-bundle.sh <in.aab> <out.aab> <keystore.p12> <certificate sha256>
#
# Signs the Android app's bundle with the release key, for Google Play. apksigner signs
# APKs only, so this uses the JDK's jarsigner
# (https://developer.android.com/build/building-cmdline#sign_manually_from_cmdline).
# A signature that the bundle has already goes first, or it would carry both. The keystore's
# password is $KEYSTORE_PASSWORD. Fails, and leaves no <out.aab>, when the result is not
# signed by the one certificate whose SHA-256 (hex, lower case) is given.
set -euo pipefail

if [ $# -ne 4 ] || [ -z "${KEYSTORE_PASSWORD:-}" ]; then
  echo "usage: KEYSTORE_PASSWORD=… sign-bundle.sh <in.aab> <out.aab> <keystore.p12> <certificate sha256>" >&2
  exit 2
fi
in="$1" out="$2" keystore="$3" want="$4"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$in" "$work/app.aab"
# zip exits 12 when the bundle holds no signature.
zip -q -d "$work/app.aab" 'META-INF/*.SF' 'META-INF/*.RSA' 'META-INF/*.DSA' 'META-INF/*.EC' 'META-INF/MANIFEST.MF' || [ $? -eq 12 ]

jarsigner -keystore "$keystore" -storetype PKCS12 -storepass:env KEYSTORE_PASSWORD \
  -sigalg SHA256withRSA -digestalg SHA-256 "$work/app.aab" gooey >/dev/null

# Exits 0 for a signed jar and for an unsigned one, so the certificates decide.
jarsigner -verify "$work/app.aab" >/dev/null
got="$(keytool -printcert -jarfile "$work/app.aab" | sed -n 's/^[[:space:]]*SHA256: //p' | tr -d ':' | tr 'A-F' 'a-f' | sort -u)"
if [ -z "$got" ] || [ "$got" != "$want" ]; then
  echo "::error::The bundle's certificate ($got) is not the release key's ($want)." >&2
  exit 1
fi
mkdir -p "$(dirname "$out")"
mv "$work/app.aab" "$out"
