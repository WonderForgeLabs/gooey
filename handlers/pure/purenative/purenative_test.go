package purenative_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/handlers/pure/purenative"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

const uri = "gooey.dev/handlers/purenative-test"

// build registers p under uri, builds <Text>body</Text> with vals bound,
// and returns the composer.
func build(t *testing.T, p pure.Pack, body string, vals map[string]any) (*gooey.Composer, error) {
	t.Helper()
	markup.RegisterValues(uri, purenative.Values(p))
	t.Cleanup(func() { markup.RegisterValues(uri, nil) })
	src := `<Gooey xmlns:x="` + uri + `"><Text>` + body + `</Text></Gooey>`
	comp, err := markup.Build([]byte(src), &markup.Context{Values: vals, Dispatcher: gooey.NewDispatcher()})
	if err != nil {
		return nil, err
	}
	return gooey.NewComposer(comp, 80, 1), nil
}

func row(c *gooey.Composer) string {
	c.Frame()
	return strings.TrimRight(render.RowText(c.Cells(), 0), " ")
}

func TestValuesReturnsCheckErrorsAtLoad(t *testing.T) {
	p := pure.Pack{
		Check: func(fn string, args []pure.Arg) error { return errors.New("refused: check says no") },
		Eval:  func(string, []string) (string, error) { return "unreachable", nil },
	}
	_, err := build(t, p, "{{x:F `a`}}", nil)
	if err == nil || !strings.Contains(err.Error(), "refused: check says no") {
		t.Fatalf("Build error = %v, want it to carry the Check text", err)
	}
}

func TestValuesReadsEveryArgumentBeforeEval(t *testing.T) {
	calls := 0
	p := pure.Pack{
		Check: func(string, []pure.Arg) error { return nil },
		Eval: func(fn string, args []string) (string, error) {
			calls++
			return args[0], nil
		},
	}
	first, second := prop.NewSource("one"), prop.NewSource("two")
	c, err := build(t, p, "{{x:F .A .B}}", map[string]any{"A": first, "B": second})
	if err != nil {
		t.Fatal(err)
	}
	if got := row(c); got != "one" {
		t.Fatalf("screen reads %q, want %q", got, "one")
	}
	if calls != 1 {
		t.Fatalf("Eval ran %d times after the first frame, want 1", calls)
	}
	second.Set("three")
	if got := row(c); got != "one" {
		t.Fatalf("screen reads %q after the second argument changed, want %q", got, "one")
	}
	if calls != 2 {
		t.Fatalf("Eval ran %d times after setting the second argument, want 2: Eval's own arguments were not all read first", calls)
	}
}

func TestValuesEvalReceivesFnAndEveryText(t *testing.T) {
	var gotFn string
	var gotTexts []string
	p := pure.Pack{
		Check: func(string, []pure.Arg) error { return nil },
		Eval: func(fn string, texts []string) (string, error) {
			gotFn, gotTexts = fn, texts
			return "", nil
		},
	}
	c, err := build(t, p, "{{x:F .A `lit` .B}}", map[string]any{"A": prop.NewSource("a1"), "B": prop.NewSource("b2")})
	if err != nil {
		t.Fatal(err)
	}
	row(c)
	if want := []string{"a1", "lit", "b2"}; gotFn != "F" || !reflect.DeepEqual(gotTexts, want) {
		t.Fatalf("Eval got %q %q, want F %q", gotFn, gotTexts, want)
	}
}

func TestValuesRendersAnEvalErrorAsText(t *testing.T) {
	p := pure.Pack{
		Check: func(string, []pure.Arg) error { return nil },
		Eval:  func(string, []string) (string, error) { return "", errors.New("boom") },
	}
	c, err := build(t, p, "{{x:F `a`}}", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := row(c), "ERROR: x:F: boom"; got != want {
		t.Fatalf("screen reads %q, want %q", got, want)
	}
}

func TestValuesPassesLiteralsAndPaths(t *testing.T) {
	var seen []pure.Arg
	var fn string
	p := pure.Pack{
		Check: func(f string, args []pure.Arg) error {
			fn, seen = f, args
			return nil
		},
		Eval: func(string, []string) (string, error) { return "", nil },
	}
	if _, err := build(t, p, "{{x:F .Name `6`}}", map[string]any{"Name": prop.NewSource("n")}); err != nil {
		t.Fatal(err)
	}
	want := []pure.Arg{{Path: "Name"}, {Literal: true, Text: "6"}}
	if fn != "F" || !reflect.DeepEqual(seen, want) {
		t.Fatalf("Check saw %q %#v, want F %#v", fn, seen, want)
	}
}
