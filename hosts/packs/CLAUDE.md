<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# hosts/packs

The packs built from this repository, and what they share.

- [WebAssembly packs](../../docs/wasm.md): how it works and why, before you change it.
- [Handlers and packs](../../docs/architecture/handlers.md): for the cores that a native pack shares with these.
- [The map](../../docs/architecture/map.md): before you add an import.

May import: pack logic, `go.bytecodealliance.org/pkg`.

A module of its own. The root's `go test ./...` skips it: run it here.
