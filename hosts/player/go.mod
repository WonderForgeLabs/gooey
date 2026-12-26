// The player is a SEPARATE MODULE so that what componentize-go needs stays
// off the root module: it builds the player into a WebAssembly component,
// needs Go 1.27.1 or later, and brings go.bytecodealliance.org/pkg. The go
// line is the root module's, because Go refuses a lower one than a
// required module's.
// docs/ADR/001-wasm-core-and-rust-host.md, Consequences, says what that
// costs. build.sh builds the component; load/ is the part that tests
// natively.
module github.com/WonderForgeLabs/gooey/hosts/player

go 1.27.5

require (
	github.com/WonderForgeLabs/gooey v0.0.0-20261226095040-282b473fc648
	go.bytecodealliance.org/pkg v0.4.1
)

require (
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/image v0.44.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/term v0.45.0 // indirect
)

replace github.com/WonderForgeLabs/gooey => ../..
