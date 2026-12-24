package packs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/WonderForgeLabs/gooey/imaging"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// Types is what a pack says one of its functions takes and gives
// (gooey:pack/signatures). The last of Parameters is also the kind of
// every argument after it.
type Types struct {
	Parameters []Kind
	Returns    Kind
}

// parameter is the kind argument i crosses as: text for a function whose
// pack says nothing of it.
func (t *Types) parameter(i int) Kind {
	if t == nil || len(t.Parameters) == 0 {
		return KindText
	}
	return t.Parameters[min(i, len(t.Parameters)-1)]
}

// argument reads one argument at a call. Its error is for a value with no
// spelling in the kind, which only the call can know (a NaN as JSON).
type argument func() (Value, error)

// arguments is how each of c's arguments crosses. An argument that can
// never be of its parameter's kind is an error here, at load.
func arguments(c *markup.Call, t *Types) ([]argument, error) {
	out := make([]argument, len(c.Args))
	for i, a := range c.Args {
		k := t.parameter(i)
		read, ok := reader(a, k)
		if !ok {
			got := fmt.Sprintf(".%s is %T", a.Path, a.Raw)
			if a.IsLiteral() {
				got = fmt.Sprintf("%q is not one", a.String())
			}
			return nil, fmt.Errorf("%s argument %d takes %s; %s", c.Fn, i+1, spelled[k], got)
		}
		out[i] = read
	}
	return out, nil
}

// errSeeThrough is for a color with an alpha, which gooey:pack's color has
// no field for: without this it would cross as the opaque one.
var errSeeThrough = errors.New("a pack takes no see-through color")

var spelled = [...]string{"text", "an int", "a boolean", "a float", "a duration", "a color", "JSON",
	"an image, which a page cannot give a pack"}

// read reads every argument, each of them whether or not one before it
// failed, so that a computed depends on them all.
func read(args []argument) ([]Value, error) {
	vals := make([]Value, len(args))
	var failed error
	for i, a := range args {
		v, err := a()
		if err != nil && failed == nil {
			failed = fmt.Errorf("argument %d: %w", i+1, err)
		}
		vals[i] = v
	}
	return vals, failed
}

func reader(a markup.Arg, k Kind) (argument, bool) {
	if a.IsLiteral() {
		v, ok := literal(a.String(), k)
		return func() (Value, error) { return v, nil }, ok
	}
	always := func(get func() Value) (argument, bool) {
		return func() (Value, error) { return get(), nil }, true
	}
	switch k {
	case KindText:
		if a.Renders() {
			return always(func() Value {
				return Value{Text: strings.ToValidUTF8(a.String(), "\uFFFD")}
			})
		}
	case KindInt:
		if get, ok := whole(a.Raw); ok {
			return always(func() Value { return Value{Kind: k, Int: get()} })
		}
	case KindBoolean:
		if get, ok := held[bool](a.Raw); ok {
			return always(func() Value { return Value{Kind: k, Bool: get()} })
		}
	case KindFloat:
		if get, ok := held[float64](a.Raw); ok {
			return always(func() Value { return Value{Kind: k, Float: get()} })
		}
		if get, ok := whole(a.Raw); ok {
			return always(func() Value { return Value{Kind: k, Float: float64(get())} })
		}
	case KindDuration:
		if get, ok := held[time.Duration](a.Raw); ok {
			return always(func() Value { return Value{Kind: k, Int: int64(get())} })
		}
	case KindColor:
		if get, ok := held[render.Color](a.Raw); ok {
			return func() (Value, error) {
				c := get()
				if c.Translucent() {
					return Value{}, errSeeThrough
				}
				return Value{Kind: k, Color: c}, nil
			}, true
		}
	case KindJSON:
		if get, ok := plain(a); ok {
			return func() (Value, error) {
				b, err := json.Marshal(get())
				return Value{Kind: k, Text: string(b)}, err
			}, true
		}
	}
	return nil, false
}

