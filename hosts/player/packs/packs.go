// Package packs is the player's view of gooey:host/packs
// (hosts/wit/packs.wit; docs/specs/2026-12-21-gooey-packs-wasm.md §5,
// §8.4): the WASM packages a document declares in <Gooey.Packages>, which
// the host loads and runs. It has no WebAssembly in it, so it tests
// natively; the wasip1 Host over the generated binding lives beside the
// player's run export.
package packs

import (
	"errors"

	"github.com/WonderForgeLabs/gooey/markup"
)

// Position is where markup may call a function, as bits.
type Position uint8

const (
	ValuePosition Position = 1 << 0
	EventPosition Position = 1 << 1
)

// Function is one function a pack defines.
type Function struct {
	Name      string
	Positions Position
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

// Value is one value crossing to or from a pack. Text is set for
// KindText only.
type Value struct {
	Kind Kind
	Text string
}

// FailureKind is a call-failure case.
type FailureKind uint8

const (
	FailPack FailureKind = iota
	FailTrapped
	FailOutOfFuel
	FailOutOfMemory
	FailNotLoaded
	FailTimedOut
	FailResultTooLarge
	FailDisabled
)

// Failure is why a check or call produced no value. Message is the
// case's payload: the pack's or host's text, or for FailNotLoaded the
// package's Id.
type Failure struct {
	Kind    FailureKind
	Message string
}

// Error is the spec's §4 call-time message for the failure.
func (f *Failure) Error() string {
	switch f.Kind {
	case FailTrapped:
		return "the pack trapped: " + f.Message
	case FailOutOfFuel:
		return "the pack ran past its fuel limit"
	case FailOutOfMemory:
		return "the pack ran past its memory limit"
	case FailTimedOut:
		return "the pack ran past its time limit"
	case FailNotLoaded:
		return `package "` + f.Message + `" is not loaded`
	}
	return f.Message
}

// LoadErrorKind is a load-error case.
type LoadErrorKind uint8

const (
	LoadRefused LoadErrorKind = iota
	LoadNotFound
	LoadDigestMismatch
	LoadForbiddenImport
	LoadInvalid
	LoadTrapped
)

// LoadError is why Load loaded nothing. Message is the case's payload
// (for LoadForbiddenImport the interface's name); Declared and Actual are
// set for LoadDigestMismatch only.
type LoadError struct {
	Kind                      LoadErrorKind
	Message, Declared, Actual string
}

// Error is the <message> of the spec's §5 player load error
// (`package "<id>" (<Source>): <message>`), less its source. For
// LoadDigestMismatch and LoadForbiddenImport, whose <message> opens with
// "<source> ", it is the text that follows that; for every other kind it
// is the whole <message>. Register composes the full error.
func (e *LoadError) Error() string {
	switch e.Kind {
	case LoadDigestMismatch:
		return "has digest " + e.Actual + "; the document says " + e.Declared
	case LoadForbiddenImport:
		return "imports " + e.Message + ", which this host does not grant a pack"
	case LoadTrapped:
		return "the pack trapped while starting: " + e.Message
	}
	return e.Message
}

// Host is gooey:host/packs: the host loads, checks and calls packs by
// their document Id.
type Host interface {
	Load(id, source, digest string) ([]Function, error) // *LoadError
	Check(id, fn string, args []Shape) error            // *Failure
	Call(id, fn string, args []Value) (Value, error)    // *Failure
}

var errNotBuilt = errors.New("packs: not built (plan Task 3)")

// Register loads each wasm entry of decls through h and registers its
// markup providers, and returns every package loaded this run, as first
// declared, for Context.LoadedPackages. dir is path.Dir of the document's
// name; a nil h loads nothing.
//
// Until plan Task 3 it registers nothing: decls with no wasm entry give
// an empty map, and any wasm entry is an error.
func Register(h Host, dir string, decls []markup.PackageDecl) (map[string]markup.PackageDecl, error) {
	for _, d := range decls {
		if d.Mode == "wasm" {
			return nil, errNotBuilt
		}
	}
	return map[string]markup.PackageDecl{}, nil
}
