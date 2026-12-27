//go:build wasip1

// Command hello is a pack of two functions, in Go: ../../functions has the
// same pack in other languages, and its build.sh builds this one with them.
// As in ../str, main is never called: the registration is in init, and the
// blank import links the export in.
package main

import (
	"errors"
	"slices"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	_ "github.com/WonderForgeLabs/gooey/hosts/packs/wit/exports/wit_exports"
)

func init() {
	packrt.Register(packrt.Impl{
		Functions: []packrt.Function{
			{Name: "Greet", Value: true, Event: true},
			{Name: "Reverse", Value: true, Event: true},
		},
		Check: check,
		Call:  call,
	})
}

// check has no word on a name that is not in Functions: packrt answers
// unknown-function for one.
func check(fn string, args []pure.Arg) error {
	if len(args) != 1 {
		return errors.New(fn + " takes 1 argument")
	}
	return nil
}

func call(fn string, args []packrt.Value) (packrt.Value, error) {
	// check has seen to it, for a host that asked it.
	if len(args) != 1 {
		return packrt.Value{}, errors.New(fn + " takes 1 argument")
	}
	text := packrt.Texts(args)[0]
	if fn == "Reverse" {
		letters := []rune(text)
		slices.Reverse(letters)
		text = string(letters)
	} else {
		text = "Hello " + text + ", from Go"
	}
	return packrt.Value{Kind: packrt.KindText, Text: text}, nil
}

func main() {}
