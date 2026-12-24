//go:build wasip1

// Command sets is the sets pack as a WebAssembly component exporting
// gooey:pack/functions@0.1.0 (../build.sh builds it): the same pure core
// the native provider wraps, setscore.Pack.
//
// The registration is in init, not main: a pack has no wasi:cli/run
// export, so the host never calls main. The blank import links the
// export in.
package main

import (
	"github.com/WonderForgeLabs/gooey/handlers/sets/setscore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() { packrt.Register(packrt.FromPure(setscore.Pack)) }

func main() {}
