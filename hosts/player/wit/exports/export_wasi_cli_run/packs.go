//go:build wasip1

package export_wasi_cli_run

import (
	"errors"
	"fmt"

	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	hostpacks "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_host_packs"
	packtypes "github.com/WonderForgeLabs/gooey/hosts/player/wit/imports/gooey_pack_types"
	"github.com/WonderForgeLabs/gooey/render"
	wittypes "go.bytecodealliance.org/pkg/wit/types"
)

// witHost is packs.Host over the host's gooey:host/packs import. It
// converts between the generated types and the packs package's, and does
// nothing else.
type witHost struct{}

func (witHost) Strict() error { return asError(hostpacks.Strict()) }

func (witHost) Declare(ids []string) error { return asError(hostpacks.Declare(ids)) }

func asError(res wittypes.Result[wittypes.Unit, string]) error {
	if res.IsErr() {
		return errors.New(res.Err())
	}
	return nil
}

func (witHost) Load(id, source, digest string) ([]packs.Function, error) {
	res := hostpacks.Load(id, source, digest)
	if res.IsErr() {
		return nil, loadError(res.Err())
	}
	types := map[string]*packs.Types{}
	for _, s := range hostpacks.Signatures(id) {
		t := &packs.Types{Parameters: make([]packs.Kind, len(s.Parameters)), Returns: packs.Kind(s.Returns)}
		for i, k := range s.Parameters {
			t.Parameters[i] = packs.Kind(k)
		}
		types[s.Name] = t
	}
	infos := res.Ok()
	fns := make([]packs.Function, len(infos))
	for i, f := range infos {
		fns[i] = packs.Function{Name: f.Name, Positions: packs.Position(f.Positions), Types: types[f.Name]}
	}
	return fns, nil
}

func (witHost) Check(id, fn string, args []packs.Shape) error {
	shapes := make([]packtypes.ArgShape, len(args))
	for i, a := range args {
		if a.Literal {
			shapes[i] = packtypes.MakeArgShapeLiteral(a.Text)
		} else {
			shapes[i] = packtypes.MakeArgShapeBound(a.Text)
		}
	}
	res := hostpacks.Check(id, fn, shapes)
	if res.IsErr() {
		return callFailure(res.Err())
	}
	return nil
}

func (witHost) Call(id, fn string, args []packs.Value) (packs.Value, error) {
	res := hostpacks.Call(id, fn, values(args))
	return answer(res.IsErr(), res.Err, res.Ok)
}

func (witHost) Start(id, fn string, args []packs.Value) (uint64, error) {
	res := hostpacks.Start(id, fn, values(args))
	if res.IsErr() {
		return 0, callFailure(res.Err())
	}
	return res.Ok(), nil
}

func (witHost) Finished() []packs.Finished {
	calls := hostpacks.Finished()
	out := make([]packs.Finished, len(calls))
	for i, c := range calls {
		v, err := answer(c.Answer.IsErr(), c.Answer.Err, c.Answer.Ok)
		out[i] = packs.Finished{Call: c.Call, Value: v, Err: err}
	}
	return out
}

func values(args []packs.Value) []packtypes.Value {
	vals := make([]packtypes.Value, len(args))
	for i, a := range args {
		vals[i] = lower(a)
	}
	return vals
}

// answer converts a result<value, call-failure>, given as its parts.
func answer(failed bool, err func() hostpacks.CallFailure, ok func() packtypes.Value) (packs.Value, error) {
	if failed {
		return packs.Value{}, callFailure(err())
	}
	return lift(ok()), nil
}

func lower(v packs.Value) packtypes.Value {
	switch v.Kind {
	case packs.KindInt:
		return packtypes.MakeValueInt(v.Int)
	case packs.KindBoolean:
		return packtypes.MakeValueBoolean(v.Bool)
	case packs.KindFloat:
		return packtypes.MakeValueFloat(v.Float)
	case packs.KindDuration:
		return packtypes.MakeValueDuration(v.Int)
	case packs.KindColor:
		return packtypes.MakeValueColor(packtypes.Color{Set: v.Color.Set, Red: v.Color.R, Green: v.Color.G, Blue: v.Color.B})
	case packs.KindJSON:
		return packtypes.MakeValueJson(v.Text)
	case packs.KindImage:
		return packtypes.MakeValueImage([]byte(v.Text))
	}
	return packtypes.MakeValueText(v.Text)
}

