// Package setscore is sets' logic as a pure.Pack
// (docs/specs/2026-12-21-gooey-packs-wasm.md §8.1). This file is a stub
// with one function that fails; plan Task 1 moves the logic here.
package setscore

import (
	"errors"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

var errNotBuilt = errors.New("setscore: not built (plan Task 1)")

// Pack is sets' logic.
var Pack = pure.Pack{
	Names: []string{"Stub"},
	Check: func(string, []pure.Arg) error { return errNotBuilt },
	Eval:  func(string, []string) (string, error) { return "", errNotBuilt },
}
