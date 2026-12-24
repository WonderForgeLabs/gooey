// Package packrt is a pack's side of gooey:pack/functions@0.1.0
// (hosts/wit/deps/gooey-pack/pack.wit; docs/specs/2026-12-21-gooey-packs-wasm.md
// §8.3): describe, check and call over one registered implementation.
// It has no WebAssembly in it, so it tests natively; the export body in
// ../wit/exports/export_gooey_pack_functions converts the generated types
// and forwards here.
package packrt

import (
	"fmt"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
)

// Function is one function the pack defines, and where markup may call it.
type Function struct {
	Name         string
	Value, Event bool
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

// Value is one value crossing to or from the pack: text (Text) and int
// (Int), and, as a result only, image (Image: an encoded image file's
// bytes, kept as a string so that a Value stays comparable).
type Value struct {
	Kind  Kind
	Text  string
	Int   int64
	Image string
}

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
	// Call runs fn on its arguments' current text.
	Call func(fn string, args []string) (Value, error)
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
		Call: func(fn string, args []string) (Value, error) {
			s, err := p.Eval(fn, args)
			return Value{Kind: KindText, Text: s}, err
		},
	}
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

func listed(fn string) bool {
	for _, f := range impl.Functions {
		if f.Name == fn {
			return true
		}
	}
	return false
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
	switch {
	case !listed(fn) && err != nil:
		return &Error{Kind: UnknownFunction, Message: err.Error()}
	case !listed(fn):
		return &Error{Kind: UnknownFunction, Message: fmt.Sprintf("unknown function %q", fn)}
	case err != nil:
		return &Error{Kind: BadArguments, Message: err.Error()}
	}
	return nil
}

// Call runs fn on args. An unlisted fn is UnknownFunction with Check's
// message for it; an argument that is not text is BadArguments; an
// error from Impl.Call is Failed, and so is a result of a kind other
// than text, int or image, which the Value type does not carry.
func Call(fn string, args []Value) (Value, *Error) {
	if !listed(fn) {
		return Value{}, Check(fn, nil)
	}
	in := make([]string, len(args))
	for i, a := range args {
		if a.Kind != KindText {
			return Value{}, &Error{Kind: BadArguments,
				Message: fmt.Sprintf("argument %d is %s; this pack takes text", i+1, a.Kind)}
		}
		in[i] = a.Text
	}
	v, err := impl.Call(fn, in)
	if err != nil {
		return Value{}, &Error{Kind: Failed, Message: err.Error()}
	}
	if v.Kind != KindText && v.Kind != KindInt && v.Kind != KindImage {
		return Value{}, &Error{Kind: Failed, Message: fmt.Sprintf("packrt: kind %s is not carried", v.Kind)}
	}
	return v, nil
}
