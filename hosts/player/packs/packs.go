// Package packs is the player's view of gooey:host/packs
// (hosts/wit/packs.wit; docs/specs/2026-12-21-gooey-packs-wasm.md §5,
// §8.4): the WASM packages a document declares in <Gooey.Packages>, which
// the host loads and runs. It has no WebAssembly in it, so it tests
// natively; the wasip1 Host over the generated binding lives beside the
// player's run export.
package packs

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/WonderForgeLabs/gooey/hosts/player/internal/escape"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/render"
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
	// Types is nil for a function whose pack does not say.
	Types *Types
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

// Value is one value crossing to or from a pack. Its Kind says which
// field holds it.
type Value struct {
	Kind Kind
	// Text is a text, a JSON document, or an encoded image's bytes.
	Text string
	// Int is an int, or a duration in nanoseconds.
	Int   int64
	Bool  bool
	Float float64
	Color render.Color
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
	FailBusy
)

// Failure is why a check or call produced no value. Message is the
// case's payload: the pack's or host's text, or for FailNotLoaded the
// package's Id.
type Failure struct {
	Kind    FailureKind
	Message string
}

// Error is the spec's §4 call-time message for the failure, with every
// control character in the pack's or host's text escaped
// (EscapeControls).
func (f *Failure) Error() string {
	return EscapeControls(f.message())
}

func (f *Failure) message() string {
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
// is the whole <message>. Register composes the full error. Every
// control character in the host's text is escaped (EscapeControls).
func (e *LoadError) Error() string {
	return EscapeControls(e.message())
}

func (e *LoadError) message() string {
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
	// Strict holds the packs loaded after it to strict mode, for the run.
	Strict()
	// Declare names the page's WASM packages, in its order: a pack may call
	// only those above it. It fails when a loaded one calls another that is
	// not above it any more.
	Declare(ids []string) error
	Load(id, source, digest string) ([]Function, error) // *LoadError
	Check(id, fn string, args []Shape) error            // *Failure
	Call(id, fn string, args []Value) (Value, error)    // *Failure
	// Start starts fn for an event and returns the call's number; its
	// answer comes from Finished.
	Start(id, fn string, args []Value) (uint64, error) // *Failure
	// Finished is the calls that ended since it was last asked. It does
	// not wait.
	Finished() []Finished
}

// Finished is an event call that ended. Err is a *Failure.
type Finished struct {
	Call  uint64
	Value Value
	Err   error
}

// loadedPack is one package a host loaded, as its first load declared
// it, with the functions it listed.
type loadedPack struct {
	decl markup.PackageDecl
	fns  []Function
}

var (
	// runs is each host's record of the packages it loaded this run,
	// keyed by Id. It is per host because the host is what holds them:
	// the player has one (witHost), and each test's fake starts empty.
	runs = map[Host]map[string]loadedPack{}
	// strict is the hosts told Strict.
	strict = map[Host]bool{}
	// registered is the Ids whose markup providers Register registered
	// and Forget has not yet removed.
	registered = map[string]bool{}
)

// Strict holds the run to strict mode, for a page that asks for it. A page
// that starts to ask after its packages were loaded is refused: they were
// loaded without it. A page that stops asking changes nothing, and neither
// does one in a host that is strict already.
func Strict(h Host) error {
	if h == nil || strict[h] {
		return nil
	}
	if len(runs[h]) > 0 {
		return errors.New(`<Gooey.Packages Strict="true">: the packages were loaded without strict mode; restart gooey to load them in it`)
	}
	h.Strict()
	strict[h] = true
	return nil
}

// Register first removes the providers the last Register registered
// (Forget), so the registries hold only the natives when it refuses,
// before any Load, a wasm entry whose Id has a
// provider in either registry (Ruling 2) or that this run loaded with
// another Source or Digest (Ruling 6), or when h.Declare does. It then
// loads each wasm entry through h, reusing the functions of
// an Id this run already loaded, and registers its providers. dir is
// path.Dir of the document's name. It returns every package loaded this
// run, as first declared, for Context.LoadedPackages. A Source starting
// gooey:// goes to Load unchanged, as written; any other is joined to dir
// as path.Join(dir, Source). A nil h loads nothing.
//
// h must be comparable: it keys the run's record.
func Register(h Host, dir string, decls []markup.PackageDecl) (map[string]markup.PackageDecl, error) {
	Forget()
	if h == nil {
		return map[string]markup.PackageDecl{}, nil
	}
	run := runs[h]
	var ids []string
	for _, d := range decls {
		if d.Mode != "wasm" {
			continue
		}
		if slices.Contains(markup.RegisteredValues(), d.ID) || slices.Contains(markup.RegisteredHandlers(), d.ID) {
			return nil, fmt.Errorf(`<Package Id="%s" Mode="wasm">: "%s" is a native package of this host; a WASM package needs an Id of its own`, EscapeControls(d.ID), EscapeControls(d.ID))
		}
		if prev, ok := run[d.ID]; ok && (prev.decl.Source != d.Source || prev.decl.Digest != d.Digest) {
			return nil, fmt.Errorf(`<Package Id="%s" Mode="wasm">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them`, EscapeControls(d.ID))
		}
		ids = append(ids, d.ID)
	}
	if err := h.Declare(ids); err != nil {
		return nil, errors.New(EscapeControls(err.Error()))
	}
	for _, d := range decls {
		if d.Mode != "wasm" {
			continue
		}
		p, ok := run[d.ID]
		if !ok {
			source := d.Source
			if !strings.HasPrefix(source, "gooey://") {
				source = path.Join(dir, source)
			}
			fns, err := h.Load(d.ID, source, d.Digest)
			if err != nil {
				return nil, loadError(d, source, err)
			}
			p = loadedPack{decl: d, fns: fns}
			if run == nil {
				run = map[string]loadedPack{}
				runs[h] = run
			}
			run[d.ID] = p
		}
		registerProviders(h, d.ID, p.fns)
	}
	out := make(map[string]markup.PackageDecl, len(run))
	for id, p := range run {
		out[id] = p.decl
	}
	return out, nil
}

// loadError is the spec's §5 player load error, `package "<id>"
// (<Source>): <message>`, where <message> opens with the path the player
// passed to Load for the two kinds whose LoadError.Error leaves it out.
func loadError(d markup.PackageDecl, source string, err error) error {
	msg := err.Error()
	if le, ok := errors.AsType[*LoadError](err); ok && (le.Kind == LoadDigestMismatch || le.Kind == LoadForbiddenImport) {
		msg = source + " " + msg
	}
	return errors.New(EscapeControls(fmt.Sprintf(`package "%s" (%s): %s`, d.ID, d.Source, msg)))
}

// EscapeControls is escape.Controls: text from a pack or the host puts no
// terminal control on a screen it reaches outside the renderer (a load
// error, the player's stderr).
func EscapeControls(s string) string { return escape.Controls(s) }

// Forget removes every markup provider Register registered. The run's
// record of loaded packages stays, because the host still holds them:
// a later Register of the same Id reuses its functions without a Load.
func Forget() {
	for id := range registered {
		markup.RegisterValues(id, nil)
		markup.RegisterHandlers(id, nil)
		delete(registered, id)
	}
}
