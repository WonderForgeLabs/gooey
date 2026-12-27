//go:build wasip1

// Package export_wasi_cli_run is the player's wasi:cli/run export: the
// host calls Run once Go's runtime has started, and Gooey's whole loop
// runs inside it.
package export_wasi_cli_run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/host"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/hosts/player/view"
	process "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_process"
	terminalhost "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_terminal"
	viewhost "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_view"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/term"
	witTypes "go.bytecodealliance.org/pkg/wit/types"
)

const usage = "usage: player [--check | --view [--render=cells|desktop] | --snapshot COLSxROWS | --wants | --packages] /<file>"

// Run takes os.Args as [player, "/<file>"], [player, "--check",
// "/<file>"], [player, "--view", "/<file>"] or [player, "--snapshot",
// "<COLS>x<ROWS>", "/<file>"], [player, "--wants", "/<file>"], or [player,
// "--packages", "/<file>"], where the path is in the player's file
// system (the host preopens the document's directory as /). It runs the
// document (view.Run), with --check only loads it, with --view runs it
// with a view loop on gooey:host/view when the host has a view attached
// (a --render after --view is used in place of the document's own Render),
// with --snapshot prints its first frame on stdout (load.Snapshot), and
// with --wants prints what its packages ask for (load.Wants) and with
// --packages which they are (load.Packages), and both load nothing. Every
// other mode loads the document's WASM packages through the host's
// gooey:host/packs (witHost). It returns Err, the exit code 1, after
// printing the error on stderr. A signal that ended the run exits with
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
	var mode, size, render string
	if len(args) == 3 && args[0] == "--view" {
		v, ok := strings.CutPrefix(args[1], "--render=")
		if !ok || v != markup.RenderCells && v != markup.RenderDesktop {
			return errors.New(usage)
		}
		render, args = v, []string{args[0], args[2]}
	}
	switch {
	case len(args) == 2 && (args[0] == "--check" || args[0] == "--view" || args[0] == "--wants" || args[0] == "--packages"):
		mode, args = args[0], args[1:]
	case len(args) == 3 && args[0] == "--snapshot":
		mode, size, args = args[0], args[1], args[2:]
	case len(args) != 1 || args[0] == "--check" || args[0] == "--view" || args[0] == "--snapshot" || args[0] == "--wants" || args[0] == "--packages":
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
	case "--wants", "--packages":
		of := load.Wants
		if mode == "--packages" {
			of = load.Packages
		}
		out, err := of(fsys, name)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(out)
		return err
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
	var link *view.Link
	if mode == "--view" && viewhost.Attached() {
		link = &view.Link{Publish: viewhost.Publish, Take: viewhost.TakeInput, Render: render}
	}
	if link == nil {
		// In a window the size comes with the view's resize events.
		term.SetSizeSource(terminalSize)
	}
	// nil after a close or the App's quit (exit 0); a *gooey.SignalError
	// after a signal (exitCode); a document that fails to load is an
	// error (exit 1).
	// The probe reads what the host found out about its terminal
	// (term/term_wasip1.go).
	return view.Run(fsys, name, witHost{}, link, gooey.WithCapabilityProbe())
}

// terminalSize is the term.SetSizeSource source over the host's
// gooey:host/terminal import.
func terminalSize() (cols, rows int, ok bool) {
	size := terminalhost.Size()
	if size.IsNone() {
		return 0, 0, false
	}
	d := size.Some()
	return int(d.Cols), int(d.Rows), true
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