func lift(a packtypes.Value) packs.Value {
	v := packs.Value{Kind: packs.Kind(a.Tag())}
	switch v.Kind {
	case packs.KindText:
		v.Text = a.Text()
	case packs.KindInt:
		v.Int = a.Int()
	case packs.KindBoolean:
		v.Bool = a.Boolean()
	case packs.KindFloat:
		v.Float = a.Float()
	case packs.KindDuration:
		v.Int = a.Duration()
	case packs.KindColor:
		c := a.Color()
		v.Color = render.Color{Set: c.Set, R: c.Red, G: c.Green, B: c.Blue}
	case packs.KindJSON:
		v.Text = a.Json()
	case packs.KindImage:
		v.Text = string(a.Image())
	}
	return v
}

func loadError(e hostpacks.LoadError) *packs.LoadError {
	switch e.Tag() {
	case hostpacks.LoadError_Refused:
		return &packs.LoadError{Kind: packs.LoadRefused, Message: e.Refused()}
	case hostpacks.LoadError_NotFound:
		return &packs.LoadError{Kind: packs.LoadNotFound, Message: e.NotFound()}
	case hostpacks.LoadError_DigestMismatch:
		d := e.DigestMismatch()
		return &packs.LoadError{Kind: packs.LoadDigestMismatch, Declared: d.Declared, Actual: d.Actual}
	case hostpacks.LoadError_ForbiddenImport:
		return &packs.LoadError{Kind: packs.LoadForbiddenImport, Message: e.ForbiddenImport()}
	case hostpacks.LoadError_Invalid:
		return &packs.LoadError{Kind: packs.LoadInvalid, Message: e.Invalid()}
	case hostpacks.LoadError_Trapped:
		return &packs.LoadError{Kind: packs.LoadTrapped, Message: e.Trapped()}
	}
	return &packs.LoadError{Kind: packs.LoadInvalid, Message: fmt.Sprintf("host: load-error case %d", e.Tag())}
}

func callFailure(e hostpacks.CallFailure) *packs.Failure {
	switch e.Tag() {
	case hostpacks.CallFailure_Pack:
		ce := e.Pack()
		var m string
		switch ce.Tag() {
		case packtypes.CallError_UnknownFunction:
			m = ce.UnknownFunction()
		case packtypes.CallError_BadArguments:
			m = ce.BadArguments()
		default:
			m = ce.Failed()
		}
		return &packs.Failure{Kind: packs.FailPack, Message: m}
	case hostpacks.CallFailure_Trapped:
		return &packs.Failure{Kind: packs.FailTrapped, Message: e.Trapped()}
	case hostpacks.CallFailure_OutOfFuel:
		return &packs.Failure{Kind: packs.FailOutOfFuel}
	case hostpacks.CallFailure_OutOfMemory:
		return &packs.Failure{Kind: packs.FailOutOfMemory}
	case hostpacks.CallFailure_NotLoaded:
		return &packs.Failure{Kind: packs.FailNotLoaded, Message: e.NotLoaded()}
	case hostpacks.CallFailure_TimedOut:
		return &packs.Failure{Kind: packs.FailTimedOut}
	case hostpacks.CallFailure_ResultTooLarge:
		return &packs.Failure{Kind: packs.FailResultTooLarge, Message: e.ResultTooLarge()}
	case hostpacks.CallFailure_Disabled:
		return &packs.Failure{Kind: packs.FailDisabled, Message: e.Disabled()}
	case hostpacks.CallFailure_Busy:
		return &packs.Failure{Kind: packs.FailBusy, Message: e.Busy()}
	}
	return &packs.Failure{Kind: packs.FailPack, Message: fmt.Sprintf("host: call-failure case %d", e.Tag())}
}
