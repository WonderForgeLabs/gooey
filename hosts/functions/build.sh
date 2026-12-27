#!/bin/sh
# Builds the pack `hello` in each language, $OUT/LANGUAGE.wasm, and a page of
# all of them, $OUT/hello.gooey (OUT defaults to target, relative to this
# directory). With arguments, only those languages, and no page.
#
#   ./build.sh                 # rust typescript python csharp go
#   ./build.sh rust
#
# What each needs on PATH is in README.md; the versions are in the languages'
# own files, and for wit-bindgen and wasmtime in .github/workflows/ci.yml.
set -eu
cd "$(dirname "$0")"
out=${OUT:-target}
mkdir -p "$out"
out=$(cd "$out" && pwd)
all="rust typescript python csharp go"

need() {
  for t in "$@"; do
    command -v "$t" >/dev/null || {
      echo "build.sh: $t is not on PATH (see README.md)" >&2
      exit 1
    }
  done
}

# Starts a component, runs the functions named after it, and writes it back as it
# then is: its first call does not start the language's runtime again. What that
# start worked out is then the same in every instance (../../docs/functions.md),
# and no two builds make the same bytes. It sees none of this machine's
# environment or files. Rust has no runtime to start, and
# componentize-qjs and componentize-py do this themselves.
save_started() {
  need wasmtime
  pack=$1
  shift
  for call in "$@"; do
    wasmtime wizer -S cli --init-func "$call" --keep-init-func=true -o "$pack.started" "$pack"
    mv "$pack.started" "$pack"
  done
}

build_rust() {
  need cargo
  # The Rust that builds gooey.
  RUSTUP_TOOLCHAIN=$(sed -n 's/^channel = "\(.*\)"$/\1/p' ../rust/rust-toolchain.toml)
  export RUSTUP_TOOLCHAIN
  cd rust
  cargo build --locked --release --target wasm32-wasip2 --target-dir target
  cp target/wasm32-wasip2/release/hello.wasm "$out/rust.wasm"
}

build_typescript() {
  need npm
  cd typescript
  npm ci --no-audit --no-fund
  npm run build -- --output "$out/typescript.wasm"
}

build_python() {
  need componentize-py
  cd python
  componentize-py --wit-path ../../wit/deps/gooey-pack --world pack \
    componentize pack -o "$out/python.wasm"
}

build_csharp() {
  need dotnet wit-bindgen
  cd csharp
  # The old bundle goes too, so that a .wasm found below is this publish's.
  rm -rf gen bin/Release/net10.0/wasi-wasm/AppBundle
  wit-bindgen csharp --runtime mono --out-dir gen ../../wit/deps/gooey-pack --world pack
  dotnet publish --configuration Release
  wasm=bin/Release/net10.0/wasi-wasm/AppBundle/hello.wasm
  # Without the WASI workload the publish succeeds and makes no .wasm.
  [ -f "$wasm" ] || {
    echo "build.sh: dotnet publish made no $wasm; is the WASI workload installed (see README.md)?" >&2
    exit 1
  }
  cp "$wasm" "$out/csharp.wasm"
  # All that a request does: Mono's interpreter prepares each method at its
  # first use.
  save_started "$out/csharp.wasm" 'check("Greet",[literal("")])' 'call("Greet",[text("")])'
}

# The one in ../packs, whose module has the Go bindings.
build_go() {
  need go componentize-go
  cd ../packs/hello
  GOFLAGS="${GOFLAGS:+$GOFLAGS }-trimpath -buildvcs=false" \
    componentize-go --ignore-toml-files -d ../../wit -w gooey:pack/pack@0.1.0 \
    build -o "$out/go.wasm"
  save_started "$out/go.wasm" 'describe()'
}

wanted=$*
for language in ${wanted:-$all}; do
  case " $all " in
    *" $language "*) ;;
    *) echo "build.sh: no language $language; there are: $all" >&2; exit 2 ;;
  esac
  echo "== $language"
  (build_"$language")
done
[ -z "$wanted" ] || exit 0

# sha256sum on Linux; macOS has only shasum.
if command -v sha256sum >/dev/null; then
  sha256() { sha256sum "$1"; }
else
  sha256() { shasum -a 256 "$1"; }
fi
fill=
for language in $all; do
  digest=sha256:$(cd "$out" && sha256 "$language.wasm" | cut -d' ' -f1)
  fill="$fill;s/@$language@/$digest/"
done
sed "${fill#;}" hello.gooey > "$out/hello.gooey"
