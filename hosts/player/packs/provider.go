package packs

import (
	"errors"
	"fmt"
	"image"
	"image/color"

	"github.com/WonderForgeLabs/gooey"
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
	fns map[string]Function
	ev  *events
}

// TypedCalls marks provider as a markup.TypedProvider.
func (*provider) TypedCalls() {}

// registerProviders registers id's value provider and its handler
// provider, whatever positions its functions list (Ruling 10), so a site
// in either position reaches the pack's own rules: a function listed
// only for the other position gets the player's message, and an unlisted
// one goes to the host's check.
func registerProviders(h Host, id string, fns []Function) {
	p := &provider{h: h, id: id, fns: make(map[string]Function, len(fns)), ev: eventsOf(h)}
	for _, f := range fns {
		p.fns[f.Name] = f
	}
	markup.RegisterValues(id, p)
	markup.RegisterHandlers(id, p)
	registered[id] = true
}

// NewValue is a value site. A function the pack does not list goes to
// the host's check, so the pack's own unknown-function message is the
// error.
func (p *provider) NewValue(c *markup.Call) (*prop.Property[string], error) {
	fn, call, err := p.value(c)
	if err != nil {
		return nil, err
	}
	if err := showable(c, fn.Types); err != nil {
		return nil, err
	}
	return prop.NewComputed(func() string {
		v, err := call()
		return text(c, fn.Types, v, err)
	}), nil
}

// NewImage is a value site where a picture goes (<Image Src>). It has no
// place for an error's text, so a call that fails, or that returns what is
// not a picture, draws broken and not an empty space.
func (p *provider) NewImage(c *markup.Call) (*prop.Property[image.Image], error) {
	fn, call, err := p.value(c)
	if err != nil {
		return nil, err
	}
	if t := fn.Types; t != nil && t.Returns != KindImage {
		return nil, fmt.Errorf("%s gives %s, which is no picture", c.Fn, t.Returns)
	}
	return prop.NewComputed(func() image.Image {
		v, err := call()
		if err != nil || v.Kind != KindImage {
			return broken
		}
		img, err := picture(v)
		if err != nil {
			return broken
		}
		return img
	}), nil
}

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

// value is what every value site shares: its function, checked, and the
// call with its arguments.
func (p *provider) value(c *markup.Call) (Function, func() (Value, error), error) {
	fn, ok := p.fns[c.Fn]
	if ok && fn.Positions&ValuePosition == 0 {
		return fn, nil, fmt.Errorf(`{{%s:%s …}} is in a value position, but %s is an event function of package "%s": invoke it from an event attribute`,
			c.Prefix, c.Fn, c.Fn, p.id)
	}
	if err := p.check(c); err != nil {
		return fn, nil, err
	}
	args, err := arguments(c, fn.Types)
	if err != nil {
		return fn, nil, err
	}
	// Every argument is read before the call, inside the computed, so
	// each one is a dependency whatever the pack does with it.
	return fn, func() (Value, error) {
		vals, err := read(args)
		if err != nil {
			return Value{}, err
		}
		return p.h.Call(p.id, c.Fn, vals)
	}, nil
}

// NewCommand is an event site. The command runs on the UI goroutine, as
// every event does; it reads the arguments and starts the call there, and
// the result comes to the site's target when the call ends, so a function
// that waits holds up no page. The target keeps the answer to the call that
// was started last (markup.Target.ForCall).
func (p *provider) NewCommand(c *markup.Call) (gooey.Command, error) {
	fn, ok := p.fns[c.Fn]
	if ok && fn.Positions&EventPosition == 0 {
		return nil, fmt.Errorf(`%s is a value function of package "%s": write {{%s:%s …}} where a binding goes`,
			c.Fn, p.id, c.Prefix, c.Fn)
	}
	if err := p.check(c); err != nil {
		return nil, err
	}
	if !c.Target.Valid() {
		return nil, fmt.Errorf("%s needs a result target — add `| into .SomeProperty`", c.Fn)
	}
	args, err := arguments(c, fn.Types)
	if err != nil {
		return nil, err
	}
	answer, err := delivery(c, fn.Types)
	if err != nil {
		return nil, err
	}
	return gooey.Command(func() {
		done := answer(c.Target.ForCall())
		vals, err := read(args)
		if err != nil {
			done(Value{}, err)
			return
		}
		p.ev.start(p.id, c.Fn, vals, c.Target.Raw(), done)
	}), nil
}

// showable is a load error for a function whose result no text can show.
func showable(c *markup.Call, t *Types) error {
	if t != nil && t.Returns == KindImage {
		return fmt.Errorf("%s gives image, which text cannot show; it can be an <Image Src>, and from an event its result can go into an image property", c.Fn)
	}
	return nil
}

// delivery is what becomes of an event call's answer: the target's text,
// or for a target that is not text its value, with a failure's text in
// the property beside it (markup.Target.Errors), which a success clears.
// It takes each call's own target.
func delivery(c *markup.Call, t *Types) (func(markup.Target) func(Value, error), error) {
	if c.Target.Errors() == nil {
		if err := showable(c, t); err != nil {
			return nil, err
		}
		return func(target markup.Target) func(Value, error) {
			return func(v Value, err error) { target.Deliver(text(c, t, v, err)) }
		}, nil
	}
	if t == nil {
		return nil, fmt.Errorf("%s does not say what it gives, so its result goes to a string property; .%s is %T",
			c.Fn, c.Target.Path(), c.Target.Raw())
	}
	set, ok := setterOf(c.Target.Raw(), t.Returns)
	if !ok {
		return nil, fmt.Errorf("%s gives %s, which .%s, a %T, cannot hold", c.Fn, t.Returns, c.Target.Path(), c.Target.Raw())
	}
	return func(target markup.Target) func(Value, error) {
		return func(v Value, err error) {
			var apply func()
			if err = kept(t, v, err); err == nil {
				apply, err = set(v)
			}
			target.Post(func() {
				if err != nil {
					target.Errors().Set(failed(c, err))
					return
				}
				apply()
				if target.Errors().Get() != "" { // or what shows it paints again
					target.Errors().Set("")
				}
			})
		}
	}, nil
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

// text is what a call's answer shows as: its text, or the spec's §4 error
// text.
func text(c *markup.Call, t *Types, v Value, err error) string {
	if err = kept(t, v, err); err != nil {
		return failed(c, err)
	}
	s, err := shown(v)
	if err != nil {
		return failed(c, err)
	}
	return s
}

// kept is err, or that a result is not of the kind its pack said.
func kept(t *Types, v Value, err error) error {
	if err == nil && t != nil && v.Kind != t.Returns {
		return fmt.Errorf("the pack returned %s; it says %s", v.Kind, t.Returns)
	}
	return err
}

func failed(c *markup.Call, err error) string {
	return fmt.Sprintf("ERROR: %s:%s: %s", c.Prefix, c.Fn, err)
}
