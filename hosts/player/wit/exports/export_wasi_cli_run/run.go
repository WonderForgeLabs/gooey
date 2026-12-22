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
	"path"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/host"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/view"
	process "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_process"
	viewhost "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_view"
	witTypes "go.bytecodealliance.org/pkg/wit/types"
)

const usage = "usage: player [--check | --view] /<file>"

// Run takes os.Args as [player, "/<file>"], [player, "--check",
// "/<file>"] or [player, "--view", "/<file>"], where the path is in the
// player's file system (the host preopens the document's directory as /).
// It runs the document, with --check only loads it, and with --view runs
// it with a view loop (package view) on gooey:host/view when the host
// has a view attached. It returns Err after printing the error on
// stderr.
func Run() witTypes.Result[witTypes.Unit, witTypes.Unit] {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gooey:", err)
		return witTypes.Err[witTypes.Unit, witTypes.Unit](witTypes.Unit{})
	}
	return witTypes.Ok[witTypes.Unit, witTypes.Unit](witTypes.Unit{})
}

func run(args []string) error {
	var check, viewed bool
	if len(args) > 0 {
		switch args[0] {
		case "--check":
			check, args = true, args[1:]
		case "--view":
			viewed, args = true, args[1:]
		}
	}
	if len(args) != 1 {
		return errors.New(usage)
	}
	name, ok := strings.CutPrefix(args[0], "/")
	if !ok || !fs.ValidPath(name) || name == "." {
		return fmt.Errorf("%q is not a file path under /; %s", args[0], usage)
	}

	host.SetRunner(runProcess)
	fsys := os.DirFS("/")
	if check {
		return load.Check(fsys, name)
	}
	content, ctx, err := load.Document(fsys, name, nil)
	if err != nil {
		return err
	}
	app := gooey.NewApp(content)
	// The App drains its own Dispatcher, so handler results go through
	// that one. The content is built inside app.Run, after this.
	ctx.Dispatcher = app.Dispatcher()
	loopCtx, stop := context.WithCancel(context.Background())
	defer stop()
	if viewed && viewhost.Attached() {
		// A close event ends the App with Quit, as ctrl+c does, so Run
		// returns nil and the player exits 0.
		go view.Loop(loopCtx, app, ctx, path.Base(name), viewhost.Publish, viewhost.TakeInput)
	}
	err = app.Run(context.Background())
	if _, ok := errors.AsType[*gooey.SignalError](err); ok {
		return nil
	}
	return err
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
