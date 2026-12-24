//go:build wasip1

// Package export_wasi_cli_run is the player's wasi:cli/run export: the
// host calls Run once Go's runtime has started, and Gooey's whole loop
// runs inside it.
package export_wasi_cli_run

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/host"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	process "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_process"
	witTypes "go.bytecodealliance.org/pkg/wit/types"
)

const usage = "usage: player [--check | --snapshot COLSxROWS] /<file>"

// Run takes os.Args as [player, "/<file>"], [player, "--check",
// "/<file>"] or [player, "--snapshot", "<COLS>x<ROWS>", "/<file>"], where
// the path is in the player's file system (the host preopens the
// document's directory as /). It runs the document, with --check only
// loads it, and with --snapshot prints its first frame on stdout
// (load.Snapshot). It returns Err after printing the error on stderr.
// Every mode loads the document's WASM packages through the host's
// gooey:host/packs (witHost). A signal that ended the run exits with
// exitCode's 128 plus the signal's number, which Err (exit 1) cannot
// carry.
func Run() witTypes.Result[witTypes.Unit, witTypes.Unit] {
	err := run(os.Args[1:])
	if code := exitCode(err); code > 1 {
		os.Exit(code)
	}
	if err != nil {
		// Escaped: the error can carry a pack's or the host's text, and
		// stderr is a terminal the renderer does not stand in front of.
		fmt.Fprintln(os.Stderr, "gooey:", packs.EscapeControls(err.Error()))
		return witTypes.Err[witTypes.Unit, witTypes.Unit](witTypes.Unit{})
	}
	return witTypes.Ok[witTypes.Unit, witTypes.Unit](witTypes.Unit{})
}

func run(args []string) error {
	var mode, size string
	switch {
	case len(args) == 2 && args[0] == "--check":
		mode, args = args[0], args[1:]
	case len(args) == 3 && args[0] == "--snapshot":
		mode, size, args = args[0], args[1], args[2:]
	case len(args) != 1 || args[0] == "--check" || args[0] == "--snapshot":
		return errors.New(usage)
	}
	name, ok := strings.CutPrefix(args[0], "/")
	if !ok || !fs.ValidPath(name) || name == "." {
		return fmt.Errorf("%q is not a file path under /; %s", args[0], usage)
	}

	host.SetRunner(runProcess)
	fsys := os.DirFS("/")
	switch mode {
	case "--check":
		return load.Check(fsys, name, witHost{})
	case "--snapshot":
		cols, rows, err := load.ParseSize(size)
		if err != nil {
			return err
		}
		shot, err := load.Snapshot(fsys, name, witHost{}, cols, rows)
		if err != nil {
			return err
		}
		_, err = os.Stdout.WriteString(shot)
		return err
	}
	content, ctx, err := load.Document(fsys, name, nil, witHost{})
	if err != nil {
		return err
	}
	app := gooey.NewApp(content)
	// The App drains its own Dispatcher, so handler results go through
	// that one. The content is built inside app.Run, after this.
	ctx.Dispatcher = app.Dispatcher()
	return app.Run(context.Background())
}

// runProcess is the host.Runner over the host's gooey:host/process
// import.
func runProcess(dir string, argv []string) (int, error) {
	res := process.Run(dir, argv)
	if res.IsOk() {
		return int(res.Ok()), nil
	}
	e := res.Err()
	switch e.Tag() {
	case process.RunError_Refused:
		return 0, host.ErrNotGranted
	case process.RunError_BadRequest:
		return 0, fmt.Errorf("host: bad request: %s", e.BadRequest())
	case process.RunError_NotStarted:
		return 0, fmt.Errorf("host: not started: %s", e.NotStarted())
	}
	return 0, fmt.Errorf("host: run-error case %d", e.Tag())
}
