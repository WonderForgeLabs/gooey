// Package pure is the shape of a pack's logic as pure functions on text:
// no markup, no property handles. The native provider wraps a Pack in
// computeds (handlers/pure/purenative), and hosts/packs builds the same
// Pack into a WebAssembly component
// (docs/specs/2026-12-21-gooey-packs-wasm.md §8.1).
package pure

// Arg is one argument as the document wrote it.
type Arg struct {
	Literal bool   // a backtick literal
	Text    string // the literal's text; "" for a bound argument
	Path    string // the bound path, without its dot; "" for a literal
}

// Pack is a pack's logic.
type Pack struct {
	// Names is the inventory, in AllNames' order.
	Names []string
	// Check is every load-time check for one call site: arity,
	// literal-only arguments, literal values, unknown functions.
	Check func(fn string, args []Arg) error
	// Eval runs fn on its arguments' current text. Total for any
	// arguments whose site passed Check.
	Eval func(fn string, args []string) (string, error)
}
