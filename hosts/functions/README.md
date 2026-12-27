# One pack in five languages

The same small pack, `Greet` and `Reverse`, in Rust, TypeScript, Python, C#
and Go: each a file to copy when you write a pack of your own. A page draws
all five, and `gooey serve` answers web requests with them
([docs/functions.md](../../docs/functions.md)).

```sh
./build.sh                        # writes target/*.wasm and target/hello.gooey
gooey target/hello.gooey          # the page
gooey serve target/hello.gooey    # the same functions, over HTTP
curl --json '["you"]' http://127.0.0.1:7373/functions/hello/python/Greet
```

`./build.sh rust` builds one language, and no page.

| Language | The pack | What the build needs |
|---|---|---|
| Rust | [rust/src/lib.rs](rust/src/lib.rs) | the Rust of [rust-toolchain.toml](../rust/rust-toolchain.toml), with the target `wasm32-wasip2` |
| TypeScript | [typescript/pack.ts](typescript/pack.ts) | Node; `npm ci` brings the compiler and `componentize-qjs`, which adds the QuickJS engine |
| Python | [python/pack.py](python/pack.py) | `pip install -r python/requirements.txt`, which is `componentize-py`; it adds CPython |
| C# | [csharp/Hello.cs](csharp/Hello.cs) | .NET SDK 11.0.1xx with `dotnet workload install wasi-experimental-net10`, run in `csharp`, [wasi-sdk](https://github.com/WebAssembly/wasi-sdk/releases) 25 at `WASI_SDK_PATH`, [wit-bindgen](https://github.com/bytecodealliance/wit-bindgen/releases) 0.64, and [wasmtime](https://github.com/bytecodealliance/wasmtime/releases) 52 |
| Go | [../packs/hello/main.go](../packs/hello/main.go), in the module that has the bindings | Go, `componentize-go` 0.5.4 and wasmtime 52 |

`build.sh` saves the C# and Go packs already started, with `wasmtime wizer`, so
that their first call is quick. What that asks of a pack is in
[docs/functions.md](../../docs/functions.md#a-pack-saved-already-started).

`python3 first-calls.py GOOEY target/hello.gooey NEW_FOLDER` times each one's
first call over 20 restarts, and says from gooey's own traces which part of the
call the time went to. It runs on this machine only, and installs nothing.

The contract they all keep is
[pack.wit](../wit/deps/gooey-pack/pack.wit). .NET's WASI support is
experimental, in Microsoft's own words.

CI's `functions` job builds them, and `gooey/tests/functions.rs` calls each
over HTTP after a restart, prints what the calls took, and draws the page. With
`GOOEY_PLAYER_WASM` set as in [../README.md](../README.md):

```sh
GOOEY_FUNCTIONS_DIR=$PWD/target cargo test --manifest-path ../rust/Cargo.toml \
  --release --no-default-features -p gooey --test functions -- --nocapture
```
