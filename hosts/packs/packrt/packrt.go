// Package packrt is a pack's side of gooey:pack/functions@0.1.0 and
// gooey:pack/signatures@0.1.0 (hosts/wit/deps/gooey-pack/pack.wit;
// docs/specs/2026-12-21-gooey-packs-wasm.md §8.3): describe, signatures,
// check and call over one registered implementation. It has no
// WebAssembly in it, so it tests natively; the export bodies in
// ../wit/exports convert the generated types and forward here.
package packrt

import (
	"fmt"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// Function is one function the pack defines, and where markup may call it.
type Function struct {
	Name         string
	Value, Event bool
	// Types is what it takes and gives; nil takes text and gives any
	// kind.
	Types *Types
}

// Types is a function's signature. The last of Parameters is also the
// kind of every argument after it.
type Types struct {
	Parameters []Kind
	Returns    Kind
}

// parameter is the kind argument i crosses as.
func (f Function) parameter(i int) Kind {
	if f.Types == nil || len(f.Types.Parameters) == 0 {
		return KindText
	}
	return f.Types.Parameters[min(i, len(f.Types.Parameters)-1)]
}

// Shape is one argument at load: a literal's text (Literal true), or a
// bound path without its dot.
type Shape struct {
	Literal bool
	Text    string
}

// Kind is a value's WIT case, in the WIT's order.
type Kind uint8

const (
	KindText Kind = iota
	KindInt
	KindBoolean
	KindFloat
	KindDuration
	KindColor
	KindJSON
	KindImage
)

var kindNames = [...]string{"text", "int", "boolean", "float", "duration", "color", "json", "image"}

// String is the kind's WIT case name.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// Value is one value crossing to or from the pack. Its Kind says which
// field holds it.
type Value struct {
	Kind Kind
	// Text is a text, a JSON document, or an encoded image's bytes.
	Text string
	// Int is an int, or a duration in nanoseconds.
	Int   int64
	Bool  bool
	Float float64
	Color Color
}

// Color is an RGB color, or with Set false the terminal's default.
type Color struct {
	Set     bool
	R, G, B uint8
}

// Text is s as a Value.
func Text(s string) Value { return Value{Kind: KindText, Text: s} }

// JSON is s, a JSON document, as a Value: how a list or a record crosses.
func JSON(s string) Value { return Value{Kind: KindJSON, Text: s} }

// ErrorKind is a call-error case, in the WIT's order.
type ErrorKind uint8

const (
	UnknownFunction ErrorKind = iota
	BadArguments
	Failed
)

// Error is why the pack produced no value. Message is shown as written.
type Error struct {
	Kind    ErrorKind
	Message string
}

func (e *Error) Error() string { return e.Message }

// Impl is a pack's implementation.
type Impl struct {
	// Functions is the inventory, at least one.
	Functions []Function
	// Check is every load-time check for one call site.
	Check func(fn string, args []pure.Arg) error
	// Call runs fn on its arguments' current values, each of the kind
	// fn's Types say.
	Call func(fn string, args []Value) (Value, error)
}

// FromPure is p as an Impl: every name a value function, and Call
// returning Eval's text.
func FromPure(p pure.Pack) Impl {
	return fromPure(p, Function{Value: true})
}

// EventsFromPure is FromPure with every name an event function: for a
// pack whose functions wait, for a file or a server.
func EventsFromPure(p pure.Pack) Impl {
	return fromPure(p, Function{Event: true})
}

func fromPure(p pure.Pack, at Function) Impl {
	fns := make([]Function, len(p.Names))
	for i, n := range p.Names {
		at.Name = n
		fns[i] = at
	}
	return Impl{
		Functions: fns,
		Check:     p.Check,
		Call: func(fn string, args []Value) (Value, error) {
			s, err := p.Eval(fn, Texts(args))
			return Text(s), err
		},
	}
}

// Texts is the text of each of args.
func Texts(args []Value) []string {
	texts := make([]string, len(args))
	for i, a := range args {
		texts[i] = a.Text
	}
	return texts
}

var impl Impl

// Register makes i the pack's implementation. It panics on an Impl with
// no function: a pack must describe at least one.
func Register(i Impl) {
	if len(i.Functions) == 0 {
		panic("packrt: Register of an Impl with no function")
	}
	impl = i
}

// Describe is the registered inventory, in its order.
func Describe() []Function { return impl.Functions }

func find(fn string) (Function, bool) {
	for _, f := range impl.Functions {
		if f.Name == fn {
			return f, true
		}
	}
	return Function{}, false
}

// Check runs Impl.Check for one call site. Its error is BadArguments for
// a listed function; for an unlisted one it is UnknownFunction, with
// Impl.Check's message, or `unknown function "<fn>"` when Impl.Check
// passed it.
func Check(fn string, args []Shape) *Error {
	in := make([]pure.Arg, len(args))
	for i, a := range args {
		if a.Literal {
			in[i] = pure.Arg{Literal: true, Text: a.Text}
		} else {
			in[i] = pure.Arg{Path: a.Text}
		}
	}
	err := impl.Check(fn, in)
	_, listed := find(fn)
	switch {
	case !listed && err != nil:
		return &Error{Kind: UnknownFunction, Message: err.Error()}
	case !listed:
		return &Error{Kind: UnknownFunction, Message: fmt.Sprintf("unknown function %q", fn)}
	case err != nil:
		return &Error{Kind: BadArguments, Message: err.Error()}
	}
	return nil
}

// Call runs fn on args. An unlisted fn is UnknownFunction with Check's
// message for it; an argument of another kind than fn's Types say is
// BadArguments; an error from Impl.Call is Failed.
func Call(fn string, args []Value) (Value, *Error) {
	f, ok := find(fn)
	if !ok {
		return Value{}, Check(fn, nil)
	}
	for i, a := range args {
		if want := f.parameter(i); a.Kind != want {
			return Value{}, &Error{Kind: BadArguments,
				Message: fmt.Sprintf("argument %d is %s; %s takes %s", i+1, a.Kind, fn, want)}
		}
	}
	v, err := impl.Call(fn, args)
	if err != nil {
		return Value{}, &Error{Kind: Failed, Message: err.Error()}
	}
	return v, nil
}
