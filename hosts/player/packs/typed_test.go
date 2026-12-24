package packs_test

import (
	"encoding/base64"
	"encoding/json"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// typedHost is a pack with one function, F, of the types given, in both
// positions, which answers a value call with v.
func typedHost(t *testing.T, returns packs.Kind, takes ...packs.Kind) *fakeHost {
	t.Helper()
	h := &fakeHost{load: func(string, string, string) ([]packs.Function, error) {
		return []packs.Function{{
			Name:      "F",
			Positions: packs.ValuePosition | packs.EventPosition,
			Types:     &packs.Types{Parameters: takes, Returns: returns},
		}}, nil
	}}
	mustRegister(t, h)
	return h
}

var red = render.RGB(255, 0, 0)

// A bound argument crosses as its parameter's kind, and so does a literal.
func TestAnArgumentCrossesAsItsParametersKind(t *testing.T) {
	rows := []map[string]any{{"n": 1, "s": "a"}}
	for _, c := range []struct {
		name string
		kind packs.Kind
		arg  any    // bound as .A, unless it is nil
		lit  string // the literal, when it is
		want packs.Value
	}{
		{"text of an int", packs.KindText, prop.NewSource(7), "", said("7")},
		{"int", packs.KindInt, prop.NewSource(7), "", packs.Value{Kind: packs.KindInt, Int: 7}},
		{"int64", packs.KindInt, prop.NewSource(int64(math.MaxInt64)), "", packs.Value{Kind: packs.KindInt, Int: math.MaxInt64}},
		{"a constant", packs.KindInt, 7, "", packs.Value{Kind: packs.KindInt, Int: 7}},
		{"int literal", packs.KindInt, nil, "-7", packs.Value{Kind: packs.KindInt, Int: -7}},
		{"boolean", packs.KindBoolean, prop.NewSource(true), "", packs.Value{Kind: packs.KindBoolean, Bool: true}},
		{"boolean literal", packs.KindBoolean, nil, "true", packs.Value{Kind: packs.KindBoolean, Bool: true}},
		{"float", packs.KindFloat, prop.NewSource(1.5), "", packs.Value{Kind: packs.KindFloat, Float: 1.5}},
		{"float of an int", packs.KindFloat, prop.NewSource(2), "", packs.Value{Kind: packs.KindFloat, Float: 2}},
		{"float literal", packs.KindFloat, nil, "0.25", packs.Value{Kind: packs.KindFloat, Float: 0.25}},
		{"duration", packs.KindDuration, prop.NewSource(time.Second), "", packs.Value{Kind: packs.KindDuration, Int: 1e9}},
		{"duration literal", packs.KindDuration, nil, "2s", packs.Value{Kind: packs.KindDuration, Int: 2e9}},
		{"color", packs.KindColor, prop.NewSource(red), "", packs.Value{Kind: packs.KindColor, Color: red}},
		{"color literal", packs.KindColor, nil, "#f00", packs.Value{Kind: packs.KindColor, Color: red}},
		{"records", packs.KindJSON, prop.NewSource(rows), "", packs.Value{Kind: packs.KindJSON, Text: `[{"n":1,"s":"a"}]`}},
		{"no records", packs.KindJSON, prop.NewSource[[]map[string]any](nil), "", packs.Value{Kind: packs.KindJSON, Text: `[]`}},
		{"series", packs.KindJSON, prop.NewSource([]float64{1, 2.5}), "", packs.Value{Kind: packs.KindJSON, Text: `[1,2.5]`}},
		{"JSON of text", packs.KindJSON, prop.NewSource("a\"b"), "", packs.Value{Kind: packs.KindJSON, Text: `"a\"b"`}},
		{"JSON of a bool", packs.KindJSON, prop.NewSource(false), "", packs.Value{Kind: packs.KindJSON, Text: `false`}},
		{"JSON of a duration", packs.KindJSON, prop.NewSource(time.Microsecond), "", packs.Value{Kind: packs.KindJSON, Text: `1000`}},
		{"JSON of a color", packs.KindJSON, prop.NewSource(red), "", packs.Value{Kind: packs.KindJSON, Text: `"#ff0000"`}},
		{"JSON of any", packs.KindJSON, prop.NewSource[any](nil), "", packs.Value{Kind: packs.KindJSON, Text: `null`}},
		{"JSON literal", packs.KindJSON, nil, `{"a":[1]}`, packs.Value{Kind: packs.KindJSON, Text: `{"a":[1]}`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := typedHost(t, packs.KindText, c.kind)
			arg, values := ".A", map[string]any{"A": c.arg}
			if c.arg == nil {
				arg, values = "`"+c.lit+"`", nil
			}
			mustBuild(t, "<Text>{{fx:F "+arg+"}}</Text>", values).row()
			if len(h.calls) != 1 || len(h.calls[0].args) != 1 || h.calls[0].args[0] != c.want {
				t.Fatalf("called %+v, want one call with %+v", h.calls, c.want)
			}
		})
	}
}

// The last parameter is the kind of every argument after it.
func TestTheLastParameterRepeats(t *testing.T) {
	h := typedHost(t, packs.KindText, packs.KindText, packs.KindInt)
	mustBuild(t, "<Text>{{fx:F `1` `2` `3`}}</Text>", nil).row()
	n := func(n int64) packs.Value { return packs.Value{Kind: packs.KindInt, Int: n} }
	want := callCall{"acme:a", "F", []packs.Value{said("1"), n(2), n(3)}}
	if len(h.calls) != 1 || !sameCall(h.calls[0], want) {
		t.Fatalf("called %+v, want %+v", h.calls, want)
	}
}

func TestAnArgumentOfAnotherTypeIsALoadError(t *testing.T) {
	for _, c := range []struct {
		kind packs.Kind
		arg  string
		want string
	}{
		{packs.KindInt, ".S", "F argument 1 takes an int; .S is *prop.Property[string]"},
		{packs.KindInt, "`x`", `F argument 1 takes an int; "x" is not one`},
		{packs.KindBoolean, "`maybe`", `F argument 1 takes a boolean; "maybe" is not one`},
		{packs.KindFloat, ".S", "F argument 1 takes a float; .S is"},
		{packs.KindDuration, ".N", "F argument 1 takes a duration; .N is"},
		{packs.KindColor, "`red`", `F argument 1 takes a color; "red" is not one`},
		{packs.KindColor, "`#80ff0000`", `F argument 1 takes a color; "#80ff0000" is not one`},
		{packs.KindJSON, "`{`", `F argument 1 takes JSON; "{" is not one`},
		{packs.KindText, ".Rows", "F argument 1 takes text; .Rows is *prop.Property[[]map[string]"},
		{packs.KindImage, ".Pic", "F argument 1 takes an image, which a page cannot give a pack; .Pic is"},
	} {
		h := typedHost(t, packs.KindText, c.kind)
		_, err := build(t, "<Text>{{fx:F "+c.arg+"}}</Text>", map[string]any{
			"S": prop.NewSource("7"), "N": prop.NewSource(7),
			"Rows": prop.NewSource[[]map[string]any](nil), "Pic": prop.NewSource[image.Image](nil),
		})
		if err == nil || !strings.Contains(err.Error(), c.want) || len(h.calls) != 0 {
			t.Errorf("%s of %s: %v, want %q", c.kind, c.arg, err, c.want)
		}
	}
}

// A pack's color has no alpha, so one with an alpha is an error and not
// the opaque color.
func TestASeeThroughColorDoesNotCross(t *testing.T) {
	h := typedHost(t, packs.KindText, packs.KindColor)
	c := prop.NewSource(render.ARGB(0x80, 255, 0, 0))
	p := mustBuild(t, "<Text>{{fx:F .C}}</Text>", map[string]any{"C": c})
	if got := p.row(); !strings.Contains(got, "a pack takes no see-through color") || len(h.calls) != 0 {
		t.Fatalf("screen reads %q after calls %+v", got, h.calls)
	}
	c.Set(render.RGB(255, 0, 0))
	if p.row(); len(h.calls) != 1 {
		t.Fatalf("the opaque color made %d calls, want 1", len(h.calls))
	}
}

// Every argument is a dependency of a value, one after a failed one too.
func TestAnArgumentThatCannotCrossIsAnErrorAndStaysADependency(t *testing.T) {
	h := typedHost(t, packs.KindText, packs.KindJSON)
	a, b := prop.NewSource(math.NaN()), prop.NewSource(1.0)
	p := mustBuild(t, "<Text>{{fx:F .A .B}}</Text>", map[string]any{"A": a, "B": b})
	if got := p.row(); !strings.HasPrefix(got, "ERROR: fx:F: argument 1: ") || len(h.calls) != 0 {
		t.Fatalf("screen reads %q after calls %+v, want argument 1's error and no call", got, h.calls)
	}
	a.Set(0)
	p.row()
	b.Set(2)
	p.row()
	if len(h.calls) != 2 || h.calls[1].args[1].Text != "2" {
		t.Fatalf("called %+v, want a second call with B's new value", h.calls)
	}
}

// In text, a result reads as a binding of its type does.
func TestATypedResultRendersAsText(t *testing.T) {
	for _, c := range []struct {
		v    packs.Value
		want string
	}{
		{packs.Value{Kind: packs.KindInt, Int: 7}, "7"},
		{packs.Value{Kind: packs.KindBoolean, Bool: true}, "true"},
		{packs.Value{Kind: packs.KindFloat, Float: 2.5}, "2.5"},
		{packs.Value{Kind: packs.KindDuration, Int: 90e9}, "1m30s"},
		{packs.Value{Kind: packs.KindColor, Color: red}, "#ff0000"},
		{packs.Value{Kind: packs.KindJSON, Text: `{"a":1}`}, `{"a":1}`},
	} {
		h := &fakeHost{call: func(string, string, []packs.Value) (packs.Value, error) { return c.v, nil }}
		mustRegister(t, h)
		if got := mustBuild(t, "<Text>{{fx:Number}}</Text>", nil).row(); got != c.want {
			t.Errorf("%s: screen reads %q, want %q", c.v.Kind, got, c.want)
		}
	}
}

const dot = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

// eventuallyTrue drains b until ok holds.
func (b *built) eventuallyTrue(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		b.disp.Drain()
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

const into = `<Button Name="go" Content="go" Click="{{fx:F | into .Out}}"/>`

// into clicks a page whose F gives v into out, and waits for ok.
func delivered[T any](t *testing.T, v packs.Value, ok func(T) bool) {
	t.Helper()
	h := typedHost(t, v.Kind)
	var zero T
	out, errs := prop.NewSource(zero), prop.NewSource("an earlier error")
	b := mustBuild(t, into, map[string]any{"Out": out, "OutError": errs})
	clicker(t, b, "go")()
	h.finish(packs.Finished{Call: 1, Value: v})
	b.eventuallyTrue(t, "the result is in the target and the error is gone", func() bool {
		return ok(out.Get()) && errs.Get() == ""
	})
}

func is[T comparable](want T) func(T) bool { return func(got T) bool { return got == want } }

// asJSON compares what does not compare: maps and lists.
func asJSON[T any](t *testing.T, want string) func(T) bool {
	return func(got T) bool {
		b, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) == want
	}
}

func TestATypedResultSetsATypedTarget(t *testing.T) {
	n := packs.Value{Kind: packs.KindInt, Int: 7}
	doc := func(s string) packs.Value { return packs.Value{Kind: packs.KindJSON, Text: s} }
	t.Run("int", func(t *testing.T) { delivered(t, n, is(7)) })
	t.Run("int64", func(t *testing.T) { delivered(t, n, is(int64(7))) })
	t.Run("float of an int", func(t *testing.T) { delivered(t, n, is(7.0)) })
	t.Run("any of an int", func(t *testing.T) { delivered(t, n, is[any](7)) })
	t.Run("float", func(t *testing.T) {
		delivered(t, packs.Value{Kind: packs.KindFloat, Float: 1.5}, is(1.5))
	})
	t.Run("bool", func(t *testing.T) {
		delivered(t, packs.Value{Kind: packs.KindBoolean, Bool: true}, is(true))
	})
	t.Run("duration", func(t *testing.T) {
		delivered(t, packs.Value{Kind: packs.KindDuration, Int: 5}, is(5*time.Nanosecond))
	})
	t.Run("color", func(t *testing.T) {
		delivered(t, packs.Value{Kind: packs.KindColor, Color: red}, is(red))
	})
	t.Run("series", func(t *testing.T) {
		delivered(t, doc("[1, 2.5]"), asJSON[[]float64](t, "[1,2.5]"))
	})
	t.Run("any of JSON", func(t *testing.T) {
		delivered(t, doc(`{"a":[1,null]}`), asJSON[any](t, `{"a":[1,null]}`))
	})
	t.Run("image", func(t *testing.T) {
		png, err := base64.StdEncoding.DecodeString(dot)
		if err != nil {
			t.Fatal(err)
		}
		delivered(t, packs.Value{Kind: packs.KindImage, Text: string(png)}, func(i image.Image) bool {
			return i != nil && i.Bounds().Dx() == 1
		})
	})
}

// A success that has no error to clear leaves what shows the error alone.
func TestASuccessWithNoErrorBeforeItPaintsNoError(t *testing.T) {
	h := typedHost(t, packs.KindInt)
	out, errs := prop.NewSource(0), prop.NewSource("")
	shown := 0
	watch := prop.NewComputed(func() string { shown++; return errs.Get() })
	b := mustBuild(t, "<HStack>"+into+"<Text>{{.Shown}}</Text></HStack>",
		map[string]any{"Out": out, "OutError": errs, "Shown": watch})
	b.row()
	clicker(t, b, "go")()
	h.finish(packs.Finished{Call: 1, Value: packs.Value{Kind: packs.KindInt, Int: 7}})
	b.eventuallyTrue(t, "the result", func() bool { return out.Get() == 7 })
	b.row()
	if shown != 1 {
		t.Fatalf("the error's text was read %d times, want once", shown)
	}
}

// A row's fields are of the types a template can show: a whole number is
// an int, however large, and a null is nothing.
func TestJSONRowsHoldWhatATemplateShows(t *testing.T) {
	const doc = `[{"n":9007199254740993,"f":1e3,"huge":123456789012345678901234567890,"s":"a","b":true,"none":null,"in":{"k":2}}]`
	delivered(t, packs.Value{Kind: packs.KindJSON, Text: doc}, func(rows []map[string]any) bool {
		if len(rows) != 1 {
			return false
		}
		r := rows[0]
		for k, want := range map[string]any{"n": 9007199254740993, "f": 1000.0, "huge": 1.2345678901234568e29, "s": "a", "b": true, "none": ""} {
			if r[k] != want {
				t.Errorf("%s is %T %v, want %T %v", k, r[k], r[k], want, want)
			}
			if _, ok := markup.TextOf(r[k]); !ok {
				t.Errorf("a Text cannot show %s, a %T", k, r[k])
			}
		}
		if in, ok := r["in"].(map[string]any); !ok || in["k"] != 2 {
			t.Errorf("in is %v", r["in"])
		}
		return true
	})
}

// A target that is not text keeps its value when a call fails, and the
// property beside it says why.
func TestAFailureLeavesATypedTargetAndIsSaidBesideIt(t *testing.T) {
	doc := func(s string) packs.Finished {
		return packs.Finished{Value: packs.Value{Kind: packs.KindJSON, Text: s}}
	}
	for _, c := range []struct {
		name string
		end  packs.Finished
		want string
	}{
		{"a failed call", packs.Finished{Err: &packs.Failure{Kind: packs.FailPack, Message: "no such place"}}, "no such place"},
		{"another kind", packs.Finished{Value: said("[]")}, "the pack returned text; it says json"},
		{"not a list", doc(`{"a":1}`), `the pack returned {"a":1}, not a list of objects`},
		{"not objects", doc(`[{}, 2]`), "the pack returned a list whose item 2 is not an object"},
		{"not JSON", doc(`[{]`), "the pack's JSON: invalid character ']'"},
		{"two documents", doc(`[] []`), "the pack's JSON has more after its end"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := typedHost(t, packs.KindJSON)
			old := []map[string]any{{"old": true}}
			out, errs := prop.NewSource(old), prop.NewSource("")
			b := mustBuild(t, into, map[string]any{"Out": out, "OutError": errs})
			clicker(t, b, "go")()
			c.end.Call = 1
			h.finish(c.end)
			b.eventuallyTrue(t, "an error", func() bool { return errs.Get() != "" })
			if got, want := errs.Get(), "ERROR: fx:F: "+c.want; !strings.HasPrefix(got, want) {
				t.Errorf("the error reads %q, want %q", got, want)
			}
			if len(out.Get()) != 1 {
				t.Errorf("the target holds %v, want what it had", out.Get())
			}
		})
	}
}

