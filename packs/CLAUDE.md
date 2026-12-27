<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# packs

Temporal's own API as activities, one module for each part.

- [Handlers and packs](../docs/architecture/handlers.md): how it works and why, before you change it.
- [The map](../docs/architecture/map.md): before you add an import.

May import: `go.temporal.io`, `google.golang.org/protobuf`.

Each folder is a module of its own. The root's `go test ./...` skips them: run it in each.
