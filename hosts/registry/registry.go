// Package registry serves Gooey packs over the read-only OCI
// distribution API (docs/specs/2026-12-22-gooey-pack-registry.md): GET
// and HEAD on /v2/, and on each name's manifests, blobs and tags/list,
// from a root that holds one OCI image layout per name, as
// `oras push --oci-layout` writes them. It accepts no writes.
package registry

import "net/http"

// Handler serves the layouts under root. This build answers every
// request with 404; plan Task 1 (docs/plans/2026-12-22-gooey-pack-registry.md)
// writes the handler.
func Handler(root string) http.Handler {
	return http.NotFoundHandler()
}
