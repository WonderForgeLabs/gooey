//go:build wasip1

// Command env is the env pack as a WebAssembly component exporting
// gooey:pack/functions@0.1.0 (../build.sh builds it): the reads of
// handlers/env, over the host's gooey:host/environment. The host decides
// which variables this pack may read, name by name
// (docs/specs/2026-12-24-gooey-pack-grants.md); the pack only asks.
//
// The registration is in init, not main: a pack has no wasi:cli/run
// export, so the host never calls main. The blank import links the
// export in.
package main

import (
	"errors"

	"github.com/WonderForgeLabs/gooey/handlers/env/envcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
	environment "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/gooey_host_environment"
)

// hostEnv is envcore.Source over the host's import.
type hostEnv struct{}

func (hostEnv) Get(name string) (string, error) {
	r := environment.Get(name)
	if r.IsErr() {
		return "", errors.New(r.Err())
	}
	if v := r.Ok(); v.IsSome() {
		return v.Some(), nil
	}
	return "", nil
}

func (hostEnv) Names() []string { return environment.Names() }

func init() { packrt.Register(packrt.FromPure(envcore.Pack(hostEnv{}))) }

func main() {}