// held is how to read raw when it is a T, or a property of one.
func held[T any](raw any) (func() T, bool) {
	switch v := raw.(type) {
	case *prop.Property[T]:
		return v.Get, true
	case T:
		return func() T { return v }, true
	}
	return nil, false
}

func whole(raw any) (func() int64, bool) {
	if get, ok := held[int](raw); ok {
		return func() int64 { return int64(get()) }, true
	}
	return held[int64](raw)
}

// plain is how to read an argument as a value encoding/json can write: a
// color as its text, a duration as its nanoseconds.
func plain(a markup.Arg) (func() any, bool) {
	if get, ok := held[time.Duration](a.Raw); ok {
		return func() any { return int64(get()) }, true
	}
	if get, ok := held[float64](a.Raw); ok {
		return func() any { return get() }, true
	}
	if get, ok := held[bool](a.Raw); ok {
		return func() any { return get() }, true
	}
	if get, ok := whole(a.Raw); ok {
		return func() any { return get() }, true
	}
	if get, ok := held[[]map[string]any](a.Raw); ok {
		return func() any {
			if rows := get(); rows != nil {
				return rows
			}
			return []any{} // no rows, and not null
		}, true
	}
	if get, ok := held[[]float64](a.Raw); ok {
		return func() any {
			if s := get(); s != nil {
				return s
			}
			return []any{}
		}, true
	}
	if a.Renders() {
		return func() any { return a.String() }, true
	}
	if v, ok := a.Raw.(*prop.Property[any]); ok {
		return v.Get, true
	}
	return nil, false
}

// literal is a backtick literal as a kind, spelled as an <x:Property>
// Default of that type is.
func literal(s string, k Kind) (Value, bool) {
	v := Value{Kind: k}
	var err error
	switch k {
	case KindText:
		v.Text = s
	case KindInt:
		v.Int, err = strconv.ParseInt(s, 10, 64)
	case KindBoolean:
		v.Bool, err = strconv.ParseBool(s)
	case KindFloat:
		v.Float, err = strconv.ParseFloat(s, 64)
	case KindDuration:
		var d time.Duration
		d, err = time.ParseDuration(s)
		v.Int = int64(d)
	case KindColor:
		if v.Color, err = markup.ParseColor(s); v.Color.Translucent() {
			err = errSeeThrough
		}
	case KindJSON:
		v.Text = s
		return v, json.Valid([]byte(s))
	default:
		return v, false
	}
	return v, err == nil
}

// shown is a result as text: what {{.Path}} in a Text shows for a value
// of its type, and for JSON the document itself.
func shown(v Value) (string, error) {
	var of any
	switch v.Kind {
	case KindText, KindJSON:
		return v.Text, nil
	case KindInt:
		of = v.Int
	case KindBoolean:
		of = v.Bool
	case KindFloat:
		of = v.Float
	case KindDuration:
		of = time.Duration(v.Int)
	case KindColor:
		of = v.Color
	}
	if s, ok := markup.TextOf(of); ok {
		return s, nil
	}
	return "", fmt.Errorf("the pack returned %s, which text cannot show", v.Kind)
}

// setter turns a result into the Set of a target that is not text.
type setter func(Value) (func(), error)

// setterOf is the setter of target raw for a function that gives kind k,
// or false when no result of k can go there.
func setterOf(raw any, k Kind) (setter, bool) {
	switch p := raw.(type) {
	case *prop.Property[int]:
		return into(p, k == KindInt, func(v Value) (int, error) { return int(v.Int), nil })
	case *prop.Property[int64]:
		return into(p, k == KindInt, func(v Value) (int64, error) { return v.Int, nil })
	case *prop.Property[float64]:
		return into(p, k == KindInt || k == KindFloat, func(v Value) (float64, error) {
			if v.Kind == KindInt {
				return float64(v.Int), nil
			}
			return v.Float, nil
		})
	case *prop.Property[bool]:
		return into(p, k == KindBoolean, func(v Value) (bool, error) { return v.Bool, nil })
	case *prop.Property[time.Duration]:
		return into(p, k == KindDuration, func(v Value) (time.Duration, error) { return time.Duration(v.Int), nil })
	case *prop.Property[render.Color]:
		return into(p, k == KindColor, func(v Value) (render.Color, error) { return v.Color, nil })
	case *prop.Property[image.Image]:
		return into(p, k == KindImage, picture)
	case *prop.Property[[]map[string]any]:
		return into(p, k == KindJSON, records)
	case *prop.Property[[]float64]:
		return into(p, k == KindJSON, series)
	case *prop.Property[any]:
		return into(p, true, anyOf)
	}
	return nil, false
}

