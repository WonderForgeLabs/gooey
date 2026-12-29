#!/usr/bin/env bash
# Puts a real Pomerium in front of webdemo, for the sign-in test (sign_in.py):
#
#   clients/android/e2e/pomerium.sh <work folder>
#
# webdemo runs already, on 127.0.0.1:7790. The provider that signs a person in
# is provider.mjs. The names end in .test, which no real site does, and
# sign_in.py teaches them to the emulator.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work="$1"
mkdir -p "$work"
image=mirror.gcr.io/pomerium/pomerium:v0.33.1@sha256:704baacf3f7a900f4ccfbd2d2814facd45256406e6de4b21c891172da78fe2b9

openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=Gooey sign-in test" \
  -addext "keyUsage=critical,keyCertSign" -keyout "$work/ca.key" -out "$work/ca.pem" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj "/CN=sso.test" -keyout "$work/tls.key" -out "$work/tls.csr" 2>/dev/null
openssl x509 -req -in "$work/tls.csr" -CA "$work/ca.pem" -CAkey "$work/ca.key" -CAcreateserial -days 30 \
  -extfile <(printf 'subjectAltName=DNS:*.sso.test\nextendedKeyUsage=serverAuth\n') -out "$work/tls.pem" 2>/dev/null

cat > "$work/pomerium.yaml" <<YAML
address: :8443
authenticate_service_url: https://authenticate.sso.test:8443
shared_secret: $(openssl rand -base64 32)
cookie_secret: $(openssl rand -base64 32)
certificate: $(base64 -w0 "$work/tls.pem")
certificate_key: $(base64 -w0 "$work/tls.key")
idp_provider: oidc
idp_provider_url: http://127.0.0.1:9000
idp_client_id: gooey-test
idp_client_secret: test
routes:
  - from: https://gooey.sso.test:8443
    to: http://127.0.0.1:7790
    allow_websockets: true
    policy:
      - allow:
          or:
            - email:
                is: maker@example.com
  - from: https://provider.sso.test:8443
    to: http://127.0.0.1:9000
    allow_public_unauthenticated_access: true
YAML

node "$here/provider.mjs" > "$work/provider.log" 2>&1 &
docker rm -f gooey-pomerium >/dev/null 2>&1 || true
docker run -d --name gooey-pomerium --network host \
  -v "$work/pomerium.yaml:/pomerium/config.yaml:ro" "$image" >/dev/null

for _ in $(seq 60); do
  if curl -sf --noproxy gooey.sso.test --cacert "$work/ca.pem" --resolve gooey.sso.test:8443:127.0.0.1 -o /dev/null \
    "https://gooey.sso.test:8443/.pomerium/api/v1/login?pomerium_redirect_uri=http%3A%2F%2Flocalhost%3A1%2Fx"; then
    echo "Pomerium is in front of webdemo."
    exit 0
  fi
  sleep 1
done
docker logs gooey-pomerium 2>&1 | tail -40
echo "Pomerium did not start." >&2
exit 1
