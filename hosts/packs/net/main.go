//go:build wasip1

// Command net is the net pack as a WebAssembly component exporting
// gooey:pack/functions@0.1.0 (../build.sh builds it): handlers/net's Get,
// over wasi:http. The host decides which origins this pack may reach,
// request by request (docs/specs/2026-12-24-gooey-pack-grants.md); the pack
// only asks.
//
// The registration is in init, not main: a pack has no wasi:cli/run
// export, so the host never calls main. The blank import links the
// export in.
package main

import (
	"net/http"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/net/netcore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	"github.com/WonderForgeLabs/gooey/hosts/packs/wasihttp"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func run(_ string, args []string) (string, error) {
	c := netcore.Client{
		HTTP:    &http.Client{Transport: wasihttp.Transport{}, Timeout: netcore.Timeout},
		MaxBody: netcore.DefaultMaxBody,
	}
	// A result crosses to the host as UTF-8, and a body can hold anything.
	return strings.ToValidUTF8(c.Get(args[0]), "\uFFFD"), nil
}

func init() {
	packrt.Register(packrt.EventsFromPure(pure.Pack{Names: netcore.Names(), Check: netcore.Check, Eval: run}))
}

func main() {}
