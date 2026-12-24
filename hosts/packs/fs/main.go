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
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
	files "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/gooey_host_files"
)

func run(fn string, args []packrt.Value) (packrt.Value, error) {
	root := files.Root()
	if root.IsErr() {
		return packrt.Value{}, errors.New(root.Err())
	}
	f := fscore.Files{FS: os.DirFS(root.Ok()), MaxRead: fscore.DefaultMaxRead}
	// A result crosses to the host as UTF-8, and a file can hold anything.
	s := strings.ToValidUTF8(f.Run(fn, args[0].Text), "\uFFFD")
	if fn == fscore.NameRead {
		return packrt.Text(s), nil
	}
	// The others give JSON, which starts with no "ERROR: ".
	if why, failed := strings.CutPrefix(s, "ERROR: "); failed {
		return packrt.Value{}, errors.New(why)
	}
	return packrt.JSON(s), nil
}

func init() {
	var fns []packrt.Function
	for _, name := range fscore.Names() {
		types := packrt.Types{Parameters: []packrt.Kind{packrt.KindText}, Returns: packrt.KindJSON}
		if name == fscore.NameRead {
			types.Returns = packrt.KindText
		}
		fns = append(fns, packrt.Function{Name: name, Event: true, Types: &types})
	}
	packrt.Register(packrt.Impl{Functions: fns, Check: fscore.Check, Call: run})
}

func main() {}
