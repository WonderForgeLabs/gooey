// Package strhandlers is the string namespace: the pure-function half
// of the value-namespace mechanism.
//
//	<Gooey xmlns:str="gooey.dev/handlers/str">
//	  <Text>{{str:Upper .User}}</Text>
//	  <Text>{{str:Pad .Name `12`}}{{str:Truncate .Note `40`}}</Text>
//
// Every function here is a value: it has no effect, it returns a
// string, and it is registered on the pull side only —
//
//	markup.RegisterValues(strhandlers.URI, strhandlers.New())
//
// so writing {{str:Upper .X}} on a Click attribute is a load error, in
// the same voice as writing {{net:Get .Url}} in a Text.
//
// # Why this is not a value converter (yet)
//
// docs/specs/2026-08-10-pipeline-grammar-v2.md reserves pipe stages for
// binding converters — {{.Bytes | human | pad 8}} — under issue #99.
// This pack deliberately does NOT invent that syntax. It occupies the
// call form the grammar already has, which means it also inherits that
// grammar's one real limitation: there is no nesting, so
// {{str:Upper env:Get `USER`}} does not parse. Compose in Go, or wait
// for #99. The overlap between str:Default here and env:Get's optional
// fallback argument is the visible cost of that gap, and it is recorded
// rather than hidden.
//
// # Every function is a computed, and that is the whole design
//
// Each function returns prop.NewComputed over its argument handles. The
// Gets therefore run inside an evaluation, which is what makes them
// subscriptions rather than reads (prop/prop.go's recordRead), so
// {{str:Upper .User}} repaints exactly the components that display it,
// only when .User changes. Nothing in this package tracks anything.
//
// The corollary is the trap the whole repo shares: an argument read
// behind a branch drops out of the dependency set on the frames where
// the branch does not run. purenative.Values reads all of a call's
// arguments unconditionally, before Eval decides anything, and Default is
// the one where that is load-bearing rather than incidental.
package strhandlers

import (
	"github.com/WonderForgeLabs/gooey/handlers/pure/purenative"
	"github.com/WonderForgeLabs/gooey/handlers/str/strcore"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// URI is the namespace URI markup declares to reach this provider.
const URI = "gooey.dev/handlers/str"

// The pack's function names.
const (
	NameUpper    = strcore.NameUpper
	NameLower    = strcore.NameLower
	NameTrim     = strcore.NameTrim
	NameReplace  = strcore.NameReplace
	NameJoin     = strcore.NameJoin
	NameDefault  = strcore.NameDefault
	NamePad      = strcore.NamePad
	NameTruncate = strcore.NameTruncate
)

// AllNames lists every function the pack defines — its inventory, per
// docs/specs/2026-08-10-pack-distribution.md. The error text for an
// unknown function derives from this list, so the two cannot drift.
func AllNames() []string { return strcore.AllNames() }

// Ellipsis is what Truncate appends when it cuts. It counts toward the
// requested width, so a truncated result is never wider than asked.
const Ellipsis = strcore.Ellipsis

// Provider implements markup.ValueProvider for the str namespace. It
// holds no state and needs no configuration: a pure-function pack has
// nothing to grant beyond its own existence, which is why New takes no
// arguments and why there is no writable variant.
type Provider struct{}

// New builds the provider. Register it with markup.RegisterValues.
func New() *Provider { return &Provider{} }

var values = purenative.Values(strcore.Pack)

// NewValue resolves one {{str:…}} expression at load time. The logic is
// strcore.Pack's; purenative wraps it in one computed that reads every
// argument first.
func (p *Provider) NewValue(c *markup.Call) (*prop.Property[string], error) {
	return values.NewValue(c)
}
