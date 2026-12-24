// The Gooey pack registry (docs/specs/2026-12-22-gooey-pack-registry.md):
// the read-only OCI distribution API over the layouts `oras push
// --oci-layout` writes. A SEPARATE MODULE because oras-go is a dependency
// the root module does not take: heavy dependencies live in nested
// modules (CLAUDE.md, Invariants).
module github.com/WonderForgeLabs/gooey/hosts/registry

go 1.27.1

require (
	github.com/opencontainers/go-digest v1.0.0
	github.com/opencontainers/image-spec v1.1.1
	oras.land/oras-go/v2 v2.7.1
)

require golang.org/x/sync v0.25.0 // indirect
