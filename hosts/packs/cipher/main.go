//go:build wasip1

// Command cipher is the WASM build of the cipher pack: toy codes, for fun and not for secrets
// (ciphercore). As in ../str, main is never called: the registration is in
// init, and the blank import links the export in.
package main

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/cipher/ciphercore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() { packrt.Register(packrt.FromPure(ciphercore.Pack)) }

func main() {}
