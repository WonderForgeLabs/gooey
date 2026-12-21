// The player is a SEPARATE MODULE because it alone needs Go 1.27:
// componentize-go, which builds it into a WebAssembly component, needs
// Go 1.27.1 or later, and the root module's go directive does not move
// for it. build.sh builds the component; load/ is the part that tests
// natively.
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
