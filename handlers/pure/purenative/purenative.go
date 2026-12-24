// Package purenative adapts a pure.Pack to markup's value providers
// (docs/specs/2026-12-21-gooey-packs-wasm.md §8.2).
package purenative

import (
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// Values is the provider for p. Each call is one computed that reads
// every argument before it runs Eval, so each argument is a subscription
// on every evaluation.
func Values(p pure.Pack) markup.ValueProvider { return provider{p} }

type provider struct{ pack pure.Pack }

// NewValue resolves one call at load time.
func (v provider) NewValue(c *markup.Call) (*prop.Property[string], error) {
	args := make([]pure.Arg, len(c.Args))
	for i, a := range c.Args {
		if a.IsLiteral() {
			args[i] = pure.Arg{Literal: true, Text: a.String()}
		} else {
			args[i] = pure.Arg{Path: a.Path}
		}
	}
	if err := v.pack.Check(c.Fn, args); err != nil {
		return nil, err
	}
	fn, prefix, srcs := c.Fn, c.Prefix, c.Args
	return prop.NewComputed(func() string {
		texts := make([]string, len(srcs))
		for i, a := range srcs {
			texts[i] = a.String()
		}
		out, err := v.pack.Eval(fn, texts)
		if err != nil {
			return "ERROR: " + prefix + ":" + fn + ": " + err.Error()
		}
		return out
	}), nil
}
