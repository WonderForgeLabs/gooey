//go:build wasip1

// Command chart is the WASM build of the chart pack: bars and sparklines out of block characters
// (chartcore). As in ../str, main is never called: the registration is in
// init, and the blank import links the export in.
package main

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/chart/chartcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() { packrt.Register(packrt.FromPure(chartcore.Pack)) }

func main() {}
