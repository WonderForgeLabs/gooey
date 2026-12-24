//go:build wasip1

// Command player is Gooey's core as a WebAssembly component: it runs a
// markup-only .gooey document inside a host that implements the
// gooey:host world (../wit). build.sh builds it with componentize-go.
//
// main is empty on purpose. In a component, Go's runtime starts and then
// the host calls the wasi:cli/run export, export_wasi_cli_run.Run, which
// runs the document. The blank import links that export in.
package main

import _ "github.com/WonderForgeLabs/gooey/hosts/player/wit/exports/wit_exports"

func main() {}
