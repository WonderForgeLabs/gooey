//go:build wasip1

// Command stocks is the WASM build of the stocks pack: a play-money
// buy low, sell high game over a price service's answer (stockscore). As
// in ../str, main is never called: the registration is in init, and the
// blank import links the export in.
package main

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	"github.com/WonderForgeLabs/gooey/hosts/packs/stocks/stockscore"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() { packrt.Register(stockscore.Impl) }

func main() {}
