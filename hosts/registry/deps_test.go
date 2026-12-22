package registry

// These imports keep every package the handler's tests and code import
// in vendor/ before the handler exists (plan Task 1,
// docs/plans/2026-12-22-gooey-pack-registry.md, deletes this file).
import (
	_ "github.com/opencontainers/go-digest"
	_ "github.com/opencontainers/image-spec/specs-go"
	_ "github.com/opencontainers/image-spec/specs-go/v1"
	_ "oras.land/oras-go/v2"
	_ "oras.land/oras-go/v2/content"
	_ "oras.land/oras-go/v2/content/memory"
	_ "oras.land/oras-go/v2/content/oci"
	_ "oras.land/oras-go/v2/errdef"
	_ "oras.land/oras-go/v2/registry/remote"
)
