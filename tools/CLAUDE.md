<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# tools

The tools that the build uses, away from what people import.

- [How the repository is built](../docs/architecture/building.md): how it works and why, before you change it.
- [The map](../docs/architecture/map.md): before you add an import.

A module of its own. The root's `go test ./...` skips it: run it here.
