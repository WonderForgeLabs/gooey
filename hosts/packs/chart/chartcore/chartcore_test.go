package chartcore

import (
	"strconv"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/render"
)

func TestEval(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		{"Bar|50|100|4", "██··"},
		{"Bar|1|16|2", "▏·"},
		{"Bar|900|100|3", "███"},
		{"Bar|-5|100|3", "···"},
		{"Bar|5|0|3", "···"},
		{"Bar|x|100|3", "···"},
		{"Spark|1|4|8", "▂▅█"},
		{"Spark|0||x", "▁▁▁"},
	} {
		p := strings.Split(c.call, "|")
		if got, err := Eval(p[0], p[1:]); err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.call, got, err, c.want)
		}
	}
}

// A bar is always as wide as it was asked to be.
func TestBarWidth(t *testing.T) {
	for v := range 201 {
		got, err := Eval("Bar", []string{strconv.Itoa(v), "200", "13"})
		if n := render.StringWidth(got); err != nil || n != 13 {
			t.Fatalf("%q is %d wide, %v", got, n, err)
		}
	}
}

func TestCheck(t *testing.T) {
	lit := func(s string) pure.Arg { return pure.Arg{Literal: true, Text: s} }
	bound := pure.Arg{Path: "V"}
	for _, args := range [][]pure.Arg{{bound, bound}, {bound, bound, bound}, {bound, bound, lit("0")}, {bound, bound, lit("401")}, {bound, bound, lit("wide")}} {
		if Check("Bar", args) == nil {
			t.Errorf("Bar %v passed", args)
		}
	}
	if err := Check("Bar", []pure.Arg{bound, bound, lit("20")}); err != nil {
		t.Error(err)
	}
	if Check("Spark", []pure.Arg{bound}) == nil || Check("Nope", nil) == nil {
		t.Error("a bad call passed")
	}
	if err := Check("Spark", []pure.Arg{bound, bound}); err != nil {
		t.Error(err)
	}
}
