<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# hosts

WebAssembly: the player, the packs, and the program that runs both.

- [WebAssembly packs and hosts](../docs/wasm.md): how it works and why, before you change it.
- [Running under a host](README.md): to build and run it.
- [ADR-001](../docs/ADR/001-wasm-core-and-rust-host.md): for why the host is in Rust.
- [Verify](../CLAUDE.md#verify): for the commands. No `go test` at the root reaches the Rust code.
- [The map](../docs/architecture/map.md): before you add an import.
