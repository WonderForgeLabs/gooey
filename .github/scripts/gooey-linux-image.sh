#!/usr/bin/env bash
# gooey-linux-image.sh TAG: builds the image the Linux desktop gooey is built in:
# the rust image (the version rust-toolchain.toml pins, by digest), WebKitGTK's
# development files for the Web engine's window (wry), Xvfb, xauth and dbus for
# the window tests (gooey-desktop-tests.sh), elfutils for the stacks of a hung
# one, Node for the tests that run a host-to-page script in it
# (hosts/rust/gooey-web/src/script.rs `in_node`), the toolchain's rustfmt and
# clippy (installed here, as root: the container runs as the caller and cannot
# write RUSTUP_HOME), and Go for the tests that
# build Go (hosts/rust/gooey-host/tests/go_wasip1.rs). Go's tarball is pinned by
# sha256 per architecture; the runner is amd64, and a laptop may be arm64.
set -euo pipefail

tag="${1:?usage: gooey-linux-image.sh TAG}"

# rust:1.100.1-bookworm, the index digest (amd64 and arm64). Keep the version
# in step with hosts/rust/rust-toolchain.toml.
base='mirror.gcr.io/library/rust:1.100.1-bookworm@sha256:ee8a3230f0354f37138a93947f3e75893448215e160623e125340aa2da114b1d'
go_version=1.27.5
channel=$(sed -n 's/^channel = "\(.*\)"$/\1/p' "$(dirname "$0")/../../hosts/rust/rust-toolchain.toml")
test -n "$channel"

case "$(uname -m)" in
  x86_64)
    go_arch=amd64
    go_sha256=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
    ;;
  aarch64 | arm64)
    go_arch=arm64
    go_sha256=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb
    ;;
  *) echo "gooey-linux-image.sh: unsupported machine $(uname -m)" >&2; exit 1 ;;
esac

docker build --tag "$tag" \
  --build-arg "BASE=$base" \
  --build-arg "RUST_CHANNEL=$channel" \
  --build-arg "GO_VERSION=$go_version" \
  --build-arg "GO_ARCH=$go_arch" \
  --build-arg "GO_SHA256=$go_sha256" \
  - <<'DOCKERFILE'
ARG BASE
FROM ${BASE}
ARG RUST_CHANNEL
ARG GO_VERSION
ARG GO_ARCH
ARG GO_SHA256
RUN set -eux; \
    rustup toolchain install "${RUST_CHANNEL}" --profile minimal --component rustfmt --component clippy --no-self-update; \
    apt-get update; \
    apt-get install -y --no-install-recommends libwebkit2gtk-4.1-dev xvfb xauth dbus elfutils nodejs; \
    rm -rf /var/lib/apt/lists/*; \
    curl -fsSL -o /tmp/go.tar.gz "https://go.dev/dl/go${GO_VERSION}.linux-${GO_ARCH}.tar.gz"; \
    echo "${GO_SHA256}  /tmp/go.tar.gz" | sha256sum -c -; \
    tar -C /usr/local -xzf /tmp/go.tar.gz; \
    rm /tmp/go.tar.gz
# The container runs as a plain uid, and --cap-add=SYS_PTRACE adds the capability
# to the bounding set only: eu-stack carries it as a file capability, to read
# the stacks of a hung test of the same uid.
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends libcap2-bin; \
    rm -rf /var/lib/apt/lists/*; \
    setcap cap_sys_ptrace+ep "$(command -v eu-stack)"
ENV PATH=/usr/local/go/bin:${PATH}
DOCKERFILE
