//go:build wasip1

// Command exec is the exec pack as a WebAssembly component exporting
// gooey:pack/functions@0.1.0 (../build.sh builds it): handlers/exec's Run,
// over the host's gooey:host/commands. Which commands there are, and what
// each runs, is the host's
// (docs/specs/2026-12-24-gooey-pack-grants.md); the pack only asks.
//
// The registration is in init, not main: a pack has no wasi:cli/run
// export, so the host never calls main. The blank import links the
// export in.
package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/exec/execcore"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
	commands "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/gooey_host_commands"
)

func check(fn string, args []pure.Arg) error {
	if fn != execcore.NameRun {
		return execcore.UnknownFunction(fn)
	}
	name, err := execcore.Command(args)
	if err != nil {
		return err
	}
	allowed := commands.Allowed()
	names := make([]string, len(allowed))
	for i, c := range allowed {
		names[i] = c.Name
	}
	call, err := execcore.Parse(args, execcore.Stdout, nil)
	if err != nil {
		return err
	}
	for _, c := range allowed {
		if c.Name != name {
			continue
		}
		if n := len(args) - call.Args; n > 0 && !c.TakesArguments {
			return execcore.TakesNone(name, n, " (its --allow does not end in ...)")
		}
		// A call carries values and not whether each was a literal, so a
		// value that reads as an option would be one. After a `--` none is.
		if call.Args < len(args) && !args[call.Args].Literal && args[call.Args-1].Text != "--" {
			return fmt.Errorf("command %q: write `--` before .%s, or its value could be read as an option", name, args[call.Args].Path)
		}
		return nil
	}
	return execcore.NotRegistered(name, names)
}

func run(_ string, args []string) (string, error) {
	literal := make([]pure.Arg, len(args))
	for i, a := range args {
		literal[i] = pure.Arg{Literal: true, Text: a}
	}
	call, err := execcore.Parse(literal, execcore.Stdout, nil)
	if err != nil {
		return "", err
	}
	r := commands.Run(call.Name, args[call.Args:], call.Capture == execcore.Combined)
	if r.IsErr() {
		return "", errors.New(r.Err())
	}
	got := r.Ok()
	// A result crosses to the host as UTF-8, and a program can write
	// anything.
	out := execcore.Output{
		Stdout: strings.ToValidUTF8(string(got.Stdout), "\uFFFD"),
		Stderr: strings.ToValidUTF8(string(got.Stderr), "\uFFFD"),
	}
	if got.Ended.IsErr() {
		out.Exit, out.Ended = -1, got.Ended.Err()
	} else {
		out.Exit = int(got.Ended.Ok())
	}
	return call.Deliver(out), nil
}

func init() {
	packrt.Register(packrt.EventsFromPure(pure.Pack{Names: execcore.Names(), Check: check, Eval: run}))
}

func main() {}
