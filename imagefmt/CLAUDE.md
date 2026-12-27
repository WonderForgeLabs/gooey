<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# imagefmt

Image formats with heavy dependencies: SVG.

- [Images and drawing](../docs/architecture/imaging.md): how it works and why, before you change it.
- [The map](../docs/architecture/map.md): before you add an import.

May import: imaging, `github.com/srwiley`.

`svg` is a module of its own. The root's `go test ./...` skips it: run it there.
