#!/usr/bin/env bash
# Usage: clients/android/release-key.sh <1Password vault>
#
# Run it once, on a machine signed in to `op` and to `gh` as an admin of the repository. It makes
# the key that signs what Google Play is sent, and puts it in the places play/README.md names: a
# 1Password item, the GitHub environment's secrets, and the repository variable
# ANDROID_RELEASE_CERT, which is the certificate's digest and no secret. It prints no secret and
# leaves none on the disk. It refuses to run when a key exists.
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: release-key.sh <1Password vault>" >&2
  exit 2
fi
vault="$1"
repo=WonderForgeLabs/gooey
environment=android-release
item=gooey-android-release-signing

for tool in op gh jq keytool openssl; do
  command -v "$tool" >/dev/null || { echo "$tool is not installed." >&2; exit 1; }
done
# Lists, and not a get of one: a failed get does not tell a missing thing from a failed sign-in.
titles="$(op item list --vault "$vault" --format json | jq -r '.[].title')"
if grep -Fxq "$item" <<<"$titles"; then
  echo "1Password has $item in $vault: the app has a release key." >&2
  exit 1
fi
variables="$(gh variable list -R "$repo" --json name --jq '.[].name')"
if grep -Fxq ANDROID_RELEASE_CERT <<<"$variables"; then
  echo "$repo has the variable ANDROID_RELEASE_CERT: the app has a release key." >&2
  exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
umask 077

KEYSTORE_PASSWORD="$(openssl rand -hex 32)"
export KEYSTORE_PASSWORD
keytool -genkeypair -storetype PKCS12 -keystore "$work/release.p12" -alias gooey \
  -keyalg RSA -keysize 4096 -sigalg SHA256withRSA -validity 10950 \
  -dname "CN=Gooey" -storepass:env KEYSTORE_PASSWORD
KEYSTORE_BASE64="$(base64 <"$work/release.p12" | tr -d '\n')"
export KEYSTORE_BASE64
digest="$(keytool -exportcert -keystore "$work/release.p12" -alias gooey \
  -storepass:env KEYSTORE_PASSWORD 2>/dev/null | openssl dgst -sha256 -r | cut -d' ' -f1)"

# 1Password first: GitHub never gives a secret back, so a key that is only there cannot be kept.
jq -n --arg title "$item" --arg digest "$digest" '{
  title: $title,
  category: "SECURE_NOTE",
  fields: [
    {id: "keystore_base64", label: "keystore_base64", type: "CONCEALED", value: env.KEYSTORE_BASE64},
    {id: "keystore_password", label: "keystore_password", type: "CONCEALED", value: env.KEYSTORE_PASSWORD},
    {id: "alias", label: "alias", type: "STRING", value: "gooey"},
    {id: "certificate_sha256", label: "certificate_sha256", type: "STRING", value: $digest}
  ]
}' | op item create --vault "$vault" - >/dev/null
kept="$(op read "op://$vault/$item/certificate_sha256")"
[ "$kept" = "$digest" ] || { echo "1Password did not keep the item." >&2; exit 1; }

# Only main may use the environment.
gh api -X PUT "repos/$repo/environments/$environment" --input - >/dev/null \
  <<<'{"deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}'
policies="$(gh api "repos/$repo/environments/$environment/deployment-branch-policies" --jq '.branch_policies[].name')"
if ! grep -Fxq main <<<"$policies"; then
  gh api "repos/$repo/environments/$environment/deployment-branch-policies" -f name=main >/dev/null
fi
printf '%s' "$KEYSTORE_BASE64" | gh secret set KEYSTORE_BASE64 -R "$repo" --env "$environment"
printf '%s' "$KEYSTORE_PASSWORD" | gh secret set KEYSTORE_PASSWORD -R "$repo" --env "$environment"

# Last, because it turns the workflow's signing job on.
gh variable set ANDROID_RELEASE_CERT -R "$repo" --body "$digest"
echo "The key is in 1Password and in the environment $environment. Its certificate is $digest."