func into[T any](p *prop.Property[T], ok bool, convert func(Value) (T, error)) (setter, bool) {
	return func(v Value) (func(), error) {
		t, err := convert(v)
		return func() { p.Set(t) }, err
	}, ok
}

// pictureLimits is the control plane's bound on an image from outside the
// app (control.ImageLimits), for the same reason: it is decoded on the
// one thread the page runs on.
var pictureLimits = imaging.Limits{MaxBytes: 16 << 20, MaxPixels: 16_000_000}

func picture(v Value) (image.Image, error) {
	return imaging.DecodeLimited(strings.NewReader(v.Text), "the pack's image", pictureLimits)
}

// decoded is a JSON document with its numbers as written.
func decoded(doc string) (any, error) {
	d := json.NewDecoder(strings.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("the pack's JSON: %w", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the pack's JSON has more after its end")
	}
	return v, nil
}

// natural is a decoded value in the types a page holds: a number is an
// int when it is written as one that fits, and else a float64. null is
// what a null becomes.
func natural(v, null any) any {
	switch v := v.(type) {
	case nil:
		return null
	case json.Number:
		if n, err := strconv.Atoi(v.String()); err == nil {
			return n
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
		return v.String()
	case []any:
		for i := range v {
			v[i] = natural(v[i], null)
		}
	case map[string]any:
		for k := range v {
			v[k] = natural(v[k], null)
		}
	}
	return v
}

// records is a JSON list of objects as rows. A null shows as nothing: a
// template that names a field of no type does not build.
func records(v Value) ([]map[string]any, error) {
	list, err := listOf(v, "objects")
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, len(list))
	for i, e := range list {
		row, ok := e.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("the pack returned a list whose item %d is not an object", i+1)
		}
		rows[i] = natural(row, "").(map[string]any)
	}
	return rows, nil
}

func series(v Value) ([]float64, error) {
	list, err := listOf(v, "numbers")
	if err != nil {
		return nil, err
	}
	out := make([]float64, len(list))
	for i, e := range list {
		n, ok := e.(json.Number)
		if !ok {
			return nil, fmt.Errorf("the pack returned a list whose item %d is not a number", i+1)
		}
		if out[i], err = n.Float64(); err != nil {
			return nil, fmt.Errorf("the pack's number %s: %w", n, err)
		}
	}
	return out, nil
}

func listOf(v Value, what string) ([]any, error) {
	d, err := decoded(v.Text)
	if err != nil {
		return nil, err
	}
	list, ok := d.([]any)
	if !ok {
		start, _, _ := bytes.Cut([]byte(v.Text), []byte("\n"))
		return nil, fmt.Errorf("the pack returned %.40s, not a list of %s", start, what)
	}
	return list, nil
}

func anyOf(v Value) (any, error) {
	switch v.Kind {
	case KindInt:
		return int(v.Int), nil
	case KindBoolean:
		return v.Bool, nil
	case KindFloat:
		return v.Float, nil
	case KindDuration:
		return time.Duration(v.Int), nil
	case KindColor:
		return v.Color, nil
	case KindImage:
		return picture(v)
	case KindJSON:
		d, err := decoded(v.Text)
		return natural(d, nil), err
	}
	return v.Text, nil
}
