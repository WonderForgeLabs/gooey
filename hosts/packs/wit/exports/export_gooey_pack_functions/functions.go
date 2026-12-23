//go:build wasip1

// Package export_gooey_pack_functions is a pack's
// gooey:pack/functions@0.1.0 export: it converts the generated types and
// forwards each call to packrt, where the pack's main registered its
// implementation.
package export_gooey_pack_functions

import (
	"fmt"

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
		switch a.Tag() {
		case types.Value_Text:
			in[i] = packrt.Value{Kind: packrt.KindText, Text: a.Text()}
		case types.Value_Int:
			in[i] = packrt.Value{Kind: packrt.KindInt, Int: a.Int()}
		default:
			// packrt refuses any kind but text by its name; the payload
			// is not carried.
			in[i] = packrt.Value{Kind: packrt.Kind(a.Tag())}
		}
	}
	v, err := packrt.Call(name, in)
	if err != nil {
		return witTypes.Err[types.Value](callError(err))
	}
	switch v.Kind {
	case packrt.KindText:
		return witTypes.Ok[types.Value, types.CallError](types.MakeValueText(v.Text))
	case packrt.KindInt:
		return witTypes.Ok[types.Value, types.CallError](types.MakeValueInt(v.Int))
	case packrt.KindImage:
		return witTypes.Ok[types.Value, types.CallError](types.MakeValueImage([]byte(v.Image)))
	}
	// packrt.Call already refuses these; this keeps a payload-less value
	// from ever crossing as text.
	return witTypes.Err[types.Value](types.MakeCallErrorFailed(
		fmt.Sprintf("packrt: kind %s is not carried", v.Kind)))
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
