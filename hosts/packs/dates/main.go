//go:build wasip1

// Command dates is the WASM build of the dates pack: calendar arithmetic on yyyy-mm-dd dates
// (datescore). As in ../str, main is never called: the registration is in
// init, and the blank import links the export in.
package main

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/dates/datescore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() { packrt.Register(packrt.FromPure(datescore.Pack)) }

func main() {}
