//go:build wasip1

// Package export_gooey_pack_functions is a pack's
// gooey:pack/functions@0.1.0 export: it converts the generated types and
// forwards each call to packrt, where the pack's main registered its
// implementation.
package export_gooey_pack_functions

import (
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
	types "github.com/WonderForgeLabs/gooey/hosts/packs/wit/imports/gooey_pack_types"
	witTypes "go.bytecodealliance.org/pkg/wit/types"
)

// Describe lists the registered functions, in their order.
func Describe() []types.FunctionInfo {
	fns := packrt.Describe()
	out := make([]types.FunctionInfo, len(fns))
	for i, f := range fns {
		var pos types.Positions
		if f.Value {
			pos |= types.Positions_Value
		}
		if f.Event {
			pos |= types.Positions_Event
		}
		out[i] = types.FunctionInfo{Name: f.Name, Positions: pos}
	}
	return out
}

// Check runs the load-time checks for one call site.
func Check(name string, args []types.ArgShape) witTypes.Result[witTypes.Unit, types.CallError] {
	shapes := make([]packrt.Shape, len(args))
	for i, a := range args {
		if a.Tag() == types.ArgShape_Literal {
			shapes[i] = packrt.Shape{Literal: true, Text: a.Literal()}
		} else {
			shapes[i] = packrt.Shape{Text: a.Bound()}
		}
	}
	if err := packrt.Check(name, shapes); err != nil {
		return witTypes.Err[witTypes.Unit](callError(err))
	}
	return witTypes.Ok[witTypes.Unit, types.CallError](witTypes.Unit{})
}

// Call runs a function on its arguments' current values.
func Call(name string, args []types.Value) witTypes.Result[types.Value, types.CallError] {
	in := make([]packrt.Value, len(args))
	for i, a := range args {
		in[i] = lift(a)
	}
	v, err := packrt.Call(name, in)
	if err != nil {
		return witTypes.Err[types.Value](callError(err))
	}
	return witTypes.Ok[types.Value, types.CallError](lower(v))
}

func lift(a types.Value) packrt.Value {
	v := packrt.Value{Kind: packrt.Kind(a.Tag())}
	switch v.Kind {
	case packrt.KindText:
		v.Text = a.Text()
	case packrt.KindInt:
		v.Int = a.Int()
	case packrt.KindBoolean:
		v.Bool = a.Boolean()
	case packrt.KindFloat:
		v.Float = a.Float()
	case packrt.KindDuration:
		v.Int = a.Duration()
	case packrt.KindColor:
		c := a.Color()
		v.Color = packrt.Color{Set: c.Set, R: c.Red, G: c.Green, B: c.Blue}
	case packrt.KindJSON:
		v.Text = a.Json()
	case packrt.KindImage:
		v.Text = string(a.Image())
	}
	return v
}

func lower(v packrt.Value) types.Value {
	switch v.Kind {
	case packrt.KindInt:
		return types.MakeValueInt(v.Int)
	case packrt.KindBoolean:
		return types.MakeValueBoolean(v.Bool)
	case packrt.KindFloat:
		return types.MakeValueFloat(v.Float)
	case packrt.KindDuration:
		return types.MakeValueDuration(v.Int)
	case packrt.KindColor:
		return types.MakeValueColor(types.Color{Set: v.Color.Set, Red: v.Color.R, Green: v.Color.G, Blue: v.Color.B})
	case packrt.KindJSON:
		return types.MakeValueJson(v.Text)
	case packrt.KindImage:
		return types.MakeValueImage([]byte(v.Text))
	}
	return types.MakeValueText(v.Text)
}

func callError(e *packrt.Error) types.CallError {
	switch e.Kind {
	case packrt.UnknownFunction:
		return types.MakeCallErrorUnknownFunction(e.Message)
	case packrt.BadArguments:
		return types.MakeCallErrorBadArguments(e.Message)
	}
	return types.MakeCallErrorFailed(e.Message)
}
