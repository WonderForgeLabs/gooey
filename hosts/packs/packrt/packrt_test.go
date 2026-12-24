package packrt_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/hosts/packs/packrt"
)

// fake registers an Impl that lists F and G and records what its Check
// saw. checkErr answers Check for each name; a name it lacks passes.
func fake(t *testing.T, checkErr map[string]error, call func(string, []packrt.Value) (packrt.Value, error)) *[][]pure.Arg {
	t.Helper()
	var seen [][]pure.Arg
	packrt.Register(packrt.Impl{
		Functions: []packrt.Function{{Name: "F", Value: true}, {Name: "G", Event: true}},
		Check: func(fn string, args []pure.Arg) error {
			seen = append(seen, args)
			return checkErr[fn]
		},
		Call: call,
	})
	return &seen
}

func TestDescribeListsEveryFunction(t *testing.T) {
	packrt.Register(packrt.FromPure(pure.Pack{
		Names: []string{"Upper", "Lower"},
		Check: func(string, []pure.Arg) error { return nil },
		Eval:  func(string, []string) (string, error) { return "", nil },
	}))
	want := []packrt.Function{{Name: "Upper", Value: true}, {Name: "Lower", Value: true}}
	if got := packrt.Describe(); !slices.Equal(got, want) {
		t.Fatalf("Describe() = %+v, want %+v", got, want)
	}
}

func TestRegisterRefusesAnImplWithNoFunction(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Register of an Impl with no function did not panic")
		}
	}()
	packrt.Register(packrt.Impl{
		Check: func(string, []pure.Arg) error { return nil },
		Call:  func(string, []packrt.Value) (packrt.Value, error) { return packrt.Value{}, nil },
	})
}

func TestCheckClassifiesAnUnlistedFunctionAsUnknown(t *testing.T) {
	fake(t, map[string]error{
		"Nope": errors.New(`unknown function "Nope"; fake provides: F, G`),
		"F":    errors.New("F takes 1 argument, got 2"),
	}, nil)
	cases := []struct {
		fn   string
		want packrt.Error
	}{
		{"Nope", packrt.Error{Kind: packrt.UnknownFunction, Message: `unknown function "Nope"; fake provides: F, G`}},
		{"Other", packrt.Error{Kind: packrt.UnknownFunction, Message: `unknown function "Other"`}},
		{"F", packrt.Error{Kind: packrt.BadArguments, Message: "F takes 1 argument, got 2"}},
	}
	for _, c := range cases {
		got := packrt.Check(c.fn, nil)
		if got == nil || *got != c.want {
			t.Errorf("Check(%q) = %+v, want %+v", c.fn, got, c.want)
		}
	}
	if got := packrt.Check("G", nil); got != nil {
		t.Errorf("Check(G) = %+v, want nil", got)
	}
}

func TestCheckPassesShapesAsArgs(t *testing.T) {
	seen := fake(t, nil, nil)
	if err := packrt.Check("F", []packrt.Shape{{Literal: false, Text: "W"}, {Literal: true, Text: "6"}}); err != nil {
		t.Fatal(err)
	}
	want := []pure.Arg{{Path: "W"}, {Literal: true, Text: "6"}}
	if len(*seen) != 1 || !slices.Equal((*seen)[0], want) {
		t.Fatalf("Impl.Check saw %+v, want %+v", *seen, want)
	}
}

func TestCallOfAnUnlistedFunctionIsUnknown(t *testing.T) {
	called := false
	fake(t, map[string]error{"Nope": errors.New(`unknown function "Nope"; fake provides: F, G`)},
		func(string, []packrt.Value) (packrt.Value, error) { called = true; return packrt.Value{}, nil })
	_, err := packrt.Call("Nope", []packrt.Value{{Kind: packrt.KindText, Text: "a"}})
	want := packrt.Error{Kind: packrt.UnknownFunction, Message: `unknown function "Nope"; fake provides: F, G`}
	if err == nil || *err != want {
		t.Fatalf("Call(Nope) error = %+v, want %+v", err, want)
	}
	if called {
		t.Fatal("Impl.Call ran for an unlisted function")
	}
}

func TestCallRefusesANonTextArgument(t *testing.T) {
	fake(t, nil, func(string, []packrt.Value) (packrt.Value, error) {
		t.Fatal("Impl.Call ran with a non-text argument")
		return packrt.Value{}, nil
	})
	_, err := packrt.Call("F", []packrt.Value{{Kind: packrt.KindText, Text: "a"}, {Kind: packrt.KindInt, Int: 7}})
	want := packrt.Error{Kind: packrt.BadArguments, Message: "argument 2 is int; F takes text"}
	if err == nil || *err != want {
		t.Fatalf("Call error = %+v, want %+v", err, want)
	}
}

func TestCallWrapsAnErrorAsFailed(t *testing.T) {
	var got []string
	fake(t, nil, func(fn string, args []packrt.Value) (packrt.Value, error) {
		got = packrt.Texts(args)
		return packrt.Value{}, errors.New("boom")
	})
	_, err := packrt.Call("F", []packrt.Value{{Kind: packrt.KindText, Text: "a"}, {Kind: packrt.KindText, Text: "b"}})
	want := packrt.Error{Kind: packrt.Failed, Message: "boom"}
	if err == nil || *err != want {
		t.Fatalf("Call error = %+v, want %+v", err, want)
	}
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("Impl.Call got %q, want [a b]", got)
	}

	fake(t, nil, func(string, []packrt.Value) (packrt.Value, error) {
		return packrt.Value{Kind: packrt.KindText, Text: "ok"}, nil
	})
	v, err := packrt.Call("F", nil)
	if err != nil || v != (packrt.Value{Kind: packrt.KindText, Text: "ok"}) {
		t.Fatalf("Call = %+v, %+v; want text ok", v, err)
	}
}

// An argument is of the kind its function says, and the last kind is that
// of every argument after it.
func TestCallTakesTheKindsAFunctionSays(t *testing.T) {
	var got []packrt.Value
	packrt.Register(packrt.Impl{
		Functions: []packrt.Function{{Name: "T", Value: true,
			Types: &packrt.Types{Parameters: []packrt.Kind{packrt.KindText, packrt.KindInt}, Returns: packrt.KindJSON}}},
		Call: func(_ string, args []packrt.Value) (packrt.Value, error) { got = args; return packrt.JSON("[]"), nil },
	})
	n := packrt.Value{Kind: packrt.KindInt, Int: 7}
	args := []packrt.Value{packrt.Text("a"), n, n}
	if v, err := packrt.Call("T", args); err != nil || v != packrt.JSON("[]") || !slices.Equal(got, args) {
		t.Fatalf("Call = %+v, %+v with %+v, want [] with %+v", v, err, got, args)
	}
	_, err := packrt.Call("T", []packrt.Value{packrt.Text("a"), n, packrt.Text("b")})
	if want := (packrt.Error{Kind: packrt.BadArguments, Message: "argument 3 is text; T takes int"}); err == nil || *err != want {
		t.Fatalf("Call error = %+v, want %+v", err, want)
	}
}
