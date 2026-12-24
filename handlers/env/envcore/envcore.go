// Package envcore is the env namespace's reads as pure functions over a
// Source: the logic the native provider (handlers/env) and the WASM pack
// (hosts/packs/env) share. What may be read is not decided here. The
// native provider's allowlist and the WASM host's grants each answer a
// name through the Source, so a pack holds logic and no policy
// (docs/specs/2026-12-21-packages-and-wasm-functions.md §6).
package envcore

import (
	"fmt"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// The functions a page reads the environment with.
const (
	NameGet   = "Get"
	NameNames = "Names"
)

// Names lists them, in AllNames' order.
func Names() []string { return []string{NameGet, NameNames} }

// Source is an environment, of which the page may read a part.
type Source interface {
	// Get is name's value, "" when it is not set. Its error, for a name
	// the page may not read, is shown to the page's author.
	Get(name string) (string, error)
	// Names is every name the page may read, sorted.
	Names() []string
}

// Check is the load-time checks of one call: the arity, that the
// variable's name is a literal, and that s lets the page read it. A name
// outside the grant is a load error and not an empty value, so a page
// that asks for a secret fails where its author sees it.
func Check(s Source, fn string, args []pure.Arg) error {
	switch fn {
	case NameGet:
		if len(args) != 1 && len(args) != 2 {
			return fmt.Errorf("Get takes the variable name and an optional fallback, got %d arguments", len(args))
		}
		if err := LiteralName(NameGet, args[0]); err != nil {
			return err
		}
		_, err := s.Get(args[0].Text)
		return err
	case NameNames:
		if len(args) != 0 {
			return fmt.Errorf("Names takes no arguments, got %d", len(args))
		}
		return nil
	}
	return fmt.Errorf("unknown function %q; env reads: %s", fn, strings.Join(Names(), ", "))
}

// LiteralName is the error for a variable's name that is not a backtick
// literal: whether the page may read it is decided when the page loads,
// and a bound name would move that to paint time.
func LiteralName(fn string, a pure.Arg) error {
	if a.Literal {
		return nil
	}
	return fmt.Errorf("%s takes a backtick literal variable name, not .%s — the allowlist is checked when the page loads, and a bound name would move that check to paint time", fn, a.Path)
}

// Pack is the namespace's reads over s.
func Pack(s Source) pure.Pack {
	return pure.Pack{
		Names: Names(),
		Check: func(fn string, args []pure.Arg) error { return Check(s, fn, args) },
		Eval: func(fn string, args []string) (string, error) {
			if fn == NameNames {
				return strings.Join(s.Names(), ", "), nil
			}
			v, err := s.Get(args[0])
			if err == nil && v == "" && len(args) == 2 {
				v = args[1]
			}
			return v, err
		},
	}
}
