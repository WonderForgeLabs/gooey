<!-- Written by go test ./internal/arch -update, from internal/arch/folders.go -->

# docs

The docs.

- [How the repository is built](architecture/building.md): how it works and why, before you change it.
- [The architecture](architecture.md): for the page of each subsystem. Its tables are written by `go test ./internal/arch -update`.
- [The design records](specs/README.md): before you add one: each has a line in `internal/arch/records.go`.
- [The map](architecture/map.md): before you add an import.

Tests in the root module read these files: names, line numbers, links and examples. Run `go test . ./internal/arch` there.
