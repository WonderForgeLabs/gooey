package packs

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/imaging"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// provider is the markup provider of one loaded package
// (docs/specs/2026-12-21-gooey-packs-wasm.md §6.2): each call site runs
// the host's check at load, a value site becomes a computed over every
// argument, and an event site a command that calls when the event fires.
type provider struct {
	h   Host
	id  string
	fns map[string]Position
	ev  *events
}

// registerProviders registers id's value provider and its handler
// provider, whatever positions its functions list (Ruling 10), so a site
// in either position reaches the pack's own rules: a function listed
// only for the other position gets the player's message, and an unlisted
// one goes to the host's check.
func registerProviders(h Host, id string, fns []Function) {
	p := &provider{h: h, id: id, fns: make(map[string]Position, len(fns)), ev: eventsOf(h)}
	for _, f := range fns {
		p.fns[f.Name] = f.Positions
	}
	markup.RegisterValues(id, p)
	markup.RegisterHandlers(id, p)
	registered[id] = true
}

// NewValue is a value site. A function the pack does not list goes to
// the host's check, so the pack's own unknown-function message is the
// error.
func (p *provider) NewValue(c *markup.Call) (*prop.Property[string], error) {
	if pos, ok := p.fns[c.Fn]; ok && pos&ValuePosition == 0 {
		return nil, fmt.Errorf(`{{%s:%s …}} is in a value position, but %s is an event function of package "%s": invoke it from an event attribute`,
			c.Prefix, c.Fn, c.Fn, p.id)
	}
	if err := p.check(c); err != nil {
		return nil, err
	}
	// Every argument is read before the call, inside the computed, so
	// each one is a dependency whatever the pack does with it.
	return prop.NewComputed(func() string { return p.call(c) }), nil
}

// NewCommand is an event site. The command runs on the UI goroutine, as
// every event does; it reads the arguments and starts the call there, and
// the result comes to the site's target when the call ends, so a function
// that waits holds up no page.
func (p *provider) NewCommand(c *markup.Call) (gooey.Command, error) {
	if pos, ok := p.fns[c.Fn]; ok && pos&EventPosition == 0 {
		return nil, fmt.Errorf(`%s is a value function of package "%s": write {{%s:%s …}} where a binding goes`,
			c.Fn, p.id, c.Prefix, c.Fn)
	}
	if err := p.check(c); err != nil {
		return nil, err
	}
	if !c.Target.Valid() {
		return nil, fmt.Errorf("%s needs a result target — add `| into .SomeProperty`", c.Fn)
	}
	return gooey.Command(func() {
		p.ev.start(p.id, c.Fn, args(c), func(v Value, err error) {
			c.Target.Deliver(text(c, v, err))
		})
	}), nil
}

// check runs the host's check with each argument's shape and returns
// the spec's §4 load-time message for a failure.
func (p *provider) check(c *markup.Call) error {
	shapes := make([]Shape, len(c.Args))
	for i, a := range c.Args {
		if a.IsLiteral() {
			shapes[i] = Shape{Literal: true, Text: a.String()}
		} else {
			shapes[i] = Shape{Text: a.Path}
		}
	}
	err := p.h.Check(p.id, c.Fn, shapes)
	if err == nil {
		return nil
	}
	if f, ok := errors.AsType[*Failure](err); ok {
		switch f.Kind {
		case FailTrapped, FailOutOfFuel, FailOutOfMemory, FailTimedOut:
			return errors.New(EscapeControls(fmt.Sprintf(`package "%s": %s`, p.id, f.Error())))
		}
	}
	return errors.New(EscapeControls(err.Error()))
}

// NewImage is a value site where a picture goes (<Image Src>). A call
// that fails, or returns something other than a picture imaging can
// decode, draws broken, so it does not look like a chart of nothing.
func (p *provider) NewImage(c *markup.Call) (*prop.Property[image.Image], error) {
	if pos, ok := p.fns[c.Fn]; ok && pos&ValuePosition == 0 {
		return nil, fmt.Errorf(`{{%s:%s …}} is where a picture goes, but %s is an event function of package "%s": invoke it from an event attribute`,
			c.Prefix, c.Fn, c.Fn, p.id)
	}
	if err := p.check(c); err != nil {
		return nil, err
	}
	return prop.NewComputed(func() image.Image {
		v, err := p.h.Call(p.id, c.Fn, args(c))
		if err != nil || v.Kind != KindImage {
			return broken
		}
		img, err := imaging.DecodeLimited(strings.NewReader(v.Image), p.id, imageLimits)
		if err != nil {
			return broken
		}
		return img
	}), nil
}

// imageLimits bounds a pack's picture: the host already caps its bytes,
// and this caps what those bytes may unpack to.
var imageLimits = imaging.Limits{MaxBytes: 1 << 20, MaxPixels: 4 << 20}

// broken is a red cross on black.
var broken = func() image.Image {
	const w, h = 64, 32
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{A: 0xff}
			if d := x - 2*y; (d > -3 && d < 3) || (x+2*y > w-3 && x+2*y < w+3) {
				c.R = 0xff
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}()

// call reads every argument, calls the host, and returns the text result
// or the spec's §4 error text.
func (p *provider) call(c *markup.Call) string {
	v, err := p.h.Call(p.id, c.Fn, args(c))
	return text(c, v, err)
}

// args reads every argument as text, valid UTF-8.
func args(c *markup.Call) []Value {
	vals := make([]Value, len(c.Args))
	for i, a := range c.Args {
		vals[i] = Value{Kind: KindText, Text: strings.ToValidUTF8(a.String(), "\uFFFD")}
	}
	return vals
}

// text is what a call's answer shows as: its text, or the spec's §4 error
// text.
func text(c *markup.Call, v Value, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("ERROR: %s:%s: %s", c.Prefix, c.Fn, err)
	case v.Kind != KindText:
		return fmt.Sprintf("ERROR: %s:%s: the pack returned %s; markup takes text", c.Prefix, c.Fn, v.Kind)
	}
	return v.Text
}
