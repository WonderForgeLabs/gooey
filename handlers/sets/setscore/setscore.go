// Package setscore is sets' logic as a pure.Pack
// (docs/specs/2026-12-21-gooey-packs-wasm.md §8.1): every load-time
// check in Check, every function body in Eval, no markup and no
// property handles. handlers/sets wraps it in computeds; hosts/packs
// builds the same Pack into a WebAssembly component.
//
// A "set" here is TEXT: names separated by spaces or commas. Nothing in
// this package knows what a name means, except that group names expand
// through gooey.AllowGroups.
package setscore

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// The pack's function names.
const (
	NameConcat  = "Concat"
	NameWithout = "Without"
	NameWhen    = "When"
	NameGroup   = "Group"
	NameHas     = "Has"
)

var allNames = []string{NameConcat, NameWithout, NameWhen, NameGroup, NameHas}

// AllNames lists every function the pack defines — its inventory, per
// docs/specs/2026-08-10-pack-distribution.md. The error text for an
// unknown function derives from this list, so the two cannot drift.
func AllNames() []string { return append([]string{}, allNames...) }

// Truthy values When accepts, beyond a non-empty set. A bound bool
// renders as "true"/"false" through Arg.String, and "false" is not empty,
// so without this a When on a bool would be permanently on — the bug this
// list exists to prevent.
var falsey = map[string]bool{"": true, "false": true, "0": true, "off": true, "no": true}

// Pack is sets' logic.
var Pack = pure.Pack{Names: AllNames(), Check: Check, Eval: Eval}

// Check is every load-time check for one call site.
func Check(fn string, args []pure.Arg) error {
	switch fn {
	case NameConcat:
		if len(args) < 1 {
			return fmt.Errorf("Concat takes at least one set, got %d", len(args))
		}
	case NameWithout:
		if len(args) < 2 {
			return fmt.Errorf("Without takes a set and at least one set to remove, got %d argument(s)", len(args))
		}
	case NameWhen:
		if len(args) < 2 {
			return fmt.Errorf("When takes a condition and at least one set, got %d argument(s)", len(args))
		}
	case NameGroup:
		if len(args) != 1 {
			return fmt.Errorf("Group takes 1 argument (the group name), got %d", len(args))
		}
		if a := args[0]; a.Literal {
			// A literal group name is resolvable at load time, so resolve
			// it there: an unknown one is a load error naming the
			// vocabulary, which is the bargain markup makes everywhere
			// else.
			if _, ok := gooey.AllowGroups()[a.Text]; !ok {
				return fmt.Errorf("unknown group %q; the groups are: %s",
					a.Text, strings.Join(GroupNames(), ", "))
			}
		}
	case NameHas:
		if len(args) != 2 {
			return fmt.Errorf("Has takes 2 arguments (the set and a name), got %d", len(args))
		}
	default:
		return fmt.Errorf("unknown function %q; sets provides: %s", fn, strings.Join(allNames, ", "))
	}
	return nil
}

// Eval runs fn on its arguments' current text. It is total for any
// arguments whose site passed Check.
func Eval(fn string, args []string) (string, error) {
	switch fn {
	case NameConcat:
		// The union: composition of a name set is union, because naming
		// more categories permits strictly more.
		var all []string
		for _, a := range args {
			all = append(all, expandSet(a)...)
		}
		return Canonical(all), nil
	case NameWithout:
		// The difference: everything in the first set that none of the
		// later ones names.
		drop := map[string]bool{}
		for _, a := range args[1:] {
			for _, n := range expandSet(a) {
				drop[n] = true
			}
		}
		var out []string
		for _, n := range expandSet(args[0]) {
			if !drop[n] {
				out = append(out, n)
			}
		}
		return Canonical(out), nil
	case NameWhen:
		// The union of the sets, or nothing, according to a condition.
		on := !falsey[strings.TrimSpace(strings.ToLower(args[0]))]
		if !on {
			return "", nil
		}
		var all []string
		for _, a := range args[1:] {
			all = append(all, expandSet(a)...)
		}
		return Canonical(all), nil
	case NameGroup:
		// The expansion comes from gooey.AllowGroups rather than from a
		// table here: a copy of the expansion would be a second
		// statement of the constants in gooey/allow.go, and the second
		// copy is the one that goes stale.
		return Canonical(gooey.AllowGroups()[args[0]]), nil
	case NameHas:
		// Set membership, rendered as "true"/"false" so it can drive a
		// Visibility or a bound bool the way any other text binding does.
		n := strings.TrimSpace(args[1])
		for _, e := range expandSet(args[0]) {
			if e == n {
				return "true", nil
			}
		}
		return "false", nil
	}
	return "", fmt.Errorf("unknown function %q; sets provides: %s", fn, strings.Join(allNames, ", "))
}

