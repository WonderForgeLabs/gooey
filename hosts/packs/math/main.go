//go:build wasip1

// Command math is the WASM build of the math pack: arithmetic on what a page holds
// (mathcore). As in ../str, main is never called: the registration is in
// init, and the blank import links the export in.
package main

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/math/mathcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() { packrt.Register(packrt.FromPure(mathcore.Pack)) }

func main() {}
