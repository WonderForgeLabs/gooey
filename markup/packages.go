package markup

// PackageDecl is one <Package> entry of a page's <Gooey.Packages>
// (docs/specs/2026-12-21-gooey-packs-wasm.md §6.1), as written.
type PackageDecl struct {
	// ID is the xmlns value that names the package.
	ID string
	// Mode is "native" or "wasm"; "native" when the entry omits it.
	Mode string
	// Source and Digest are a wasm entry's file and its sha256; empty
	// for a native entry.
	Source, Digest string
}

// Packages reads the <Gooey.Packages> block of src: one PackageDecl per
// <Package>, in document order, applying every rule of the spec's §6.1
// that needs no registry. It returns nothing until plan Task 2 builds
// the reader.
func Packages(src []byte) ([]PackageDecl, error) {
	return nil, nil
}
