<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# grpc

The control plane and served pages, over gRPC.

- [The control plane](../docs/architecture/control.md): how it works and why, before you change it.
- [Served pages](../docs/architecture/serving.md): for `ServeServer`.
- [The rules: Properties and the UI goroutine](../docs/architecture/rules.md#properties-and-the-ui-goroutine): before you read or set a property.
- [The rules: Goroutines](../docs/architecture/rules.md#goroutines): before you start a goroutine.
- [The map](../docs/architecture/map.md): before you add an import.

A module of its own. The root's `go test ./...` skips it: run it here.
