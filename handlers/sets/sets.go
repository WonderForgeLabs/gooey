// Package sethandlers is the set namespace: composition for the
// name-set attributes markup has grown, of which <Frozen Allow> is the
// first.
//
//	<Gooey xmlns:sets="gooey.dev/handlers/sets">
//	  <Frozen Allow="{{sets:Concat `Hover` `Nav` .Selected}}">
//
// Every function here is a value: it has no effect, it returns a string,
// and it is registered on the pull side only —
//
//	markup.RegisterValues(sethandlers.URI, sethandlers.New())
//
// so writing {{sets:Concat …}} on a Click attribute is a load error, in
// the same voice as writing {{net:Get .Url}} in a Text.
//
// # A set is TEXT, and that is the design
//
// A "set" here is a string of names separated by spaces or commas.
// Nothing in this package knows what a name means. That is what lets it
// stay a value provider — markup.ValueProvider hands back a
// *prop.Property[string], the same handle {{.Path}} produces — and it is
// what lets a set be composed out of literals and bound paths in one
// interpolation with no new binding machinery, no new Kind, and no
// viewmodel holding a framework type.
//
// The cost is that a typo is not a load error here; it is a load error
// where the set is CONSUMED (markup's <Frozen> checks a literal Allow) or
// a fail-closed value at runtime. Pushing validation to the consumer is
// deliberate: this pack is generic, and a pack that validated against one
// consumer's vocabulary could never serve a second one.
//
// # Every function is a computed, and that is the whole design
//
// Each function returns prop.NewComputed over its argument handles. The
// Gets therefore run inside an evaluation, which is what makes them
// subscriptions rather than reads (prop/prop.go's recordRead). For
// <Frozen Allow> that chain matters end to end: the Composer's frozen
// observer calls FrozenAllow(), which Gets the attribute's handle, which
// is this computed, which Gets its arguments — so a Set on .Selected
// re-routes input in the frame it happens, with nothing subscribing to
// anything by name.
//
// The corollary is the trap the whole repo shares: an argument read
// behind a branch drops out of the dependency set on the frames where the
// branch does not run. purenative.Values reads all of a call's arguments
// unconditionally, before Eval decides anything, and When is the one where
// that is load-bearing rather than incidental.
//
// # No nesting, same as everywhere
//
// The pipeline grammar has no nesting, so {{sets:Concat sets:Group `Text`
// .X}} does not parse. Group therefore exists as a one-call convenience
// rather than a composable stage, and the ordinary way to spell a group
// is to write its name — `Text` is already a name <Frozen Allow>
// understands. See docs/specs/2026-08-10-pipeline-grammar-v2.md and
// issue #99.
package sethandlers

import (
	"github.com/WonderForgeLabs/gooey/handlers/pure/purenative"
	"github.com/WonderForgeLabs/gooey/handlers/sets/setscore"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// URI is the namespace URI markup declares to reach this provider.
const URI = "gooey.dev/handlers/sets"

// The pack's function names.
const (
	NameConcat  = setscore.NameConcat
	NameWithout = setscore.NameWithout
	NameWhen    = setscore.NameWhen
	NameGroup   = setscore.NameGroup
	NameHas     = setscore.NameHas
)

// AllNames lists every function the pack defines — its inventory, per
// docs/specs/2026-08-10-pack-distribution.md. The error text for an
// unknown function derives from this list, so the two cannot drift.
func AllNames() []string { return setscore.AllNames() }

// Provider implements markup.ValueProvider for the sets namespace. It
// holds no state and needs no configuration: a pure-function pack has
// nothing to grant beyond its own existence, which is why New takes no
// arguments and why there is no writable variant.
type Provider struct{}

// New builds the provider. Register it with markup.RegisterValues.
func New() *Provider { return &Provider{} }

var values = purenative.Values(setscore.Pack)

// NewValue resolves one {{sets:…}} expression at load time. The logic is
// setscore.Pack's; purenative wraps it in one computed that reads every
// argument first.
func (p *Provider) NewValue(c *markup.Call) (*prop.Property[string], error) {
	return values.NewValue(c)
}

// GroupNames lists the group names Group accepts, sorted. Derived from
// gooey.AllowGroups for the same reason Group is.
func GroupNames() []string { return setscore.GroupNames() }

// Split reads a set: names separated by spaces or commas, in any order.
// Exported because the encoding is the pack's public contract — a
// consumer parsing an attribute this pack produced should split it the
// same way, and gooey.ParseAllow does.
func Split(s string) []string { return setscore.Split(s) }

// Canonical renders a set: deduplicated, ordered, single-space
// separated, in gooey.SortAllowNames' order.
func Canonical(names []string) string { return setscore.Canonical(names) }
