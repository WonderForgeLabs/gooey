// The WASM builds of Gooey's packs (docs/specs/2026-12-21-gooey-packs-wasm.md
// §8.3): each pack's pure Go logic built by componentize-go into a
// component exporting gooey:pack/functions@0.1.0. A SEPARATE MODULE for
// the reason hosts/player is one: componentize-go needs Go 1.27.1 or
// later, and the root module's go directive does not move. build.sh
// builds the components; packrt/ is the part that tests natively.
module github.com/WonderForgeLabs/gooey/hosts/packs

go 1.27.1

require (
	github.com/WonderForgeLabs/gooey v0.0.0-20260913132232-e5cdb56ececd
	go.bytecodealliance.org/pkg v0.4.1
)

require (
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/image v0.44.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/term v0.45.0 // indirect
)

replace github.com/WonderForgeLabs/gooey => ../..
