// The player is a SEPARATE MODULE so that the root module's go directive
// does not move: componentize-go, which builds the player into a
// WebAssembly component, needs Go 1.27.1 or later. The workspace (go.work)
// moved with it; docs/ADR/001-wasm-core-and-rust-host.md, Consequences,
// says what that costs. build.sh builds the component; load/ is the part
// that tests natively.
module github.com/WonderForgeLabs/gooey/hosts/player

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
