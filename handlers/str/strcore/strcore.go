// Package strcore is str's logic as a pure.Pack
// (docs/specs/2026-12-21-gooey-packs-wasm.md §8.1): every load-time
// check in Check, every function body in Eval, no markup and no
// property handles. handlers/str wraps it in computeds; hosts/packs
// builds the same Pack into a WebAssembly component.
package strcore

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/render"
)

// The pack's function names.
const (
	NameUpper    = "Upper"
	NameLower    = "Lower"
	NameTrim     = "Trim"
	NameReplace  = "Replace"
	NameJoin     = "Join"
	NameDefault  = "Default"
	NamePad      = "Pad"
	NameTruncate = "Truncate"
)

var allNames = []string{
	NameUpper, NameLower, NameTrim, NameReplace,
	NameJoin, NameDefault, NamePad, NameTruncate,
}

// AllNames lists every function the pack defines — its inventory, per
// docs/specs/2026-08-10-pack-distribution.md. The error text for an
// unknown function derives from this list, so the two cannot drift.
func AllNames() []string { return append([]string{}, allNames...) }

// Ellipsis is what Truncate appends when it cuts. It counts toward the
// requested width, so a truncated result is never wider than asked.
const Ellipsis = "…"

// Pack is str's logic.
var Pack = pure.Pack{Names: AllNames(), Check: Check, Eval: Eval}

// Check is every load-time check for one call site.
func Check(fn string, args []pure.Arg) error {
	switch fn {
	case NameUpper, NameLower, NameTrim:
		if len(args) != 1 {
			return fmt.Errorf("%s takes 1 argument, got %d", fn, len(args))
		}
	case NameReplace:
		if len(args) != 3 {
			return fmt.Errorf("Replace takes 3 arguments (the text, the old substring, the new one), got %d", len(args))
		}
	case NameJoin:
		if len(args) < 2 {
			return fmt.Errorf("Join takes a separator and at least one value, got %d argument(s)", len(args))
		}
	case NameDefault:
		if len(args) != 2 {
			return fmt.Errorf("Default takes 2 arguments (the value and its fallback), got %d", len(args))
		}
	case NamePad, NameTruncate:
		// A width is layout configuration, and the house rule (pipeline
		// grammar v2, "Bound operands") is that configuration is
		// resolved when the page loads: it must be a backtick literal.
		if len(args) != 2 {
			return fmt.Errorf("%s takes 2 arguments (the text and a width), got %d", fn, len(args))
		}
		w := args[1]
		if !w.Literal {
			return fmt.Errorf("%s width must be a backtick literal, not .%s — a width is load-time configuration, resolved when the page loads", fn, w.Path)
		}
		_, err := parseWidth(fn, w.Text)
		return err
	default:
		return fmt.Errorf("unknown function %q; str provides: %s", fn, strings.Join(allNames, ", "))
	}
	return nil
}

// parseWidth reads the width operand shared by Pad and Truncate.
func parseWidth(fn, text string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return 0, fmt.Errorf("%s width `%s` is not an integer", fn, text)
	}
	if n < 1 {
		return 0, fmt.Errorf("%s width must be at least 1, got %d", fn, n)
	}
	return n, nil
}

// Eval runs fn on its arguments' current text. It is total for any
// arguments whose site passed Check.
func Eval(fn string, args []string) (string, error) {
	switch fn {
	case NameUpper:
		return strings.ToUpper(args[0]), nil
	case NameLower:
		return strings.ToLower(args[0]), nil
	case NameTrim:
		return strings.TrimSpace(args[0]), nil
	case NameReplace:
		return strings.ReplaceAll(args[0], args[1], args[2]), nil
	case NameJoin:
		return strings.Join(args[1:], args[0]), nil
	case NameDefault:
		if args[0] == "" {
			return args[1], nil
		}
		return args[0], nil
	case NamePad, NameTruncate:
		n, err := parseWidth(fn, args[1])
		if err != nil {
			return "", err
		}
		if fn == NamePad {
			return pad(args[0], n), nil
		}
		return truncate(args[0], n), nil
	}
	return "", fmt.Errorf("unknown function %q; str provides: %s", fn, strings.Join(allNames, ", "))
}

// pad right-pads to n CELLS. Text already at or over the width is
// returned unchanged — padding never truncates; Truncate does that.
//
// This counted bytes once, then runes, and the comment explaining the
// rune version gave the reason for the column version: "the terminal
// counts cells". It does, and a rune is not one — a CJK name padded to
// 12 runes is 24 cells and pushes the column beside it off the row.
func pad(s string, n int) string {
	if d := n - render.StringWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// truncate cuts to n CELLS, spending the last one on the ellipsis when
// it actually cuts, so the result is never wider than n.
//
// It can come back one cell SHORT of n, when the cut falls in the middle
// of a two-cell glyph and the ellipsis cannot fill the gap alone. That
// is the honest answer: the alternative is emitting half a glyph.
//
// parseWidth rejects n < 1, so the n-1 below is never negative.
func truncate(s string, n int) string {
	if render.StringWidth(s) <= n {
		return s
	}
	if n == 1 {
		return Ellipsis
	}
	return render.ClipCols(s, n-1) + Ellipsis
}