// GroupNames lists the group names Group accepts, sorted. Derived from
// gooey.AllowGroups for the same reason Group is.
func GroupNames() []string {
	g := gooey.AllowGroups()
	out := make([]string, 0, len(g))
	for n := range g {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Split reads a set: names separated by spaces or commas, in any order.
// Exported because the encoding is the pack's public contract — a
// consumer parsing an attribute this pack produced should split it the
// same way, and gooey.ParseAllow does.
func Split(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// expandSet reads a set the way the ALGEBRA must see it: Split, then
// every group name replaced by the names it stands for.
//
// # Why the algebra cannot use Split directly
//
// A group name is one token that means several. Split is the ENCODING
// contract — it mirrors gooey.ParseAllow and must keep doing so — but
// arithmetic over unexpanded tokens is arithmetic over the wrong set,
// and the failure is silent and open:
//
//	Without("All", "Start")  ->  Split("All") = ["All"]
//	                         ->  "Start" != "All", so nothing is removed
//	                         ->  "All"  ->  ParseAllow -> AllowAll ⊇ AllowStart
//
// A page that asked for "everything except Start" GRANTED Start, and
// Start is the category with a child-process argument behind it. That
// is the exact failure handlers/sets/README.md describes and that this
// PR closed for `sets:Group "All"` by making AllowGroups expand — the
// bare literal, which never passes through AllowGroups, was the half
// left open. TestTheAlgebraHoldsOverEveryGroup iterates AllowGroups()
// and so cannot see it.
//
// Expanding here rather than in Split is what keeps both true: a
// consumer splitting an attribute this pack produced still splits it
// the way ParseAllow does, and the operators still compute over the
// set the names actually denote.
//
// A group whose expansion is itself (None, or a future group of
// nameless bits — see gooey.AllowGroups) maps to itself, so this
// terminates and leaves those tokens alone. Found in review of #425.
func expandSet(s string) []string {
	names := Split(s)
	groups := gooey.AllowGroups()
	out := make([]string, 0, len(names))
	for _, n := range names {
		if g, ok := groups[n]; ok {
			out = append(out, g...)
			continue
		}
		out = append(out, n)
	}
	return out
}

// Canonical renders a set: deduplicated, ordered, single-space
// separated.
//
// One spelling per set matters more here than it looks. prop.Set does not
// compare values, but Composer's frozen sweep DOES compare the parsed
// Allow — and an unstable spelling would parse to the same Allow anyway,
// so the sweep would stay quiet. What an unstable spelling would actually
// break is the cache in components.Frozen, which compares TEXT to avoid
// re-parsing on every routed event: a set that reordered itself per
// evaluation would miss that cache on every pointer motion.
//
// Ordering is gooey.SortAllowNames — the vocabulary's own order, with
// names it does not know sorted after, alphabetically, so a set of names
// from some other consumer still canonicalizes rather than being lost.
func Canonical(names []string) string {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	gooey.SortAllowNames(out)
	return strings.Join(out, " ")
}