func TestATargetThatCannotHoldTheResultIsALoadError(t *testing.T) {
	rows := prop.NewSource[[]map[string]any](nil)
	for _, c := range []struct {
		name    string
		returns packs.Kind
		values  map[string]any
		want    string
	}{
		{"another type", packs.KindText, map[string]any{"Out": rows, "OutError": prop.NewSource("")},
			"F gives text, which .Out, a *prop.Property[[]map[string]interface {}], cannot hold"},
		{"no place for an error", packs.KindJSON, map[string]any{"Out": rows},
			"which cannot show an error; add a string property OutError beside it for one"},
		{"an error that is not text", packs.KindJSON, map[string]any{"Out": rows, "OutError": prop.NewSource(1)},
			"add a string property OutError beside it"},
	} {
		typedHost(t, c.returns)
		if _, err := build(t, into, c.values); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	// Text cannot show a picture, in a target or in a value.
	for _, body := range []string{into, "<Text>{{fx:F}}</Text>"} {
		typedHost(t, packs.KindImage)
		_, err := build(t, body, map[string]any{"Out": prop.NewSource("")})
		if err == nil || !strings.Contains(err.Error(), "F gives image, which text cannot show") {
			t.Errorf("%s: %v, want an image refused", body, err)
		}
	}
	// A pack that does not say what a function gives.
	mustRegister(t, &fakeHost{})
	_, err := build(t, `<Button Content="go" Click="{{fx:Shout | into .Out}}"/>`,
		map[string]any{"Out": rows, "OutError": prop.NewSource("")})
	if want := "Shout does not say what it gives, so its result goes to a string property"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%v, want %q", err, want)
	}
}
