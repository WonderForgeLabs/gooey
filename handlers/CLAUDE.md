<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# handlers

What a page can do beyond its app: fetch, read, run.

- [Handlers and packs](../docs/architecture/handlers.md): how it works and why, before you change it.
- [The markup reference](../docs/markup-reference.md#handler-namespaces): for each function. Change it with the code.
- [How to use them](../docs/learn/howto/howto-handlers.md): for the reader's side.
- [The rules: Goroutines](../docs/architecture/rules.md#goroutines): before you start a goroutine.
- [The map](../docs/architecture/map.md): before you add an import.

`exec` and `temporal` are modules of their own. The root's `go test ./...` skips them: run it in each.
