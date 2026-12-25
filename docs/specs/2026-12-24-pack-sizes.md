# What fills a pack, and what makes it smaller

- **Status:** measured, nothing changed. Issue
  [#786](https://github.com/WonderForgeLabs/gooey/issues/786), part of
  [#785](https://github.com/WonderForgeLabs/gooey/issues/785).
- **Measured** on 2026-12-24 at 2e44e43e, on Linux x64 with four cores: Go
  1.27.5, componentize-go 0.5.4, TinyGo 0.45.0, wasm-tools 1.264, binaryen 134,
  wasmtime 52. The commands are at the end.

## 1. Sizes

Bytes of each pack as `hosts/packs/build.sh` builds it, and of the same source
built with TinyGo. *Compressed* is the pack without its names, through
`zstd -19`: what a download costs from a registry that compresses.

| Pack | Go | compressed | TinyGo | compressed | Go / TinyGo |
|---|---:|---:|---:|---:|---:|
| str | 2,827,903 | 637,444 | 218,737 | 77,088 | 13 |
| sets | 3,294,548 | 740,879 | 164,442 | 64,930 | 20 |
| env | 2,640,121 | 605,697 | 143,643 | 57,524 | 18 |
| math | 2,702,946 | 623,004 | 153,407 | 62,282 | 18 |
| chart | 2,701,137 | 622,999 | 153,915 | 62,299 | 18 |
| cipher | 2,670,922 | 616,170 | 155,996 | 61,808 | 17 |
| dates | 2,789,656 | 642,737 | 173,233 | 69,839 | 16 |
| fs | 4,772,306 | 1,028,744 | 659,700 | 231,748 | 7 |
| exec | 7,641,467 | 1,496,868 | 1,214,543 | 398,057 | 6 |
| net | 10,710,115 | 2,191,694 | 1,171,682 | 327,199 | 9 |

`stocks` came later: 4,761,594 bytes, 1,028,511 compressed, not tried with
TinyGo.

## 2. What fills them

The code in `str` is 1.65 MB, and its data 1.08 MB:

| Code | Bytes | Share |
|---|---:|---:|
| Go's runtime: garbage collector, scheduler, maps | 1,132,125 | 68% |
| `fmt` | 111,396 | 7% |
| `reflect` | 63,738 | 4% |
| everything else, the pack's own functions included | 346,006 | 21% |

In `net` the runtime is 19% of 6.7 MB. TLS, HTTP and cryptography are most of
the rest, though the host does the TLS and the pack never uses its own.

## 3. What was tried

| | Saves | Verdict |
|---|---|---|
| Removing names (`wasm-tools strip --all`) | 2% | not worth a trap without function names |
| `wasm-opt -Oz` on `str` | 5.5% | not worth another tool in the build |
| Fetching equal pieces of the seven small packs once (chunks of 1 to 16 KB) | 2 to 9% | the same runtime is laid out differently in every pack |
| Six packs (str, sets, math, chart, cipher, dates) in one component | 3,694,462 bytes in place of 16,987,112 | one runtime in place of six, and one grant for all six |
| TinyGo | 84 to 95% | the only large saving; §4 |

A component can hold several modules that share one, but Go cannot link its
runtime as a module of its own: it has no such build mode for WASM. So packs in
Go can share a runtime only by being built as one pack.

## 4. TinyGo

All ten build from the same source and the same WIT, with one change to a
vendored file: `go.bytecodealliance.org/pkg/wit/runtime` links to two functions
inside Go's own runtime, which TinyGo does not have. gooey's pack tests, run on
the result:

- **`net` does not follow redirects.** TinyGo's `net/http` returns the 302. It
  also needs goroutines, and so TinyGo's scheduler for them, which makes it
  larger and slower to call.
- **A panic loses its message.** The page says that the pack trapped, without
  why.
- **Three tests of the host's limits** expect the memory and fuel that Go's
  runtime uses. They would need new numbers, not a fix.
- Everything else that ran gives the same answers: values, events and the
  sample pages.

gooey itself stays on standard Go ([ADR-001](../ADR/001-wasm-core-and-rust-host.md)).

## 5. Size is not start time

| `str` | Go | TinyGo |
|---|---:|---:|
| Compile | 1,179 ms | 92 ms |
| Load compiled code | 0.46 ms | 0.23 ms |
| Start | 0.55 ms | 0.10 ms |
| A call | 4.5 µs | 2.2 µs |
| Memory | 3.1 MB | 0.4 MB |

Compiling is what a page waited for, and since
[#799](https://github.com/WonderForgeLabs/gooey/issues/799) the compiled code is
kept between runs. A smaller pack is quicker to download and to compile the first
time, and after that the difference is under a millisecond.

## 6. The commands

```sh
hosts/packs/build.sh                         # hosts/packs/target/*.wasm
for f in hosts/packs/target/*.wasm; do       # as built, without names, compressed
  wasm-tools strip --all "$f" -o /tmp/s.wasm
  echo "$(basename "$f") $(wc -c < "$f") $(wc -c < /tmp/s.wasm) $(zstd -19 -qc /tmp/s.wasm | wc -c)"
done
wasm-opt -Oz --all-features CORE.wasm -o SMALLER.wasm   # the pack's main module
```

With TinyGo, in `hosts/packs/str`, after replacing `procPin`, `procUnpin` and
`adapterMonotonicClockSetPaused` in the vendored
`go.bytecodealliance.org/pkg/wit/runtime/runtime.go` with empty functions.
`reactor.wasm` is `wasi_snapshot_preview1.reactor.wasm` from wasmtime 52's
release:

```sh
tinygo build -target=wasip1 -buildmode=c-shared -no-debug -scheduler=none -o core.wasm .   # net: without -scheduler=none
wasm-tools component embed ../../wit -w gooey:host/capable-pack@0.1.0 core.wasm -o embedded.wasm
wasm-tools component new embedded.wasm --adapt wasi_snapshot_preview1=reactor.wasm -o str.wasm
```

The times are medians of 11 loads, 15 starts and 300 calls of `Upper` in a
wasmtime program with the settings of gooey-host's `pack_engine`.
