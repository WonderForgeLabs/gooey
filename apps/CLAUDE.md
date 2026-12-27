<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# apps

The designer and the showcase apps.

- [Apps and demos](../docs/architecture/programs.md): how it works and why, before you change it.
- [The rules: Goroutines](../docs/architecture/rules.md#goroutines): before you start a goroutine.
- [The map](../docs/architecture/map.md): before you add an import.

Each is a module of its own, but for `intro`. CI vets them and does not run their tests, so run `go test ./...` in the one you change.
