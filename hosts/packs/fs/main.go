//go:build wasip1

// Command fs is the fs pack as a WebAssembly component exporting
// gooey:pack/functions@0.1.0 (../build.sh builds it): the reads of
// handlers/fs, over the one directory the host lets this pack read
// (docs/specs/2026-12-24-gooey-pack-grants.md). WASI holds the pack to
// that directory; nothing here does.
//
// The registration is in init, not main: a pack has no wasi:cli/run
// export, so the host never calls main. The blank import links the
// export in.
package main

import (
	"errors"
	"os"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/fs/fscore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
	files "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/gooey_host_files"
)

func run(fn string, args []string) (string, error) {
	root := files.Root()
	if root.IsErr() {
		return "", errors.New(root.Err())
	}
	f := fscore.Files{FS: os.DirFS(root.Ok()), MaxRead: fscore.DefaultMaxRead}
	// A result crosses to the host as UTF-8, and a file can hold anything.
	return strings.ToValidUTF8(f.Run(fn, args[0]), "\uFFFD"), nil
}

func init() {
	packrt.Register(packrt.EventsFromPure(pure.Pack{Names: fscore.Names(), Check: fscore.Check, Eval: run}))
}

func main() {}
